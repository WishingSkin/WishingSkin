package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/store"
)

func (a *Server) registerAdminTrendsAndBulk() {
	a.mux.HandleFunc("GET /api/admin/trends", a.adminTrends)
	a.mux.HandleFunc("POST /api/admin/review/bulk", a.bulkReviewTextures)
	a.mux.HandleFunc("POST /api/admin/users/bulk", a.bulkAdminUsers)
}

type trendBucket struct {
	Day          string `json:"day"`
	NewUsers     int64  `json:"newUsers"`
	NewTextures  int64  `json:"newTextures"`
	ActiveAuths  int64  `json:"activeAuths"`
	PointsEarned int64  `json:"pointsEarned"`
	PointsSpent  int64  `json:"pointsSpent"`
}

func (a *Server) adminTrends(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		switch raw {
		case "7":
			days = 7
		case "14":
			days = 14
		case "30":
			days = 30
		default:
			failure(w, 400, "趋势天数仅支持 7、14 或 30")
			return
		}
	}
	loc := time.FixedZone("Asia/Shanghai", 8*60*60)
	now := a.pointsNow().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	startTime := todayStart.AddDate(0, 0, -(days - 1))
	startUnix := startTime.Unix()

	buckets := make([]trendBucket, days)
	indexByDay := make(map[string]int, days)
	for i := 0; i < days; i++ {
		day := startTime.AddDate(0, 0, i).Format("2006-01-02")
		buckets[i] = trendBucket{Day: day}
		indexByDay[day] = i
	}
	addTimestamp := func(query string, args []any, apply func(b *trendBucket)) error {
		rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ts int64
			if err := rows.Scan(&ts); err != nil {
				return err
			}
			day := time.Unix(ts, 0).In(loc).Format("2006-01-02")
			if idx, ok := indexByDay[day]; ok {
				apply(&buckets[idx])
			}
		}
		return rows.Err()
	}

	if err := addTimestamp("SELECT created_at FROM users WHERE created_at>=?", []any{startUnix}, func(b *trendBucket) { b.NewUsers++ }); err != nil {
		failure(w, 503, "暂时无法读取注册趋势")
		return
	}
	if err := addTimestamp("SELECT created_at FROM texture_records WHERE deleted=FALSE AND created_at>=?", []any{startUnix}, func(b *trendBucket) { b.NewTextures++ }); err != nil {
		failure(w, 503, "暂时无法读取材质上传趋势")
		return
	}
	if err := addTimestamp("SELECT created_at FROM web_sessions WHERE created_at>=?", []any{startUnix}, func(b *trendBucket) { b.ActiveAuths++ }); err != nil {
		failure(w, 503, "暂时无法读取登录认证趋势")
		return
	}
	if err := addTimestamp("SELECT created_at FROM game_tokens WHERE created_at>=?", []any{startUnix}, func(b *trendBucket) { b.ActiveAuths++ }); err != nil {
		failure(w, 503, "暂时无法读取游戏认证趋势")
		return
	}
	ptRows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT created_at,delta FROM point_entries WHERE created_at>=?"), startUnix)
	if err != nil {
		failure(w, 503, "暂时无法读取积分流转趋势")
		return
	}
	defer ptRows.Close()
	for ptRows.Next() {
		var ts, delta int64
		if err := ptRows.Scan(&ts, &delta); err != nil {
			failure(w, 503, "暂时无法读取积分流转趋势")
			return
		}
		day := time.Unix(ts, 0).In(loc).Format("2006-01-02")
		if idx, ok := indexByDay[day]; ok {
			if delta > 0 {
				buckets[idx].PointsEarned += delta
			} else if delta < 0 {
				buckets[idx].PointsSpent += -delta
			}
		}
	}
	if ptRows.Err() != nil {
		failure(w, 503, "暂时无法读取积分流转趋势")
		return
	}
	var summary trendBucket
	summary.Day = fmt.Sprintf("%dd", days)
	for _, b := range buckets {
		summary.NewUsers += b.NewUsers
		summary.NewTextures += b.NewTextures
		summary.ActiveAuths += b.ActiveAuths
		summary.PointsEarned += b.PointsEarned
		summary.PointsSpent += b.PointsSpent
	}
	respond(w, 200, map[string]any{
		"days":     days,
		"timeZone": "Asia/Shanghai",
		"buckets":  buckets,
		"summary":  summary,
	})
}

