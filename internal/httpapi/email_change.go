package httpapi

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/credential"
)

const emailChangeLifetime = 30 * time.Minute

func (a *Server) accountEmailChange(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	var pendingEmail string
	var expiresAt int64
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,expires_at FROM email_change_requests WHERE user_id=? AND expires_at>?"), u.ID, time.Now().Unix()).Scan(&pendingEmail, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		respond(w, 200, map[string]any{"pendingEmail": "", "expiresAt": int64(0)})
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取更换邮箱状态")
		return
	}
	respond(w, 200, map[string]any{"pendingEmail": pendingEmail, "expiresAt": expiresAt})
}

func (a *Server) requestEmailChange(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewEmail        string `json:"newEmail"`
	}
	if !decode(w, r, &body) {
		return
	}
	body.NewEmail = strings.TrimSpace(body.NewEmail)
	if !validEmail(body.NewEmail) {
		failure(w, 400, "新邮箱格式无效")
		return
	}
	if strings.EqualFold(body.NewEmail, u.Email) {
		failure(w, 400, "新邮箱不能与当前绑定邮箱相同")
		return
	}
	if len(body.CurrentPassword) == 0 || len(body.CurrentPassword) > 1024 {
		failure(w, 400, "当前密码不正确")
		return
	}
	allowed, err := a.registrationEmailAllowed(r.Context(), a.s.DB, body.NewEmail)
	if err != nil {
		failure(w, 503, "暂时无法读取邮箱策略设置")
		return
	}
	if !allowed {
		failure(w, 400, "该邮箱域名不在允许范围内")
		return
	}
	select {
	case a.hashes <- struct{}{}:
		defer func() { <-a.hashes }()
	default:
		failure(w, 429, "密码处理繁忙，请稍后重试")
		return
	}
	var hash, method, salt string
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT password_hash,password_method,password_salt FROM users WHERE id=?"), u.ID).Scan(&hash, &method, &salt)
	if err != nil {
		failure(w, 503, "暂时无法发送更换邮箱确认邮件")
		return
	}
	ok, err := credential.Verify(method, hash, salt, body.CurrentPassword)
	if err != nil || !ok {
		failure(w, 400, "当前密码不正确")
		return
	}
	newEmailKey := strings.ToLower(body.NewEmail)
	var occupied int
	if err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM users WHERE email_key=? AND id<>?"), newEmailKey, u.ID).Scan(&occupied); err != nil {
		failure(w, 503, "暂时无法校验邮箱是否可用")
		return
	}
	if occupied > 0 {
		failure(w, 409, "此邮箱已被其他账号使用")
		return
	}
	accountKey := "email-change:" + strconv.FormatInt(u.ID, 10)
	if !a.mailLimit.allowKey(accountKey) || !a.mailCooldown.allowKey(accountKey) || !a.mailAllowance(w, r, body.NewEmail) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "邮件请求过于频繁，请稍后重试")
		return
	}
	sender, ok := a.acquireMail(w, r)
	if !ok {
		return
	}
	defer func() { <-a.mailSlots }()
	mailToken, err := a.sendAccountMail(r.Context(), sender, body.NewEmail, "change-email")
	if err != nil {
		failure(w, 503, "确认邮件发送失败，请稍后重试")
		return
	}
	expiresAt := time.Now().Add(emailChangeLifetime).Unix()
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法保存更换邮箱请求")
		return
	}
	defer tx.Rollback()
	u.credentialHash = hash
	err = a.lockAuthenticatedUser(r.Context(), tx, u)
	if err == nil {
		err = a.lockWebSession(r.Context(), tx, u.ID, token)
	}
	if errors.Is(err, errCredentials) {
		failure(w, 401, "账号凭据已变化，请重新登录")
		return
	}
	if err == nil {
		allowed, err = a.registrationEmailAllowed(r.Context(), tx, body.NewEmail)
		if err == nil && !allowed {
			failure(w, 400, "该邮箱域名不在允许范围内")
			return
		}
	}
	if err == nil {
		var currentEmail string
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT email FROM users WHERE id=?"), u.ID).Scan(&currentEmail)
		if err == nil && strings.EqualFold(body.NewEmail, currentEmail) {
			failure(w, 400, "新邮箱不能与当前绑定邮箱相同")
			return
		}
	}
	if err == nil {
		err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM users WHERE email_key=? AND id<>?"), newEmailKey, u.ID).Scan(&occupied)
		if err == nil && occupied > 0 {
			failure(w, 409, "此邮箱已被其他账号使用")
			return
		}
	}
	if err == nil {
		_, err = tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM email_change_requests WHERE user_id=?"), u.ID)
	}
	if err == nil {
		_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO email_change_requests(user_id,new_email,new_email_key,token_hash,expires_at) VALUES(?,?,?,?,?)"), u.ID, body.NewEmail, newEmailKey, tokenHash(mailToken), expiresAt)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法保存更换邮箱请求")
		return
	}
	respond(w, 202, map[string]any{
		"message":      "确认邮件已提交发送到新邮箱，请在 30 分钟内查收并完成确认。",
		"pendingEmail": body.NewEmail,
		"expiresAt":    expiresAt,
	})
}

