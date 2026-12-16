package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/credential"
)

const (
	emailChangeLifetime        = 30 * time.Minute
	emailChangeOldCodeLifetime = 15 * time.Minute
)

func randomSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func emailChangeOldCodeHash(userID int64, code string) string {
	return tokenHash("email-change-old:" + strconv.FormatInt(userID, 10) + ":" + strings.TrimSpace(code))
}

func (a *Server) sendOldEmailVerifyCode(ctx context.Context, sender MailSender, oldEmail, newEmail, code string) error {
	if notifier, ok := sender.(notificationMailSender); ok {
		body := fmt.Sprintf("你正在申请将账号绑定邮箱更换为 %s。\n\n请在 15 分钟内输入以下 6 位安全验证码以继续：\n%s\n\n若非本人操作，请立即修改登录密码并检查已登录设备。", newEmail, code)
		return notifier.SendNotification(ctx, oldEmail, "更换绑定邮箱安全验证码", body, "")
	}
	return sender.Send(ctx, oldEmail, "change-email-old", a.cfg.PublicURL+"/#email-change-old="+code)
}

func (a *Server) precheckTOTPInput(ctx context.Context, userID int64, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	secret, enabled, _, err := a.readTOTP(ctx, userID)
	if err != nil || !enabled {
		return false
	}
	if len(code) == 6 {
		_, ok := validTOTP(secret, code, a.totpNow())
		return ok
	}
	if len(code) == 21 {
		var count int
		if err := a.s.DB.QueryRowContext(ctx, a.s.Bind("SELECT COUNT(*) FROM user_totp_recovery WHERE user_id=? AND code_hash=?"), userID, totpRecoveryHash(userID, code)).Scan(&count); err == nil && count == 1 {
			return true
		}
	}
	return false
}

