package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/WishingSkin/WishingSkin/internal/credential"
	"github.com/WishingSkin/WishingSkin/internal/store"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func (a *Server) registerAdministration() {
	a.mux.HandleFunc("GET /api/admin/overview", a.adminOverview)
	a.mux.HandleFunc("GET /api/admin/users", a.adminUsers)
	a.mux.HandleFunc("PATCH /api/admin/users/{id}", a.updateAdminUser)
	a.mux.HandleFunc("GET /api/admin/events", a.adminEvents)
	a.mux.HandleFunc("GET /api/admin/events/export", a.exportAdminEvents)
	a.mux.HandleFunc("PATCH /api/admin/branding", a.updateSiteBranding)
	a.mux.HandleFunc("GET /api/admin/email-template", a.adminMailTemplate)
	a.mux.HandleFunc("PATCH /api/admin/email-template", a.updateMailTemplate)
	a.mux.HandleFunc("POST /api/admin/email-template/preview", a.previewMailTemplate)
}

func (a *Server) adminRead(w http.ResponseWriter, r *http.Request) (User, bool) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return User{}, false
	}
	if !u.IsAdmin {
		failure(w, 403, "需要管理员权限")
		return User{}, false
	}
	return u, true
}

// Serialize administration before locking actor/target users, then recheck the actor's authority.
// This also gives last-administrator checks a single order across processes.
func (a *Server) beginAdminWrite(w http.ResponseWriter, r *http.Request, u User) (*sql.Tx, bool) {
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "管理操作暂不可用")
		return nil, false
	}
	var mode string
	err = tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='registration_mode' FOR UPDATE").Scan(&mode)
	var permission int
	var banned bool
	if err == nil {
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT permission,banned FROM users WHERE id=? FOR UPDATE"), u.ID).Scan(&permission, &banned)
	}
	if errors.Is(err, sql.ErrNoRows) || err == nil && (banned || permission < 2) {
		_ = tx.Rollback()
		failure(w, 403, "管理员权限已变更，请重新登录")
		return nil, false
	}
	if err == nil {
		err = a.lockWebSession(r.Context(), tx, u.ID, u.sessionToken)
	}
	if err != nil {
		_ = tx.Rollback()
		if errors.Is(err, errCredentials) {
			sessionError(w, errCredentials)
		} else {
			failure(w, 503, "管理操作暂不可用")
		}
		return nil, false
	}
	*r = *r.WithContext(store.WithAdminChanges(r.Context()))
	return tx, true
}

func adminPagination(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	return pagination(w, r, 60)
}

func pagination(w http.ResponseWriter, r *http.Request, maxSize int) (int, int, bool) {
	page, size := 1, 20
	for _, f := range []struct {
		key   string
		value *int
		max   int
	}{{"page", &page, 1000000}, {"pageSize", &size, maxSize}} {
		if raw := r.URL.Query().Get(f.key); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || value > f.max {
				failure(w, 400, "分页参数无效")
				return 0, 0, false
			}
			*f.value = value
		}
	}
	return page, size, true
}

type adminUser struct {
	ID                   string `json:"id"`
	Email                string `json:"email"`
	Nickname             string `json:"nickname"`
	IsAdmin              bool   `json:"isAdmin"`
	Banned               bool   `json:"banned"`
	EmailVerified        bool   `json:"emailVerified"`
	VerificationRequired bool   `json:"verificationRequired"`
	Score                string `json:"score"`
	CharacterLimit       *int64 `json:"characterLimit"`
	CharacterCount       int64  `json:"characterCount"`
	MinecraftLinked      bool   `json:"minecraftLinked"`
	CreatedAt            int64  `json:"createdAt"`
}