func (a *Server) cancelEmailChange(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法取消更换邮箱")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM email_change_requests WHERE user_id=?"), u.ID); err != nil {
		failure(w, 503, "暂时无法取消更换邮箱")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法取消更换邮箱")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) confirmEmailChange(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.passwordLimit.allow(r) {
		failure(w, 429, "操作尝试过于频繁，请稍后重试")
		return
	}
	var body struct{ Token string }
	if !decode(w, r, &body) {
		return
	}
	if len(body.Token) != 64 {
		accountTokenError(w, errCredentials)
		return
	}
	hash := tokenHash(body.Token)
	now := time.Now().Unix()
	var userID int64
	err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT user_id FROM email_change_requests WHERE token_hash=? AND expires_at>?"), hash, now).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		accountTokenError(w, errCredentials)
		return
	}
	if err != nil {
		accountTokenError(w, err)
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		accountTokenError(w, err)
		return
	}
	defer tx.Rollback()
	var oldEmail string
	var banned bool
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT email,banned FROM users WHERE id=? FOR UPDATE"), userID).Scan(&oldEmail, &banned)
	if errors.Is(err, sql.ErrNoRows) || err == nil && banned {
		accountTokenError(w, errCredentials)
		return
	}
	if err != nil {
		accountTokenError(w, err)
		return
	}
	var newEmail, newEmailKey string
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,new_email_key FROM email_change_requests WHERE user_id=? AND token_hash=? AND expires_at>? FOR UPDATE"), userID, hash, time.Now().Unix()).Scan(&newEmail, &newEmailKey)
	if errors.Is(err, sql.ErrNoRows) {
		accountTokenError(w, errCredentials)
		return
	}
	if err != nil {
		accountTokenError(w, err)
		return
	}
	allowed, err := a.registrationEmailAllowed(r.Context(), tx, newEmail)
	if err != nil {
		accountTokenError(w, err)
		return
	}
	if !allowed {
		failure(w, 400, "该邮箱域名不在允许范围内")
		return
	}
	var occupied int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM users WHERE email_key=? AND id<>?"), newEmailKey, userID).Scan(&occupied); err != nil {
		accountTokenError(w, err)
		return
	}
	if occupied > 0 {
		failure(w, 409, "此邮箱已被其他账号使用")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE users SET email=?,email_key=? WHERE id=?"), newEmail, newEmailKey, userID); err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "此邮箱已被其他账号使用")
			return
		}
		accountTokenError(w, err)
		return
	}
	query := "INSERT INTO account_states(user_id,email_verified,verification_required) VALUES(?,TRUE,FALSE) ON CONFLICT(user_id) DO UPDATE SET email_verified=TRUE,verification_required=FALSE"
	if a.s.Dialect == "mysql" {
		query = "INSERT INTO account_states(user_id,email_verified,verification_required) VALUES(?,TRUE,FALSE) ON DUPLICATE KEY UPDATE email_verified=TRUE,verification_required=FALSE"
	}
	var notifications []notificationDelivery
	_, err = tx.ExecContext(r.Context(), a.s.Bind(query), userID)
	if err == nil {
		err = a.revokeAccountCredentials(r.Context(), tx, userID)
	}
	if err == nil {
		err = a.addNotification(r.Context(), tx, &notifications, userID, "account.email_changed", "绑定邮箱已更改", fmt.Sprintf("你的账号绑定邮箱已由 %s 更改为 %s。", oldEmail, newEmail), "/user/account/profile")
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		accountTokenError(w, err)
		return
	}
	a.deliverNotifications(notifications)
	w.WriteHeader(http.StatusNoContent)
}