func (a *Server) bulkReviewTextures(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		IDs    []string `json:"ids"`
		State  string   `json:"state"`
		Reason string   `json:"reason"`
	}
	if !decode(w, r, &body) {
		return
	}
	if (body.State != "approved" && body.State != "rejected") || utf8.RuneCountInString(body.Reason) > 200 {
		failure(w, 400, "审核决定或理由无效")
		return
	}
	reason := strings.TrimSpace(body.Reason)
	seen := map[string]bool{}
	ids := make([]string, 0, len(body.IDs))
	for _, raw := range body.IDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if !recordIDPattern.MatchString(id) {
			failure(w, 400, "材质记录编号无效")
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > 50 {
		failure(w, 400, "请一次选择 1–50 个材质")
		return
	}
	sort.Strings(ids)
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var notifications []notificationDelivery
	updated, skipped := 0, 0
	for _, id := range ids {
		var name, category, tags string
		var owner sql.NullInt64
		err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT owner_id,name FROM texture_records WHERE record_id=? AND deleted=FALSE FOR UPDATE"), id).Scan(&owner, &name)
		if errors.Is(err, sql.ErrNoRows) {
			skipped++
			continue
		}
		if err != nil {
			failure(w, 503, "暂时无法保存批量审核结果")
			return
		}
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COALESCE(m.category,''),COALESCE(m.tags,'[]') FROM texture_records r LEFT JOIN texture_metadata m ON m.record_id=r.record_id WHERE r.record_id=?"), id).Scan(&category, &tags)
		if err != nil {
			failure(w, 503, "暂时无法读取材质信息")
			return
		}
		var labels []string
		if err := json.Unmarshal([]byte(tags), &labels); err != nil {
			labels = []string{}
		}
		if err := a.putTextureMetadata(r.Context(), tx, id, category, labels, body.State, reason); err != nil {
			failure(w, 503, "暂时无法保存批量审核结果")
			return
		}
		if owner.Valid {
			title := "材质审核通过"
			if body.State == "rejected" {
				title = "材质审核未通过"
			}
			msg := "材质「" + name + "」的审核已完成。"
			if body.State == "rejected" && reason != "" {
				msg += "\n理由：" + reason
			}
			if err := a.addNotification(r.Context(), tx, &notifications, owner.Int64, "texture.review."+body.State, title, msg, "/user/resources"); err != nil {
				failure(w, 503, "暂时无法发送审核通知")
				return
			}
		}
		updated++
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "texture.review.bulk", "texture", fmt.Sprintf("%d", updated),
		store.AdminChange{Field: "state", Before: "", After: body.State},
		store.AdminChange{Field: "count", Before: "", After: fmt.Sprintf("%d", updated)},
		store.AdminChange{Field: "reason", Before: "", After: reason}); err != nil {
		failure(w, 503, "暂时无法记录审核日志")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存批量审核结果")
		return
	}
	a.deliverNotifications(notifications)
	respond(w, 200, map[string]int{"updated": updated, "skipped": skipped})
}

