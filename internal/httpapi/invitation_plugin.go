package httpapi

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/securebox"
	"github.com/WishingSkin/WishingSkin/internal/store"
)

type invitationOptions struct {
	Enabled  bool `json:"enabled"`
	Required bool `json:"required"`
}
type invitationMigrationStats struct {
	Total  int64 `json:"total"`
	Unused int64 `json:"unused"`
	Used   int64 `json:"used"`
}
type settingReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (a *Server) invitationOptions(ctx context.Context, reader settingReader, mode string) (invitationOptions, error) {
	result := invitationOptions{Enabled: mode == "invitation", Required: mode == "invitation"}
	var raw string
	err := reader.QueryRowContext(ctx, "SELECT value FROM settings WHERE setting_key='official_invitation'").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	err = json.Unmarshal([]byte(raw), &result)
	if err == nil {
		var enabled bool
		pluginErr := reader.QueryRowContext(ctx, "SELECT enabled FROM plugins WHERE plugin_id='wishingskin.invitations'").Scan(&enabled)
		if errors.Is(pluginErr, sql.ErrNoRows) {
			enabled = true
		} else if pluginErr != nil {
			return result, pluginErr
		}
		if !enabled {
			result = invitationOptions{}
		}
	}
	return result, err
}
func (a *Server) invitationPlugin(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	var mode string
	err := a.s.DB.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='registration_mode'").Scan(&mode)
	if err != nil {
		failure(w, 503, "暂时无法读取插件设置")
		return
	}
	value, err := a.invitationOptions(r.Context(), a.s.DB, mode)
	if err != nil {
		failure(w, 503, "暂时无法读取插件设置")
		return
	}
	var stats invitationMigrationStats
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*),COALESCE(SUM(CASE WHEN remaining_uses>0 THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN remaining_uses=0 THEN 1 ELSE 0 END),0) FROM invitation_codes WHERE source_id IS NOT NULL")).Scan(&stats.Total, &stats.Unused, &stats.Used); err != nil {
		failure(w, 503, "暂时无法读取邀请码迁移统计")
		return
	}
	respond(w, 200, map[string]any{"enabled": value.Enabled, "required": value.Required, "migration": stats})
}
func (a *Server) updateInvitationPlugin(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body invitationOptions
	if !decode(w, r, &body) {
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var mode string
	err := tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='registration_mode' FOR UPDATE").Scan(&mode)
	if err == nil {
		err = a.putSetting(r.Context(), tx, "official_invitation", body)
	}
	if err == nil {
		_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE plugins SET enabled=? WHERE plugin_id='wishingskin.invitations'"), body.Enabled)
	}
	if err == nil && mode == "invitation" {
		_, err = tx.ExecContext(r.Context(), "UPDATE settings SET value='open' WHERE setting_key='registration_mode'")
	}
	if err == nil {
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "plugin.invitations", "site", "invitations")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法保存插件设置")
		return
	}
	respond(w, 200, body)
}
func (a *Server) createInvitationBatch(w http.ResponseWriter, r *http.Request) {
	a.generateInvitations(w, r, true)
}
var customCodePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{3,31}$`)

func normalizeCustomCode(raw string) (string, bool) {
	code := strings.TrimSpace(raw)
	if !customCodePattern.MatchString(code) {
		return "", false
	}
	return code, true
}

func (a *Server) generateInvitations(w http.ResponseWriter, r *http.Request, batch bool) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		Count      *int   `json:"count"`
		MaxUses    *int   `json:"maxUses"`
		Uses       *int   `json:"uses"`
		Hours      *int   `json:"hours"`
		Permanent  *bool  `json:"permanent"`
		CustomCode string `json:"customCode"`
	}
	if !decode(w, r, &body) {
		return
	}
	customRaw := strings.TrimSpace(body.CustomCode)
	isCustom := customRaw != ""
	customCode := ""
	count := 0
	if isCustom {
		if body.Count != nil && *body.Count != 1 {
			failure(w, 400, "自定义邀请码每次仅可创建 1 个")
			return
		}
		var valid bool
		customCode, valid = normalizeCustomCode(customRaw)
		if !valid {
			failure(w, 400, "自定义邀请码须为 4–32 位英文字母、数字、连字符或下划线，且以字母或数字开头")
			return
		}
		count = 1
	} else {
		if body.Count != nil {
			count = *body.Count
		} else if !batch {
			count = 1
		}
		if count < 1 || count > 100 || !batch && count != 1 {
			failure(w, 400, "批量数量须为 1–100")
			return
		}
	}
	maxUses, hours := 1, 0
	if body.Uses != nil {
		maxUses = *body.Uses
	}
	if body.MaxUses != nil {
		maxUses = *body.MaxUses
	}
	if body.Hours != nil {
		hours = *body.Hours
	}
	if maxUses < 1 || maxUses > 1000 || body.Uses != nil && *body.Uses != maxUses {
		failure(w, 400, "邀请码使用次数无效")
		return
	}
	if hours < 0 || hours > 8760 || hours > 0 && body.Permanent != nil && *body.Permanent {
		failure(w, 400, "邀请码有效期无效")
		return
	}
	if len(a.cfg.SettingsKey) != 32 {
		failure(w, 503, "本地设置密钥尚不可用，无法安全保存邀请码")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var mode string
	err := tx.QueryRowContext(r.Context(), "SELECT value FROM settings WHERE setting_key='registration_mode' FOR UPDATE").Scan(&mode)
	if err != nil {
		failure(w, 503, "暂时无法创建邀请码")
		return
	}
	options, err := a.invitationOptions(r.Context(), tx, mode)
	if err != nil {
		failure(w, 503, "暂时无法读取插件设置")
		return
	}
	if !options.Enabled {
		failure(w, 409, "请先启用官方邀请码插件")
		return
	}
	codes := make([]string, 0, count)
	generatedAt := time.Now().Unix()
	var expiresAt int64
	if hours > 0 {
		expiresAt = generatedAt + int64(hours)*3600
	}
	conflict := false
	for range count {
		var code string
		if isCustom {
			code = customCode
		} else {
			var e error
			code, e = secret()
			if e != nil {
				err = e
				break
			}
		}
		sealed, sealErr := securebox.Seal(a.cfg.SettingsKey, code, "wishingskin:invitation_code:v1")
		if sealErr != nil {
			err = sealErr
			break
		}
		_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO invitation_codes(code_hash,expires_at,remaining_uses,encrypted_code,generated_at) VALUES(?,?,?,?,?)"), tokenHash(code), expiresAt, maxUses, sealed, generatedAt)
		if err != nil {
			if uniqueViolation(err) {
				conflict = true
			}
			break
		}
		codes = append(codes, code)
	}
	if conflict {
		failure(w, 409, "该邀请码已存在")
		return
	}
	if err == nil {
		target := "batch"
		if !batch || isCustom {
			target = tokenHash(codes[0])
		}
		changes := []store.AdminChange{
			{Field: "count", After: strconv.Itoa(count)},
			{Field: "maxUses", After: strconv.Itoa(maxUses)},
			{Field: "hours", After: strconv.Itoa(hours)},
		}
		if isCustom {
			changes = append(changes, store.AdminChange{Field: "custom", After: "true"})
		}
		err = a.s.RecordAdminEvent(r.Context(), tx, u.ID, "invitation.create", "invitation", target, changes...)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法创建邀请码")
		return
	}
	result := map[string]any{"expiresAt": expiresAt, "remainingUses": maxUses, "maxUses": maxUses}
	if batch {
		result["codes"] = codes
	} else {
		result["code"] = codes[0]
	}
	respond(w, 201, result)
}

type exportInvitation struct {
	Code         string
	Status       string
	Remaining    int
	ExpiresAt    int64
	GeneratedAt  int64
	UsedAt       sql.NullInt64
	SourceUserID sql.NullInt64
}

func (a *Server) exportInvitationCodes(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	filter := strings.TrimSpace(r.URL.Query().Get("status"))
	if filter == "" || filter == "unused" {
		filter = "available"
	}
	if filter != "available" && filter != "all" {
		failure(w, 400, "邀请码筛选条件无效")
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format != "txt" && format != "csv" {
		failure(w, 400, "邀请码导出格式无效")
		return
	}
	if len(a.cfg.SettingsKey) != 32 {
		failure(w, 503, "本地设置密钥尚不可用，无法导出邀请码")
		return
	}
	where := " WHERE encrypted_code IS NOT NULL"
	now := time.Now().Unix()
	var args []any
	if filter == "available" {
		where += " AND remaining_uses>0 AND (expires_at=0 OR expires_at>?)"
		args = append(args, now)
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT encrypted_code,remaining_uses,expires_at,generated_at,used_at,source_user_id FROM invitation_codes"+where+" ORDER BY generated_at,code_hash"), args...)
	if err != nil {
		failure(w, 503, "暂时无法读取邀请码")
		return
	}
	decrypted := make([]exportInvitation, 0)
	for rows.Next() {
		var sealed sql.NullString
		var item exportInvitation
		if err := rows.Scan(&sealed, &item.Remaining, &item.ExpiresAt, &item.GeneratedAt, &item.UsedAt, &item.SourceUserID); err != nil {
			rows.Close()
			failure(w, 503, "暂时无法读取邀请码")
			return
		}
		if !sealed.Valid {
			rows.Close()
			failure(w, 503, "存在未加密的邀请码，无法安全导出")
			return
		}
		item.Code, err = securebox.Open(a.cfg.SettingsKey, sealed.String, "wishingskin:invitation_code:v1")
		if err != nil {
			rows.Close()
			failure(w, 503, "邀请码密文无法解密，请检查本地设置密钥")
			return
		}
		switch {
		case item.Remaining <= 0:
			item.Status = "used"
		case item.ExpiresAt > 0 && item.ExpiresAt <= now:
			item.Status = "expired"
		default:
			item.Status = "unused"
		}
		decrypted = append(decrypted, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		failure(w, 503, "暂时无法读取邀请码")
		return
	}
	rows.Close()
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "invitation.export", "invitation", fmt.Sprintf("status=%s,count=%d", filter, len(decrypted))); err != nil || tx.Commit() != nil {
		_ = tx.Rollback()
		failure(w, 503, "无法记录邀请码导出操作")
		return
	}
	if format == "txt" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="wishingskin-invitations.txt"`)
		for _, item := range decrypted {
			_, _ = fmt.Fprintln(w, item.Code)
		}
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="wishingskin-invitations.csv"`)
	writer := csv.NewWriter(w)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_ = writer.Write([]string{"code", "status", "remaining_uses", "expires_at", "generated_at", "used_at", "source_user_id"})
	for _, item := range decrypted {
		expiresAt := ""
		if item.ExpiresAt != 0 {
			expiresAt = strconv.FormatInt(item.ExpiresAt, 10)
		}
		usedAt := ""
		if item.UsedAt.Valid {
			usedAt = strconv.FormatInt(item.UsedAt.Int64, 10)
		}
		sourceUser := ""
		if item.SourceUserID.Valid {
			sourceUser = strconv.FormatInt(item.SourceUserID.Int64, 10)
		}
		_ = writer.Write([]string{item.Code, item.Status, strconv.Itoa(item.Remaining), expiresAt, strconv.FormatInt(item.GeneratedAt, 10), usedAt, sourceUser})
	}
	writer.Flush()
}

type invitationCodeView struct {
	ID            string `json:"id"`
	Code          string `json:"code"`
	RemainingUses int    `json:"remainingUses"`
	ExpiresAt     int64  `json:"expiresAt"`
	GeneratedAt   int64  `json:"generatedAt"`
	UsedAt        *int64 `json:"usedAt"`
	Status        string `json:"status"`
}

func (a *Server) listInvitationCodes(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	limit := 10
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 50 {
			failure(w, 400, "查询数量须为 1–50")
			return
		}
		limit = n
	}
	if len(a.cfg.SettingsKey) != 32 {
		failure(w, 503, "本地设置密钥尚不可用，无法读取邀请码")
		return
	}
	var total int64
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM invitation_codes")).Scan(&total); err != nil {
		failure(w, 503, "暂时无法读取邀请码")
		return
	}
	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind(
		"SELECT code_hash,encrypted_code,remaining_uses,expires_at,generated_at,used_at FROM invitation_codes ORDER BY generated_at DESC,code_hash DESC LIMIT ?"), limit)
	if err != nil {
		failure(w, 503, "暂时无法读取邀请码")
		return
	}
	defer rows.Close()
	now := time.Now().Unix()
	items := make([]invitationCodeView, 0)
	for rows.Next() {
		var sealed sql.NullString
		var usedAt sql.NullInt64
		var item invitationCodeView
		if err := rows.Scan(&item.ID, &sealed, &item.RemainingUses, &item.ExpiresAt, &item.GeneratedAt, &usedAt); err != nil {
			failure(w, 503, "暂时无法读取邀请码")
			return
		}
		if sealed.Valid {
			plain, err := securebox.Open(a.cfg.SettingsKey, sealed.String, "wishingskin:invitation_code:v1")
			if err != nil {
				failure(w, 503, "邀请码密文无法解密，请检查本地设置密钥")
				return
			}
			item.Code = plain
		}
		if usedAt.Valid {
			v := usedAt.Int64
			item.UsedAt = &v
		}
		switch {
		case item.RemainingUses <= 0:
			item.Status = "exhausted"
		case item.ExpiresAt > 0 && item.ExpiresAt <= now:
			item.Status = "expired"
		default:
			item.Status = "available"
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		failure(w, 503, "暂时无法读取邀请码")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, map[string]any{"codes": items, "total": total})
}

func (a *Server) revokeInvitationCode(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if !isHexID(id, 64) {
		failure(w, 404, "邀请码不存在")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var remaining int
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT remaining_uses FROM invitation_codes WHERE code_hash=? FOR UPDATE"), id).Scan(&remaining)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "邀请码不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法停用邀请码")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE invitation_codes SET remaining_uses=0 WHERE code_hash=?"), id); err != nil {
		failure(w, 503, "暂时无法停用邀请码")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "invitation.revoke", "invitation", id, store.AdminChange{Field: "remainingUses", Before: strconv.Itoa(remaining), After: "0"}); err != nil {
		failure(w, 503, "暂时无法记录停用操作")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法停用邀请码")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