func (a *Server) accountEmailChange(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), a.s.DB, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取更换邮箱状态")
		return
	}
	var pendingEmail, stage, oldVerifiedVia string
	var expiresAt, oldVerifyExpiresAt int64
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,stage,expires_at,old_verify_expires_at,old_verified_via FROM email_change_requests WHERE user_id=? AND expires_at>?"), u.ID, time.Now().Unix()).Scan(&pendingEmail, &stage, &expiresAt, &oldVerifyExpiresAt, &oldVerifiedVia)
	if errors.Is(err, sql.ErrNoRows) {
		respond(w, 200, map[string]any{
			"pendingEmail":         "",
			"stage":                "",
			"expiresAt":            int64(0),
			"oldVerifyExpiresAt":   int64(0),
			"oldVerifiedVia":       "",
			"currentEmailVerified": u.EmailVerified,
			"fallbackMethods": map[string]bool{
				"totp":    state.TOTPEnabled,
				"passkey": state.PasskeyCount > 0,
			},
		})
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取更换邮箱状态")
		return
	}
	if stage == "" {
		stage = "verify_new"
	}
	respond(w, 200, map[string]any{
		"pendingEmail":         pendingEmail,
		"stage":                stage,
		"expiresAt":            expiresAt,
		"oldVerifyExpiresAt":   oldVerifyExpiresAt,
		"oldVerifiedVia":       oldVerifiedVia,
		"currentEmailVerified": u.EmailVerified,
		"fallbackMethods": map[string]bool{
			"totp":    state.TOTPEnabled,
			"passkey": state.PasskeyCount > 0,
		},
	})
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
		VerifyMethod    string `json:"verifyMethod"`
		TOTPCode        string `json:"totpCode"`
		StepUpToken     string `json:"stepUpToken"`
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
	via := strings.TrimSpace(body.VerifyMethod)
	if via == "" {
		via = "old_email"
	}
	if via != "old_email" && via != "totp" && via != "passkey" {
		failure(w, 400, "不支持的旧邮箱验证方式")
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
		failure(w, 503, "暂时无法发起更换邮箱请求")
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

	if via == "totp" {
		if !a.totpLimit.allow(r) || !a.totpLimit.allowKey("account:"+strconv.FormatInt(u.ID, 10)) {
			w.Header().Set("Retry-After", "300")
			failure(w, 429, "验证尝试过于频繁，请稍后重试")
			return
		}
		if !a.precheckTOTPInput(r.Context(), u.ID, body.TOTPCode) {
			failure(w, 400, "备选 TOTP 验证码或恢复码无效")
			return
		}
	} else if via == "passkey" {
		if !a.totpLimit.allow(r) || !a.totpLimit.allowKey("account:"+strconv.FormatInt(u.ID, 10)) {
			w.Header().Set("Retry-After", "300")
			failure(w, 429, "验证尝试过于频繁，请稍后重试")
			return
		}
		var su struct {
			UserID int64 `json:"userId"`
		}
		if suUID, suErr := a.peekAuthChallenge(r.Context(), a.s.DB, body.StepUpToken, purposeStepUpVerified, &su); suErr != nil || suUID != u.ID {
			failure(w, 400, "备选 Passkey 验证凭据无效或已过期，请重试")
			return
		}
	}

	accountKey := "email-change:" + strconv.FormatInt(u.ID, 10)
	limitEmail := u.Email
	if via != "old_email" {
		limitEmail = body.NewEmail
	}
	if !a.mailLimit.allowKey(accountKey) || !a.mailCooldown.allowKey(accountKey) || !a.mailAllowance(w, r, limitEmail) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "邮件请求过于频繁，请稍后重试")
		return
	}
	sender, ok := a.acquireMail(w, r)
	if !ok {
		return
	}
	defer func() { <-a.mailSlots }()

	var stage, oldVerifyHash, mailTokenHash string
	var oldVerifyExpiresAt int64
	var oldVerifiedVia string
	now := time.Now()
	expiresAt := now.Add(emailChangeLifetime).Unix()

	if via == "old_email" {
		code, codeErr := randomSixDigitCode()
		if codeErr != nil {
			failure(w, 503, "无法生成原邮箱验证码")
			return
		}
		if sendErr := a.sendOldEmailVerifyCode(r.Context(), sender, u.Email, body.NewEmail, code); sendErr != nil {
			failure(w, 503, "原邮箱验证码发送失败，请稍后重试或改用其他验证方式")
			return
		}
		stage = "verify_old"
		oldVerifyHash = emailChangeOldCodeHash(u.ID, code)
		oldVerifyExpiresAt = now.Add(emailChangeOldCodeLifetime).Unix()
	} else {
		mailToken, sendErr := a.sendAccountMail(r.Context(), sender, body.NewEmail, "change-email")
		if sendErr != nil {
			failure(w, 503, "确认邮件发送失败，请稍后重试")
			return
		}
		stage = "verify_new"
		mailTokenHash = tokenHash(mailToken)
		oldVerifiedVia = via
	}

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
	if err == nil && via == "totp" {
		state, sErr := a.loadTwoFactorState(r.Context(), tx, u.ID)
		if sErr != nil {
			err = sErr
		} else if !state.TOTPEnabled {
			failure(w, 400, "当前账号未启用 TOTP 验证器")
			return
		} else if cErr := a.consumeTOTP(r.Context(), tx, u.ID, body.TOTPCode); cErr != nil {
			failure(w, 400, "备选 TOTP 验证码或恢复码无效")
			return
		}
	} else if err == nil && via == "passkey" {
		var su struct {
			UserID int64 `json:"userId"`
		}
		if suUID, suErr := a.consumeAuthChallengeTx(r.Context(), tx, body.StepUpToken, purposeStepUpVerified, &su); suErr != nil || suUID != u.ID {
			failure(w, 400, "备选 Passkey 验证凭据无效或已过期，请重试")
			return
		}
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
		_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO email_change_requests(user_id,new_email,new_email_key,token_hash,expires_at,stage,old_verify_hash,old_verify_expires_at,old_verified_via) VALUES(?,?,?,?,?,?,?,?,?)"),
			u.ID, body.NewEmail, newEmailKey, mailTokenHash, expiresAt, stage, oldVerifyHash, oldVerifyExpiresAt, oldVerifiedVia)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法保存更换邮箱请求")
		return
	}
	msg := "验证码已发送至原绑定邮箱，请在 15 分钟内输入验证码以继续。"
	if stage == "verify_new" {
		msg = "身份验证已通过，确认邮件已提交发送到新邮箱，请在 30 分钟内查收并完成确认。"
	}
	respond(w, 202, map[string]any{
		"message":            msg,
		"stage":              stage,
		"pendingEmail":       body.NewEmail,
		"expiresAt":          expiresAt,
		"oldVerifyExpiresAt": oldVerifyExpiresAt,
		"oldVerifiedVia":     oldVerifiedVia,
	})
}