func (a *Server) adminOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	ctx := r.Context()
	var userTotal, characterTotal, textureTotal, pendingReviews, pendingReports int64
	if err := a.s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&userTotal); err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	if err := a.s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM characters").Scan(&characterTotal); err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	if err := a.s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM texture_records WHERE deleted=FALSE").Scan(&textureTotal); err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	if err := a.s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM texture_records r JOIN texture_metadata m ON m.record_id=r.record_id WHERE r.deleted=FALSE AND m.review_state='pending'").Scan(&pendingReviews); err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	if err := a.s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM reports WHERE status='pending'").Scan(&pendingReports); err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	siteUsed, err := a.textureUsage(
		ctx,
		a.s.DB,
		" FROM textures t LEFT JOIN texture_file_integrity i ON i.file_hash=t.hash WHERE TRUE",
		"t.hash",
	)
	if err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	states := a.plugins.States()
	enabledPlugins := 0
	for _, state := range states {
		on, err := a.storedPluginEnabled(ctx, state.Manifest.ID)
		if err != nil {
			failure(w, 503, "暂时无法读取站点概览")
			return
		}
		if on && state.Enabled {
			enabledPlugins++
		}
	}
	backupInfo := map[string]any{"configured": false, "count": 0}
	if dir, err := a.backupDirectory(ctx); err == nil {
		backupInfo["configured"] = true
		if entries, err := readBackupEntries(dir); err == nil {
			backupInfo["count"] = len(entries)
			if len(entries) > 0 {
				backupInfo["latestId"] = entries[0].ID
				backupInfo["latestCreatedAt"] = entries[0].CreatedAt
				backupInfo["latestState"] = entries[0].State
				backupInfo["latestUnverifiedFiles"] = entries[0].UnverifiedFiles
			}
		}
	}
	accountLimit, siteLimit, err := a.effectiveTextureLimits(ctx, a.s.DB)
	if err != nil {
		failure(w, 503, "暂时无法读取站点概览")
		return
	}
	respond(w, 200, map[string]any{
		"users":          userTotal,
		"characters":     characterTotal,
		"textures":       textureTotal,
		"pendingReviews": pendingReviews,
		"pendingReports": pendingReports,
		"storage": map[string]any{
			"siteUsedBytes":     siteUsed,
			"siteLimitBytes":    siteLimit,
			"accountLimitBytes": accountLimit,
		},
		"plugins": map[string]any{
			"enabled": enabledPlugins,
			"total":   len(states),
		},
		"backup": backupInfo,
	})
}