func (a *Server) bulkAdminUsers(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		UserIDs []any  `json:"userIds"`
		Action  string `json:"action"`
		Delta   int64  `json:"delta"`
		Reason  string `json:"reason"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		Link    string `json:"link"`
	}
	if !decode(w, r, &body) {
		return
	}
	seen := map[int64]bool{}
	userIDs := make([]int64, 0, len(body.UserIDs))
	for _, raw := range body.UserIDs {
		uid, valid := parseOptionalPositiveID(raw)
		if !valid || uid < 1 {
			failure(w, 400, "用户编号无效")
			return
		}
		if !seen[uid] {
			seen[uid] = true
			userIDs = append(userIDs, uid)
		}
	}
	if len(userIDs) == 0 || len(userIDs) > 100 {
		failure(w, 400, "请一次选择 1–100 个用户")
		return
	}
	sort.Slice(userIDs, func(i, j int) bool { return userIDs[i] < userIDs[j] })

	switch body.Action {
	case "adjust_points":
		if body.Delta == 0 || body.Delta < -1_000_000_000 || body.Delta > 1_000_000_000 {
			failure(w, 400, "批量积分调整值须为 -1000000000 至 1000000000 的非零整数")
			return
		}
		reason := strings.TrimSpace(body.Reason)
		if utf8.RuneCountInString(reason) > 120 {
			failure(w, 400, "调整备注不能超过 120 个字符")
			return
		}
		tx, ok := a.beginAdminWrite(w, r, u)
		if !ok {
			return
		}
		defer tx.Rollback()
		var notifications []notificationDelivery
		affected := 0
		for _, uid := range userIDs {
			var score int64
			err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT score FROM users WHERE id=? FOR UPDATE"), uid).Scan(&score)
			if errors.Is(err, sql.ErrNoRows) {
				failure(w, 404, fmt.Sprintf("用户 #%d 不存在", uid))
				return
			}
			if err != nil {
				failure(w, 503, "暂时无法读取用户积分")
				return
			}
			if err := a.recordPointChange(r.Context(), tx, uid, body.Delta, "admin_adjust", strconv.FormatInt(u.ID, 10)); err != nil {
				if errors.Is(err, errPointsInsufficient) {
					failure(w, 409, fmt.Sprintf("用户 #%d 积分不足，批量操作已整体回滚", uid))
					return
				}
				if errors.Is(err, errPointsOverflow) {
					failure(w, 409, fmt.Sprintf("用户 #%d 积分将超出上限，批量操作已整体回滚", uid))
					return
				}
				failure(w, 503, "暂时无法调整积分")
				return
			}
			msg := fmt.Sprintf("管理员已为你调整积分 %+d。", body.Delta)
			if reason != "" {
				msg += "\n原因：" + reason
			}
			if err := a.addNotification(r.Context(), tx, &notifications, uid, "user.bulk_points", "积分已调整", msg, "/user/account/points"); err != nil {
				failure(w, 503, "暂时无法发送积分通知")
				return
			}
			affected++
		}
		if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.bulk_points", "user", fmt.Sprintf("%d", affected),
			store.AdminChange{Field: "delta", Before: "", After: fmt.Sprintf("%+d", body.Delta)},
			store.AdminChange{Field: "count", Before: "", After: fmt.Sprintf("%d", affected)},
			store.AdminChange{Field: "reason", Before: "", After: reason}); err != nil {
			failure(w, 503, "暂时无法记录操作日志")
			return
		}
		if err := tx.Commit(); err != nil {
			failure(w, 503, "暂时无法完成批量调分")
			return
		}
		a.deliverNotifications(notifications)
		respond(w, 200, map[string]int{"affected": affected})
	case "notify":
		title := strings.TrimSpace(body.Title)
		content := strings.TrimSpace(body.Body)
		link := strings.TrimSpace(body.Link)
		if title == "" || utf8.RuneCountInString(title) > 80 {
			failure(w, 400, "通知标题须为 1–80 个字符")
			return
		}
		if content == "" || utf8.RuneCountInString(content) > 400 {
			failure(w, 400, "通知正文须为 1–400 个字符")
			return
		}
		if link != "" && (!strings.HasPrefix(link, "/") || strings.HasPrefix(link, "//") || strings.ContainsAny(link, "\\\r\n") || len(link) > 200) {
			failure(w, 400, "跳转链接须为站内相对路径")
			return
		}
		tx, ok := a.beginAdminWrite(w, r, u)
		if !ok {
			return
		}
		defer tx.Rollback()
		var notifications []notificationDelivery
		affected := 0
		for _, uid := range userIDs {
			var exists int
			err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT 1 FROM users WHERE id=?"), uid).Scan(&exists)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				failure(w, 503, "暂时无法校验用户")
				return
			}
			if err := a.addNotification(r.Context(), tx, &notifications, uid, "admin.notice", title, content, link); err != nil {
				failure(w, 503, "暂时无法发送批量通知")
				return
			}
			affected++
		}
		if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.bulk_notify", "user", fmt.Sprintf("%d", affected),
			store.AdminChange{Field: "title", Before: "", After: title},
			store.AdminChange{Field: "count", Before: "", After: fmt.Sprintf("%d", affected)}); err != nil {
			failure(w, 503, "暂时无法记录操作日志")
			return
		}
		if err := tx.Commit(); err != nil {
			failure(w, 503, "暂时无法发送批量通知")
			return
		}
		a.deliverNotifications(notifications)
		respond(w, 200, map[string]int{"affected": affected})
	default:
		failure(w, 400, "不支持的批量操作类型")
	}
}