func (a *Server) verifyOldEmailChange(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	if !a.totpLimit.allow(r) || !a.totpLimit.allowKey("email-change-old:"+strconv.FormatInt(u.ID, 10)) {
		w.Header().Set("Retry-After", "300")
		failure(w, 429, "验证尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		Code         string `json:"code"`
		VerifyMethod string `json:"verifyMethod"`
		TOTPCode     string `json:"totpCode"`
		StepUpToken  string `json:"stepUpToken"`
	}
	if !decode(w, r, &body) {
		return
	}
	via := strings.TrimSpace(body.VerifyMethod)
	if via == "" {
		via = "old_email"
	}
	if via != "old_email" && via != "totp" && via != "passkey" {
		failure(w, 400, "不支持的验证方式")
		return
	}

	now := time.Now().Unix()
	var newEmail, stage, oldVerifyHash string
	var expiresAt, oldVerifyExpiresAt int64
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,stage,expires_at,old_verify_hash,old_verify_expires_at FROM email_change_requests WHERE user_id=? AND expires_at>?"), u.ID, now).Scan(&newEmail, &stage, &expiresAt, &oldVerifyHash, &oldVerifyExpiresAt)
	if errors.Is(err, sql.ErrNoRows) || stage != "verify_old" {
		failure(w, 400, "没有待验证原邮箱的更换申请，请重新发起")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取更换邮箱状态")
		return
	}

	switch via {
	case "old_email":
		code := strings.TrimSpace(body.Code)
		if len(code) != 6 || oldVerifyExpiresAt <= now || oldVerifyHash == "" || subtle.ConstantTimeCompare([]byte(emailChangeOldCodeHash(u.ID, code)), []byte(oldVerifyHash)) != 1 {
			failure(w, 400, "原邮箱验证码无效或已过期，请重试或改用其他验证方式")
			return
		}
	case "totp":
		if !a.precheckTOTPInput(r.Context(), u.ID, body.TOTPCode) {
			failure(w, 400, "备选 TOTP 验证码或恢复码无效")
			return
		}
	case "passkey":
		var su struct {
			UserID int64 `json:"userId"`
		}
		if suUID, suErr := a.peekAuthChallenge(r.Context(), a.s.DB, body.StepUpToken, purposeStepUpVerified, &su); suErr != nil || suUID != u.ID {
			failure(w, 400, "备选 Passkey 验证凭据无效或已过期，请重试")
			return
		}
	}

	if !a.mailAllowance(w, r, newEmail) {
		return
	}
	sender, ok := a.acquireMail(w, r)
	if !ok {
		return
	}
	defer func() { <-a.mailSlots }()
	mailToken, err := a.sendAccountMail(r.Context(), sender, newEmail, "change-email")
	if err != nil {
		failure(w, 503, "新邮箱确认邮件发送失败，请稍后重试")
		return
	}

	newExpiresAt := time.Now().Add(emailChangeLifetime).Unix()
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法更新更换邮箱状态")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var lockedNewEmail, lockedStage, lockedOldHash string
	var lockedExp, lockedOldExp int64
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,stage,expires_at,old_verify_hash,old_verify_expires_at FROM email_change_requests WHERE user_id=? AND expires_at>? FOR UPDATE"), u.ID, time.Now().Unix()).Scan(&lockedNewEmail, &lockedStage, &lockedExp, &lockedOldHash, &lockedOldExp)
	if errors.Is(err, sql.ErrNoRows) || lockedStage != "verify_old" {
		failure(w, 400, "更换邮箱请求状态已变化，请刷新页面")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法更新更换邮箱状态")
		return
	}
	switch via {
	case "old_email":
		code := strings.TrimSpace(body.Code)
		if len(code) != 6 || lockedOldExp <= time.Now().Unix() || subtle.ConstantTimeCompare([]byte(emailChangeOldCodeHash(u.ID, code)), []byte(lockedOldHash)) != 1 {
			failure(w, 400, "原邮箱验证码无效或已过期")
			return
		}
	case "totp":
		state, sErr := a.loadTwoFactorState(r.Context(), tx, u.ID)
		if sErr != nil {
			failure(w, 503, "暂时无法校验双重验证")
			return
		}
		if !state.TOTPEnabled || a.consumeTOTP(r.Context(), tx, u.ID, body.TOTPCode) != nil {
			failure(w, 400, "备选 TOTP 验证码或恢复码无效")
			return
		}
	case "passkey":
		var su struct {
			UserID int64 `json:"userId"`
		}
		if suUID, suErr := a.consumeAuthChallengeTx(r.Context(), tx, body.StepUpToken, purposeStepUpVerified, &su); suErr != nil || suUID != u.ID {
			failure(w, 400, "备选 Passkey 验证凭据无效或已过期")
			return
		}
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE email_change_requests SET stage='verify_new',token_hash=?,old_verify_hash='',old_verify_expires_at=0,old_verified_via=?,expires_at=? WHERE user_id=?"), tokenHash(mailToken), via, newExpiresAt, u.ID); err != nil {
		failure(w, 503, "暂时无法更新更换邮箱状态")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法更新更换邮箱状态")
		return
	}
	respond(w, 200, map[string]any{
		"message":        "原身份已验证，确认邮件已发送至新邮箱，请在 30 分钟内查收并完成确认。",
		"stage":          "verify_new",
		"pendingEmail":   lockedNewEmail,
		"expiresAt":      newExpiresAt,
		"oldVerifiedVia": via,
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
	err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT user_id FROM email_change_requests WHERE token_hash=? AND stage='verify_new' AND expires_at>?"), hash, now).Scan(&userID)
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
	var newEmail, newEmailKey, verifiedVia string
	err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT new_email,new_email_key,old_verified_via FROM email_change_requests WHERE user_id=? AND token_hash=? AND stage='verify_new' AND expires_at>? FOR UPDATE"), userID, hash, time.Now().Unix()).Scan(&newEmail, &newEmailKey, &verifiedVia)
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
	viaLabel := "原邮箱验证码"
	switch verifiedVia {
	case "totp":
		viaLabel = "TOTP 双重验证"
	case "passkey":
		viaLabel = "Passkey 通行密钥"
	}
	a.deliverSecurityAlertEmail(oldEmail, "账号绑定邮箱已变更安全提醒", fmt.Sprintf("你的账号原绑定邮箱 %s 已通过「%s」核验并正式更换为 %s。\n\n若非本人操作，请立即联系站点管理员冻结账号并核查最近登录设备。", oldEmail, viaLabel, newEmail), "/user/account/profile")
	w.WriteHeader(http.StatusNoContent)
}