func (a *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	page, size, ok := adminPagination(w, r)
	if !ok {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(query) > 255 {
		failure(w, 400, "搜索内容不能超过 255 个字符")
		return
	}
	q := r.URL.Query()
	var clauses []string
	args := []any{}
	if query != "" {
		low := strings.ToLower(query)
		if id, err := strconv.ParseInt(query, 10, 64); err == nil {
			clauses = append(clauses, "(u.id=? OR POSITION(? IN LOWER(u.email))>0 OR POSITION(? IN LOWER(u.nickname))>0 OR EXISTS (SELECT 1 FROM characters c WHERE c.user_id=u.id AND POSITION(? IN c.name_key)>0))")
			args = append(args, id, low, low, low)
		} else {
			clauses = append(clauses, "(POSITION(? IN LOWER(u.email))>0 OR POSITION(? IN LOWER(u.nickname))>0 OR EXISTS (SELECT 1 FROM characters c WHERE c.user_id=u.id AND POSITION(? IN c.name_key)>0))")
			args = append(args, low, low, low)
		}
	}
	switch q.Get("role") {
	case "":
	case "admin":
		clauses = append(clauses, "u.permission>=2")
	case "user":
		clauses = append(clauses, "u.permission<2")
	default:
		failure(w, 400, "角色筛选无效")
		return
	}
	switch q.Get("status") {
	case "":
	case "banned":
		clauses = append(clauses, "u.banned=TRUE")
	case "unverified":
		clauses = append(clauses, "COALESCE(s.verification_required,FALSE)=TRUE AND COALESCE(s.email_verified,FALSE)=FALSE")
	case "active":
		clauses = append(clauses, "u.banned=FALSE AND (COALESCE(s.verification_required,FALSE)=FALSE OR COALESCE(s.email_verified,FALSE)=TRUE)")
	default:
		failure(w, 400, "状态筛选无效")
		return
	}
	switch q.Get("minecraft") {
	case "":
	case "linked":
		clauses = append(clauses, "EXISTS (SELECT 1 FROM minecraft_verifications mv WHERE mv.user_id=u.id)")
	case "unlinked":
		clauses = append(clauses, "NOT EXISTS (SELECT 1 FROM minecraft_verifications mv WHERE mv.user_id=u.id)")
	default:
		failure(w, 400, "正版筛选无效")
		return
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	var total int64
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM users u LEFT JOIN account_states s ON s.user_id=u.id"+where), args...).Scan(&total); err != nil {
		failure(w, 503, "暂时无法读取用户列表")
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT u.id,u.email,u.nickname,u.permission>=2,u.banned,COALESCE(s.email_verified,FALSE),COALESCE(s.verification_required,FALSE),u.score,u.character_limit,(SELECT COUNT(*) FROM characters c WHERE c.user_id=u.id),EXISTS (SELECT 1 FROM minecraft_verifications mv WHERE mv.user_id=u.id),u.created_at FROM users u LEFT JOIN account_states s ON s.user_id=u.id"+where+" ORDER BY u.id LIMIT ? OFFSET ?"), append(args, size, (page-1)*size)...)
	if err != nil {
		failure(w, 503, "暂时无法读取用户列表")
		return
	}
	defer rows.Close()
	items := []adminUser{}
	for rows.Next() {
		var item adminUser
		var id, score int64
		var charLimit sql.NullInt64
		if err := rows.Scan(&id, &item.Email, &item.Nickname, &item.IsAdmin, &item.Banned, &item.EmailVerified, &item.VerificationRequired, &score, &charLimit, &item.CharacterCount, &item.MinecraftLinked, &item.CreatedAt); err != nil {
			failure(w, 503, "暂时无法读取用户列表")
			return
		}
		item.ID = strconv.FormatInt(id, 10)
		item.Score = strconv.FormatInt(score, 10)
		if charLimit.Valid {
			limit := charLimit.Int64
			item.CharacterLimit = &limit
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取用户列表")
		return
	}
	respond(w, 200, map[string]any{"users": items, "total": total, "page": page, "pageSize": size})
}

func (a *Server) updateAdminUser(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		failure(w, 400, "用户编号无效")
		return
	}
	var body struct {
		Banned              *bool   `json:"banned"`
		IsAdmin             *bool   `json:"isAdmin"`
		EmailVerified       *bool   `json:"emailVerified"`
		Score               *int64  `json:"score"`
		ScoreReason         string  `json:"scoreReason"`
		NewPassword         *string `json:"newPassword"`
		NewEmail            *string `json:"newEmail"`
		CharacterLimit      *int64  `json:"characterLimit"`
		ClearCharacterLimit bool    `json:"clearCharacterLimit"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Banned == nil && body.IsAdmin == nil && body.EmailVerified == nil && body.Score == nil && body.NewPassword == nil && body.NewEmail == nil && body.CharacterLimit == nil && !body.ClearCharacterLimit {
		failure(w, 400, "请选择用户变更")
		return
	}
	if body.NewEmail != nil {
		trimmed := strings.TrimSpace(*body.NewEmail)
		if !validEmail(trimmed) {
			failure(w, 400, "新邮箱格式无效")
			return
		}
		body.NewEmail = &trimmed
	}
	if body.EmailVerified != nil && !*body.EmailVerified {
		failure(w, 400, "请选择完成邮箱验证")
		return
	}
	if body.Score != nil && (*body.Score < 0 || *body.Score > 1_000_000_000_000) {
		failure(w, 400, "积分须为 0–1000000000000 的整数")
		return
	}
	body.ScoreReason = strings.TrimSpace(body.ScoreReason)
	if utf8.RuneCountInString(body.ScoreReason) > 48 {
		failure(w, 400, "积分备注不能超过 48 个字符")
		return
	}
	for _, ch := range body.ScoreReason {
		if unicode.IsControl(ch) {
			failure(w, 400, "积分备注不能包含控制字符")
			return
		}
	}
	if body.CharacterLimit != nil && !body.ClearCharacterLimit && (*body.CharacterLimit < 0 || *body.CharacterLimit > 10000) {
		failure(w, 400, "角色上限须为 0–10000 的整数（0 表示恢复站点默认）")
		return
	}
	var updatedHash string
	if body.NewPassword != nil {
		if !credential.ValidNewPassword(*body.NewPassword) {
			failure(w, 400, "新密码须为 8–128 个字符，且同时包含英文字母、数字和符号")
			return
		}
		select {
		case a.hashes <- struct{}{}:
			updatedHash, err = credential.Hash(*body.NewPassword)
			<-a.hashes
		default:
			failure(w, 429, "密码处理繁忙，请稍后重试")
			return
		}
		if err != nil {
			failure(w, 503, "暂时无法处理密码")
			return
		}
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var currentEmail string
	var banned bool
	var permission int
	var currentScore int64
	var currentCharLimit sql.NullInt64
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT email,banned,permission,score,character_limit FROM users WHERE id=? FOR UPDATE"), id).Scan(&currentEmail, &banned, &permission, &currentScore, &currentCharLimit)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "用户不存在")
		return
	}
	if err != nil {
		failure(w, 503, "管理操作暂不可用")
		return
	}
	var verified bool
	if body.EmailVerified != nil {
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COALESCE((SELECT email_verified FROM account_states WHERE user_id=?),FALSE)"), id).Scan(&verified)
		if err != nil {
			failure(w, 503, "管理操作暂不可用")
			return
		}
	}
	nextBanned, nextPermission := banned, permission
	if body.Banned != nil {
		nextBanned = *body.Banned
	}
	if body.IsAdmin != nil {
		nextPermission = 0
		if *body.IsAdmin {
			nextPermission = 2
		}
	}
	nextCharLimit := currentCharLimit
	if body.ClearCharacterLimit || (body.CharacterLimit != nil && *body.CharacterLimit == 0) {
		nextCharLimit = sql.NullInt64{}
	} else if body.CharacterLimit != nil {
		nextCharLimit = sql.NullInt64{Int64: *body.CharacterLimit, Valid: true}
	}
	if permission >= 2 && !banned && (nextPermission < 2 || nextBanned) {
		remaining, err := a.hasOtherAvailableAdmin(r.Context(), tx, id)
		if err != nil {
			failure(w, 503, "管理操作暂不可用")
			return
		}
		if !remaining {
			failure(w, 409, "必须保留至少一个可用管理员")
			return
		}
	}
	scoreSame := body.Score == nil || *body.Score == currentScore
	limitSame := nextCharLimit == currentCharLimit
	emailSame := body.NewEmail == nil || *body.NewEmail == currentEmail
	if nextBanned == banned && nextPermission == permission && (body.EmailVerified == nil || verified) && scoreSame && body.NewPassword == nil && limitSame && emailSame {
		w.WriteHeader(204)
		return
	}
	if !emailSame {
		var occupied int
		if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM users WHERE email_key=? AND id<>?"), strings.ToLower(*body.NewEmail), id).Scan(&occupied); err != nil {
			failure(w, 503, "管理操作暂不可用")
			return
		}
		if occupied > 0 {
			failure(w, 409, "此邮箱已被其他账号使用")
			return
		}
	}
	var charLimitParam any
	var notifications []notificationDelivery
	if nextCharLimit.Valid {
		charLimitParam = nextCharLimit.Int64
	}
	_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE users SET banned=?,permission=?,character_limit=? WHERE id=?"), nextBanned, nextPermission, charLimitParam, id)
	if err == nil && !emailSame {
		_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE users SET email=?,email_key=? WHERE id=?"), *body.NewEmail, strings.ToLower(*body.NewEmail), id)
		if uniqueViolation(err) {
			failure(w, 409, "此邮箱已被其他账号使用")
			return
		}
	}
	if err == nil && body.NewPassword != nil {
		_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE users SET password_hash=?,password_method='ARGON2ID',password_salt='' WHERE id=?"), updatedHash, id)
	}
	if err == nil && (nextBanned != banned || nextPermission != permission || body.NewPassword != nil || !emailSame) {
		err = a.revokeAccountCredentials(r.Context(), tx, id)
	}
	if err == nil && body.EmailVerified != nil && !verified {
		query := "INSERT INTO account_states(user_id,email_verified,verification_required) VALUES(?,TRUE,FALSE) ON CONFLICT(user_id) DO UPDATE SET email_verified=TRUE,verification_required=FALSE"
		if a.s.Dialect == "mysql" {
			query = "INSERT INTO account_states(user_id,email_verified,verification_required) VALUES(?,TRUE,FALSE) ON DUPLICATE KEY UPDATE email_verified=TRUE,verification_required=FALSE"
		}
		_, err = tx.ExecContext(r.Context(), a.s.Bind(query), id)
		if err == nil {
			err = a.dropOIDCSignupBinding(r.Context(), tx, id)
		}
		if err == nil {
			_, err = tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM account_tokens WHERE user_id=? AND purpose='verify'"), id)
		}
		if err == nil {
			err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.verify_email", "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "emailVerified", Before: "false", After: "true"})
		}
		if err == nil {
			err = a.addNotification(r.Context(), tx, &notifications, id, "user.verify_email", "邮箱已验证", "管理员已手动验证你的邮箱。", "/user/account/profile")
		}
	}
	if err == nil && nextBanned != banned {
		action := "user.unban"
		if nextBanned {
			action = "user.ban"
		}
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, action, "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "banned", Before: strconv.FormatBool(banned), After: strconv.FormatBool(nextBanned)})
	}
	if err == nil && nextPermission != permission {
		action := "user.demote"
		if nextPermission >= 2 {
			action = "user.promote"
		}
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, action, "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "permission", Before: strconv.Itoa(permission), After: strconv.Itoa(nextPermission)})
	}
	if err == nil && !scoreSame {
		var refID string
		refID, err = randomUUID()
		if err == nil {
			err = a.recordPointChange(r.Context(), tx, id, *body.Score-currentScore, "admin", "admin:"+refID[:16])
		}
		if err == nil {
			changes := []store.AdminChange{{Field: "score", Before: strconv.FormatInt(currentScore, 10), After: strconv.FormatInt(*body.Score, 10)}}
			if body.ScoreReason != "" {
				changes = append(changes, store.AdminChange{Field: "reason", Before: "", After: body.ScoreReason})
			}
			err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.adjust_points", "user", strconv.FormatInt(id, 10), changes...)
		}
		if err == nil {
			message := fmt.Sprintf("管理员调整了你的积分（%+d），当前余额为 %d。", *body.Score-currentScore, *body.Score)
			if body.ScoreReason != "" {
				message += "\n理由：" + body.ScoreReason
			}
			err = a.addNotification(r.Context(), tx, &notifications, id, "user.adjust_points", "积分已调整", message, "/user/account/points")
		}
	}
	if err == nil && !limitSame {
		beforeStr, afterStr := "", ""
		if currentCharLimit.Valid {
			beforeStr = strconv.FormatInt(currentCharLimit.Int64, 10)
		}
		if nextCharLimit.Valid {
			afterStr = strconv.FormatInt(nextCharLimit.Int64, 10)
		}
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.character_limit", "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "character_limit", Before: beforeStr, After: afterStr})
		if err == nil {
			message := "你的角色数量上限已恢复为站点默认值。"
			if nextCharLimit.Valid {
				message = "你的角色数量上限已调整为 " + afterStr + "。"
			}
			err = a.addNotification(r.Context(), tx, &notifications, id, "user.character_limit", "角色数量上限已更新", message, "/user")
		}
	}
	if err == nil && body.NewPassword != nil {
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.reset_password", "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "password", Before: "", After: "已由管理员重置"})
	}
	if err == nil && !emailSame {
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "user.change_email", "user", strconv.FormatInt(id, 10), store.AdminChange{Field: "email", Before: currentEmail, After: *body.NewEmail})
		if err == nil {
			err = a.addNotification(r.Context(), tx, &notifications, id, "user.change_email", "绑定邮箱已更改", fmt.Sprintf("管理员已将你的绑定邮箱由 %s 更改为 %s。", currentEmail, *body.NewEmail), "/user/account/profile")
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "管理操作未完成，请重试")
		return
	}
	a.deliverNotifications(notifications)
	if !emailSame {
		a.deliverSecurityAlertEmail(currentEmail, "账号绑定邮箱已被管理员更改", fmt.Sprintf("站点管理员已将你的账号绑定邮箱由 %s 更改为 %s。\n\n若你未提出此申请或有疑问，请联系站点管理员。", currentEmail, *body.NewEmail), "/user/account/profile")
	}
	if body.NewPassword != nil {
		targetEmail := currentEmail
		if !emailSame && body.NewEmail != nil {
			targetEmail = *body.NewEmail
		}
		a.deliverSecurityAlertEmail(targetEmail, "账号密码已被管理员重置", "站点管理员已重置你的账号密码，所有网页会话与游戏令牌已下线。\n\n请向管理员获取或尽快登录并修改密码。", "/login")
	}
	w.WriteHeader(204)
}

func (a *Server) hasOtherAvailableAdmin(ctx context.Context, tx *sql.Tx, id int64) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, a.s.Bind("SELECT COUNT(*) FROM users u LEFT JOIN account_states s ON s.user_id=u.id WHERE u.id<>? AND u.permission>=2 AND u.banned=FALSE AND (COALESCE(s.verification_required,FALSE)=FALSE OR s.email_verified=TRUE)"), id).Scan(&count)
	return count > 0, err
}

type adminEvent struct {
	Changes    []store.AdminChange `json:"changes,omitempty"`
	ID         string              `json:"id"`
	ActorID    string              `json:"actorId"`
	Action     string              `json:"action"`
	TargetType string              `json:"targetType"`
	TargetID   string              `json:"targetId"`
	CreatedAt  int64               `json:"createdAt"`
}

func adminEventFilter(w http.ResponseWriter, r *http.Request) (string, []any, bool) {
	q := r.URL.Query()
	query := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(query) > 255 {
		failure(w, 400, "搜索内容不能超过 255 个字符")
		return "", nil, false
	}
	var clauses []string
	args := []any{}
	if query != "" {
		identifierOnly := strings.HasPrefix(query, "#")
		norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(query, "#")))
		if norm == "" {
			return " WHERE 1=0", nil, true
		}
		sub := "POSITION(? IN LOWER(target_id))>0"
		args = append(args, norm)
		if id, err := strconv.ParseInt(norm, 10, 64); err == nil {
			sub += " OR actor_id=?"
			args = append(args, id)
		}
		if !identifierOnly {
			sub += " OR POSITION(? IN LOWER(action))>0 OR POSITION(? IN LOWER(target_type))>0"
			args = append(args, norm, norm)
			for _, group := range []struct{ name, column string }{{"actions", "action"}, {"targets", "target_type"}, {"settings", "target_id"}} {
				for _, key := range adminEventLabelMatches(group.name, norm) {
					if group.name == "settings" {
						sub += " OR (target_type='site' AND target_id=?)"
					} else {
						sub += " OR " + group.column + "=?"
					}
					args = append(args, key)
				}
			}
			if strings.Contains("本机初始化", norm) || strings.Contains("local initialization", norm) {
				sub += " OR actor_id=0"
			}
		}
		clauses = append(clauses, "("+sub+")")
	}
	if raw := strings.TrimSpace(q.Get("from")); raw != "" {
		ts, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ts < 0 {
			failure(w, 400, "起始时间参数无效")
			return "", nil, false
		}
		clauses = append(clauses, "created_at>=?")
		args = append(args, ts)
	}
	if raw := strings.TrimSpace(q.Get("to")); raw != "" {
		ts, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || ts < 0 {
			failure(w, 400, "结束时间参数无效")
			return "", nil, false
		}
		clauses = append(clauses, "created_at<=?")
		args = append(args, ts)
	}
	if action := strings.TrimSpace(q.Get("action")); action != "" {
		if utf8.RuneCountInString(action) > 128 {
			failure(w, 400, "操作类型无效")
			return "", nil, false
		}
		clauses = append(clauses, "action=?")
		args = append(args, action)
	}
	if targetType := strings.TrimSpace(q.Get("targetType")); targetType != "" {
		if utf8.RuneCountInString(targetType) > 64 {
			failure(w, 400, "目标类型无效")
			return "", nil, false
		}
		clauses = append(clauses, "target_type=?")
		args = append(args, targetType)
	}
	if raw := strings.TrimSpace(q.Get("actorId")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 0 {
			failure(w, 400, "操作者编号无效")
			return "", nil, false
		}
		clauses = append(clauses, "actor_id=?")
		args = append(args, id)
	}
	if len(clauses) == 0 {
		return "", nil, true
	}
	return " WHERE " + strings.Join(clauses, " AND "), args, true
}

func (a *Server) adminEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	page, size, ok := adminPagination(w, r)
	if !ok {
		return
	}
	where, args, ok := adminEventFilter(w, r)
	if !ok {
		return
	}
	var total int64
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM admin_events"+where), args...).Scan(&total); err != nil {
		failure(w, 503, "暂时无法读取管理记录")
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(adminEventSelect+where+" ORDER BY created_at DESC,event_id DESC LIMIT ? OFFSET ?"), append(args, size, (page-1)*size)...)
	if err != nil {
		failure(w, 503, "暂时无法读取管理记录")
		return
	}
	defer rows.Close()
	items := []adminEvent{}
	for rows.Next() {
		var item adminEvent
		var actor int64
		var details string
		if err := rows.Scan(&item.ID, &actor, &item.Action, &item.TargetType, &item.TargetID, &item.CreatedAt, &details); err != nil {
			failure(w, 503, "暂时无法读取管理记录")
			return
		}
		item.ActorID = strconv.FormatInt(actor, 10)
		if err := json.Unmarshal([]byte(details), &item.Changes); err != nil {
			failure(w, 503, "暂时无法读取管理记录")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取管理记录")
		return
	}
	respond(w, 200, map[string]any{"events": items, "total": total, "page": page, "pageSize": size})
}

func csvCell(value string) string {
	if value != "" && strings.ContainsRune("=+-@", []rune(value)[0]) {
		return "'" + value
	}
	return value
}

const adminEventSelect = "SELECT event_id,actor_id,action,target_type,target_id,created_at,COALESCE((SELECT details_json FROM admin_event_changes c WHERE c.event_id=admin_events.event_id),'[]') FROM admin_events"

func (a *Server) exportAdminEvents(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.adminRead(w, r)
	if !ok {
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		failure(w, 400, "导出格式仅支持 csv 或 json")
		return
	}
	where, args, ok := adminEventFilter(w, r)
	if !ok {
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(adminEventSelect+where+" ORDER BY created_at DESC,event_id DESC"), args...)
	if err != nil {
		failure(w, 503, "暂时无法导出管理记录")
		return
	}
	defer rows.Close()
	if format == "json" {
		items := []adminEvent{}
		for rows.Next() {
			var item adminEvent
			var actorID int64
			var details string
			if err := rows.Scan(&item.ID, &actorID, &item.Action, &item.TargetType, &item.TargetID, &item.CreatedAt, &details); err != nil {
				failure(w, 503, "暂时无法导出管理记录")
				return
			}
			item.ActorID = strconv.FormatInt(actorID, 10)
			if err := json.Unmarshal([]byte(details), &item.Changes); err != nil {
				item.Changes = nil
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
			failure(w, 503, "暂时无法导出管理记录")
			return
		}
		eventsBytes, _ := json.Marshal(items)
		sum := sha256.Sum256(eventsBytes)
		q := r.URL.Query()
		payload := map[string]any{
			"formatVersion": 1,
			"exportedAt":    time.Now().UTC().Format(time.RFC3339),
			"exportedBy":    strconv.FormatInt(actor.ID, 10),
			"filters": map[string]string{
				"q":          q.Get("q"),
				"from":       q.Get("from"),
				"to":         q.Get("to"),
				"action":     q.Get("action"),
				"targetType": q.Get("targetType"),
				"actorId":    q.Get("actorId"),
			},
			"total":  len(items),
			"sha256": hex.EncodeToString(sum[:]),
			"events": items,
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="wishingskin-audit-export.json"`)
		_ = json.NewEncoder(w).Encode(payload)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="wishingskin-admin-events.csv"`)
	writer := csv.NewWriter(w)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	if err := writer.Write([]string{"id", "actor_id", "action", "target_type", "target_id", "created_at", "changes"}); err != nil {
		return
	}
	for rows.Next() {
		var id, action, targetType, targetID, details string
		var actorID, created int64
		if err := rows.Scan(&id, &actorID, &action, &targetType, &targetID, &created, &details); err != nil {
			return
		}
		if err := writer.Write([]string{csvCell(id), fmt.Sprintf("%d", actorID), csvCell(action), csvCell(targetType), csvCell(targetID), fmt.Sprintf("%d", created), csvCell(details)}); err != nil {
			return
		}
	}
	writer.Flush()
}
