package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/WishingSkin/WishingSkin/internal/store"
)

type userTwoFactorState struct {
	HasPref             bool
	TwoFactorEnabled    bool
	PreferredMethod     string
	OnboardingDismissed bool
	TOTPEnabled         bool
	TOTPConfigured      bool
	PasskeyCount        int
	EffectiveEnabled    bool
	EffectivePreferred  string
}

type login2FAPayload struct {
	UserID         int64  `json:"userId"`
	CredentialHash string `json:"credentialHash"`
}

func (a *Server) registerSecurityPreferences() {
	a.mux.HandleFunc("GET /api/account/security", a.accountSecurity)
	a.mux.HandleFunc("PATCH /api/account/security", a.updateAccountSecurity)
	a.mux.HandleFunc("POST /api/account/security/onboarding/dismiss", a.dismissSecurityOnboarding)
	a.mux.HandleFunc("GET /api/auth/2fa/pending", a.pendingOIDC2FA)
	a.mux.HandleFunc("POST /api/auth/2fa/totp", a.completeLogin2FATOTP)
	a.mux.HandleFunc("POST /api/auth/2fa/passkey/options", a.login2FAPasskeyOptions)
	a.mux.HandleFunc("POST /api/auth/2fa/passkey/finish", a.login2FAPasskeyFinish)
}

func (a *Server) loadTwoFactorState(ctx context.Context, q yggQuerier, userID int64) (userTwoFactorState, error) {
	state := userTwoFactorState{PreferredMethod: "totp"}

	var prefEnabled, dismissed bool
	var preferred string
	err := q.QueryRowContext(ctx, a.s.Bind("SELECT two_factor_enabled,preferred_second_factor,security_onboarding_dismissed FROM user_security_preferences WHERE user_id=?"), userID).Scan(&prefEnabled, &preferred, &dismissed)
	if err == nil {
		state.HasPref = true
		state.TwoFactorEnabled = prefEnabled
		state.OnboardingDismissed = dismissed
		if preferred == "passkey" || preferred == "totp" {
			state.PreferredMethod = preferred
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}

	var totpEnabled bool
	err = q.QueryRowContext(ctx, a.s.Bind("SELECT enabled FROM user_totp WHERE user_id=?"), userID).Scan(&totpEnabled)
	if err == nil {
		state.TOTPConfigured = true
		state.TOTPEnabled = totpEnabled
	} else if !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}

	if err := q.QueryRowContext(ctx, a.s.Bind("SELECT COUNT(*) FROM user_passkeys WHERE user_id=?"), userID).Scan(&state.PasskeyCount); err != nil {
		return state, err
	}

	hasAny := state.TOTPEnabled || state.PasskeyCount > 0
	switch {
	case !hasAny:
		state.EffectiveEnabled = false
	case state.HasPref:
		state.EffectiveEnabled = state.TwoFactorEnabled
	default:
		state.EffectiveEnabled = true
	}

	switch {
	case state.PreferredMethod == "passkey" && state.PasskeyCount > 0:
		state.EffectivePreferred = "passkey"
	case state.PreferredMethod == "totp" && state.TOTPEnabled:
		state.EffectivePreferred = "totp"
	case state.PasskeyCount > 0:
		state.EffectivePreferred = "passkey"
	default:
		state.EffectivePreferred = "totp"
	}

	return state, nil
}

func (a *Server) populateUserSecurityOnboarding(ctx context.Context, q yggQuerier, u *User) {
	if u == nil || u.ID <= 0 {
		return
	}
	state, err := a.loadTwoFactorState(ctx, q, u.ID)
	if err != nil {
		return
	}
	u.SecurityOnboardingNeeded = state.HasPref && !state.OnboardingDismissed && !state.TOTPEnabled && state.PasskeyCount == 0
}

func (a *Server) upsertSecurityPreferenceTx(ctx context.Context, tx *sql.Tx, userID int64, twoFactorEnabled bool, preferred string, dismissed bool) error {
	if preferred != "passkey" && preferred != "totp" {
		preferred = "totp"
	}
	query := "INSERT INTO user_security_preferences(user_id,two_factor_enabled,preferred_second_factor,security_onboarding_dismissed) VALUES(?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET two_factor_enabled=EXCLUDED.two_factor_enabled,preferred_second_factor=EXCLUDED.preferred_second_factor,security_onboarding_dismissed=EXCLUDED.security_onboarding_dismissed"
	if a.s.Dialect == "mysql" {
		query = "INSERT INTO user_security_preferences(user_id,two_factor_enabled,preferred_second_factor,security_onboarding_dismissed) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE two_factor_enabled=VALUES(two_factor_enabled),preferred_second_factor=VALUES(preferred_second_factor),security_onboarding_dismissed=VALUES(security_onboarding_dismissed)"
	}
	_, err := tx.ExecContext(ctx, a.s.Bind(query), userID, twoFactorEnabled, preferred, dismissed)
	return err
}

func (a *Server) applySecurityPrefAfterTOTPEnable(ctx context.Context, tx *sql.Tx, userID int64) error {
	state, err := a.loadTwoFactorState(ctx, tx, userID)
	if err != nil {
		return err
	}
	preferred := state.PreferredMethod
	if preferred != "passkey" || state.PasskeyCount == 0 {
		preferred = "totp"
	}
	return a.upsertSecurityPreferenceTx(ctx, tx, userID, true, preferred, true)
}

func (a *Server) applySecurityPrefAfterPasskeyAdd(ctx context.Context, tx *sql.Tx, userID int64, enable2FA bool) error {
	state, err := a.loadTwoFactorState(ctx, tx, userID)
	if err != nil {
		return err
	}
	priorEnabled := (state.HasPref && state.TwoFactorEnabled) || (!state.HasPref && state.TOTPEnabled)
	nextEnabled := priorEnabled || enable2FA
	preferred := state.PreferredMethod
	if enable2FA || !state.TOTPEnabled {
		preferred = "passkey"
	}
	return a.upsertSecurityPreferenceTx(ctx, tx, userID, nextEnabled, preferred, true)
}

func (a *Server) reconcileSecurityPrefAfterCredentialRemoval(ctx context.Context, tx *sql.Tx, userID int64) error {
	state, err := a.loadTwoFactorState(ctx, tx, userID)
	if err != nil {
		return err
	}
	nextEnabled := state.EffectiveEnabled
	if !state.TOTPEnabled && state.PasskeyCount == 0 {
		nextEnabled = false
	}
	preferred := state.PreferredMethod
	if preferred == "passkey" && state.PasskeyCount == 0 && state.TOTPEnabled {
		preferred = "totp"
	} else if preferred == "totp" && !state.TOTPEnabled && state.PasskeyCount > 0 {
		preferred = "passkey"
	}
	dismissed := state.OnboardingDismissed || !state.HasPref
	return a.upsertSecurityPreferenceTx(ctx, tx, userID, nextEnabled, preferred, dismissed)
}

func (a *Server) accountSecurity(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), a.s.DB, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取账号安全设置")
		return
	}
	passkeys, err := a.listUserPasskeys(r.Context(), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取 Passkey 列表")
		return
	}
	respond(w, 200, map[string]any{
		"twoFactorEnabled":         state.EffectiveEnabled,
		"preferredSecondFactor":    state.EffectivePreferred,
		"configuredPreferred":      state.PreferredMethod,
		"totpConfigured":           state.TOTPConfigured,
		"totpEnabled":              state.TOTPEnabled,
		"passkeyCount":             state.PasskeyCount,
		"passkeys":                 passkeys,
		"securityOnboardingNeeded": state.HasPref && !state.OnboardingDismissed && !state.TOTPEnabled && state.PasskeyCount == 0,
	})
}

func (a *Server) updateAccountSecurity(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		TwoFactorEnabled      *bool   `json:"twoFactorEnabled"`
		PreferredSecondFactor *string `json:"preferredSecondFactor"`
		CurrentPassword       string  `json:"currentPassword"`
		TOTPCode              string  `json:"totpCode"`
		StepUpToken           string  `json:"stepUpToken"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.TwoFactorEnabled == nil && body.PreferredSecondFactor == nil {
		failure(w, 400, "缺少安全设置变更参数")
		return
	}
	if body.PreferredSecondFactor != nil && *body.PreferredSecondFactor != "passkey" && *body.PreferredSecondFactor != "totp" {
		failure(w, 400, "不支持的优先验证方式")
		return
	}
	if body.CurrentPassword != "" {
		u, ok = a.totpPassword(w, r, u, body.CurrentPassword)
		if !ok {
			return
		}
	}

	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法保存安全设置")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), tx, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取安全设置")
		return
	}
	nextEnabled := state.EffectiveEnabled
	if body.TwoFactorEnabled != nil {
		nextEnabled = *body.TwoFactorEnabled
	}
	nextPreferred := state.PreferredMethod
	if body.PreferredSecondFactor != nil {
		nextPreferred = *body.PreferredSecondFactor
		if nextPreferred == "passkey" && state.PasskeyCount == 0 {
			failure(w, 400, "请先绑定至少一个 Passkey 后再设为优先 2FA 方式")
			return
		}
		if nextPreferred == "totp" && !state.TOTPEnabled {
			failure(w, 400, "请先启用 TOTP 验证器后再设为优先 2FA 方式")
			return
		}
	}

	if nextEnabled && !state.TOTPEnabled && state.PasskeyCount == 0 {
		failure(w, 400, "请先绑定 Passkey 或启用 TOTP 后再开启双重验证 (2FA)")
		return
	}

	var notifications []notificationDelivery
	turningOff := state.EffectiveEnabled && !nextEnabled
	if turningOff {
		if body.CurrentPassword == "" {
			failure(w, 400, "停用双重验证需要输入当前密码")
			return
		}
		verifiedSecondFactor := false
		if body.StepUpToken != "" {
			var su struct {
				UserID int64 `json:"userId"`
			}
			suUID, suErr := a.consumeAuthChallengeTx(r.Context(), tx, body.StepUpToken, purposeStepUpVerified, &su)
			if suErr == nil && suUID == u.ID {
				verifiedSecondFactor = true
			}
		}
		if !verifiedSecondFactor && state.TOTPEnabled && strings.TrimSpace(body.TOTPCode) != "" {
			if err := a.consumeTOTP(r.Context(), tx, u.ID, body.TOTPCode); err == nil {
				verifiedSecondFactor = true
			}
		}
		if !verifiedSecondFactor {
			failure(w, 400, "请通过当前已配置的 TOTP 验证码或 Passkey 完成验证后再停用 2FA")
			return
		}
		if err := a.addNotification(r.Context(), tx, &notifications, u.ID, "account.security.2fa_disabled", "双重验证已停用", "你的账号已关闭登录双重验证 (2FA)。若非本人操作，请立即修改密码并检查安全设置。", "/user/account/profile"); err != nil {
			failure(w, 503, "暂时无法保存安全设置")
			return
		}
	}

	if err := a.upsertSecurityPreferenceTx(r.Context(), tx, u.ID, nextEnabled, nextPreferred, true); err != nil {
		failure(w, 503, "暂时无法保存安全设置")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.security.update", "user", strconv.FormatInt(u.ID, 10),
		store.AdminChange{Field: "twoFactorEnabled", Before: strconv.FormatBool(state.EffectiveEnabled), After: strconv.FormatBool(nextEnabled)},
		store.AdminChange{Field: "preferredSecondFactor", Before: state.EffectivePreferred, After: nextPreferred},
	); err != nil {
		failure(w, 503, "暂时无法保存安全设置")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存安全设置")
		return
	}
	if turningOff {
		a.deliverNotifications(notifications)
		a.deliverSecurityAlertEmail(u.Email, "双重验证 (2FA) 已停用提醒", "你的账号刚通过账号安全设置关闭了登录双重验证 (2FA)。\n\n若非本人操作，请立即重新启用双重验证、修改密码并下线未知设备。", "/user/account/profile")
	}
	updated, err := a.loadTwoFactorState(r.Context(), a.s.DB, u.ID)
	if err != nil {
		failure(w, 503, "设置已保存，请刷新查看")
		return
	}
	respond(w, 200, map[string]any{
		"twoFactorEnabled":      updated.EffectiveEnabled,
		"preferredSecondFactor": updated.EffectivePreferred,
		"totpEnabled":           updated.TOTPEnabled,
		"passkeyCount":          updated.PasskeyCount,
	})
}

func (a *Server) dismissSecurityOnboarding(w http.ResponseWriter, r *http.Request) {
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
		failure(w, 503, "暂时无法更新提示状态")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), tx, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法更新提示状态")
		return
	}
	if err := a.upsertSecurityPreferenceTx(r.Context(), tx, u.ID, state.EffectiveEnabled, state.PreferredMethod, true); err != nil {
		failure(w, 503, "暂时无法更新提示状态")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法更新提示状态")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) completeLogin2FATOTP(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.totpLimit.allow(r) {
		w.Header().Set("Retry-After", "300")
		failure(w, 429, "验证尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		ChallengeToken string `json:"challengeToken"`
		Code           string `json:"code"`
	}
	if !decode(w, r, &body) {
		return
	}
	var payload login2FAPayload
	uid, err := a.peekAuthChallenge(r.Context(), a.s.DB, body.ChallengeToken, purposeLogin2FA, &payload)
	if err != nil || uid <= 0 {
		failure(w, 401, "登录验证已过期，请重新登录")
		return
	}
	if !a.totpLimit.allowKey("account:" + strconv.FormatInt(uid, 10)) {
		w.Header().Set("Retry-After", "300")
		respond(w, 429, map[string]any{"error": "验证尝试过于频繁，请五分钟后重试", "totpRequired": true, "captchaRequired": false})
		return
	}
	u, err := a.oidcUser(r.Context(), uid)
	if err != nil || u.credentialHash != payload.CredentialHash {
		failure(w, 401, "登录验证已失效，请重新登录")
		return
	}

	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		a.authError(w, err)
		return
	}
	defer tx.Rollback()
	if err := a.lockAuthenticatedUser(r.Context(), tx, u); err != nil {
		failure(w, 401, "登录验证已失效，请重新登录")
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), tx, u.ID)
	if err != nil {
		a.authError(w, err)
		return
	}
	if !state.TOTPEnabled {
		respond(w, 400, map[string]any{"error": "当前账号未启用 TOTP 验证器，请使用 Passkey 完成验证", "passkeyRequired": state.PasskeyCount > 0, "twoFactorRequired": true})
		return
	}
	if err := a.consumeTOTP(r.Context(), tx, u.ID, body.Code); err != nil {
		if errors.Is(err, errTOTP) || errors.Is(err, errTOTPRequired) {
			respond(w, 401, map[string]any{"error": "验证码或恢复码无效，请重试", "totpRequired": true, "captchaRequired": false})
			return
		}
		a.authError(w, err)
		return
	}
	if _, err := a.consumeAuthChallengeTx(r.Context(), tx, body.ChallengeToken, purposeLogin2FA, nil); err != nil {
		failure(w, 401, "登录验证已过期，请重新登录")
		return
	}
	session, err := secret()
	if err == nil {
		err = a.insertWebSession(r.Context(), tx, session, u.ID, r, "password")
	}
	if err == nil {
		a.populateUserSecurityOnboarding(r.Context(), tx, &u)
		err = tx.Commit()
	}
	if err != nil {
		a.authError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ws_session", Value: session, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 86400})
	respond(w, 200, map[string]any{"user": u, "csrfToken": csrf(session)})
}

func (a *Server) pendingOIDC2FA(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, err := r.Cookie("ws_totp")
	if err != nil {
		respond(w, 200, map[string]any{"active": false})
		return
	}
	flow, err := a.readOIDCFlow(r.Context(), a.s.DB, cookie.Value, "totp", false)
	if err != nil || flow.UserID <= 0 {
		respond(w, 200, map[string]any{"active": false})
		return
	}
	state, err := a.loadTwoFactorState(r.Context(), a.s.DB, flow.UserID)
	if err != nil {
		failure(w, 503, "暂时无法读取双重验证信息")
		return
	}
	methods := []string{}
	if state.PasskeyCount > 0 {
		methods = append(methods, "passkey")
	}
	if state.TOTPEnabled {
		methods = append(methods, "totp")
	}
	respond(w, 200, map[string]any{
		"active":                true,
		"twoFactorRequired":     state.EffectiveEnabled,
		"totpEnabled":           state.TOTPEnabled,
		"passkeyCount":          state.PasskeyCount,
		"preferredSecondFactor": state.EffectivePreferred,
		"availableMethods":      methods,
	})
}

func (a *Server) login2FAPasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.totpLimit.allow(r) {
		w.Header().Set("Retry-After", "300")
		failure(w, 429, "验证尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		ChallengeToken string `json:"challengeToken"`
	}
	if !decode(w, r, &body) {
		return
	}
	var targetUID int64
	var credHash, loginTok, oidcTok string
	if body.ChallengeToken != "" {
		var p login2FAPayload
		uid, err := a.peekAuthChallenge(r.Context(), a.s.DB, body.ChallengeToken, purposeLogin2FA, &p)
		if err != nil || uid <= 0 {
			failure(w, 401, "登录验证已过期，请重新登录")
			return
		}
		targetUID = uid
		credHash = p.CredentialHash
		loginTok = body.ChallengeToken
	} else if cookie, err := r.Cookie("ws_totp"); err == nil {
		flow, fErr := a.readOIDCFlow(r.Context(), a.s.DB, cookie.Value, "totp", false)
		if fErr != nil || flow.UserID <= 0 {
			failure(w, 401, "登录验证已失效，请重新登录")
			return
		}
		targetUID = flow.UserID
		credHash = flow.CredentialHash
		oidcTok = cookie.Value
	} else {
		failure(w, 401, "登录验证已失效，请重新登录")
		return
	}

	list, err := a.listUserPasskeys(r.Context(), targetUID)
	if err != nil {
		failure(w, 503, "暂时无法读取 Passkey")
		return
	}
	if len(list) == 0 {
		failure(w, 400, "当前账号尚未绑定 Passkey")
		return
	}
	challenge, err := randomChallengeB64()
	if err != nil {
		failure(w, 503, "暂时无法创建 Passkey 验证")
		return
	}
	pkChallTok, err := a.storeAuthChallenge(r.Context(), purposeLogin2FAPasskey, targetUID, passkeyChallengePayload{
		Challenge:           challenge,
		UserID:              targetUID,
		CredentialHash:      credHash,
		LoginChallengeToken: loginTok,
		OIDCFlowToken:       oidcTok,
	}, passkeyChallengeTTL)
	if err != nil {
		failure(w, 503, "暂时无法保存 Passkey 验证")
		return
	}
	respond(w, 200, map[string]any{
		"passkeyChallengeToken": pkChallTok,
		"publicKey": map[string]any{
			"challenge":        challenge,
			"rpId":             a.webauthnRPID(),
			"timeout":          60000,
			"allowCredentials": buildAllowCredentials(list),
			"userVerification": "preferred",
		},
	})
}

func (a *Server) login2FAPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.totpLimit.allow(r) {
		w.Header().Set("Retry-After", "300")
		failure(w, 429, "验证尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		PasskeyChallengeToken string                `json:"passkeyChallengeToken"`
		Credential            passkeyAssertionInput `json:"credential"`
	}
	if !decodeLimit(w, r, &body, 32768) {
		return
	}
	credID := strings.TrimSpace(body.Credential.ID)
	if credID == "" {
		credID = strings.TrimSpace(body.Credential.RawID)
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法完成 Passkey 验证")
		return
	}
	defer tx.Rollback()
	var payload passkeyChallengePayload
	uid, err := a.consumeAuthChallengeTx(r.Context(), tx, body.PasskeyChallengeToken, purposeLogin2FAPasskey, &payload)
	if err != nil || uid <= 0 {
		failure(w, 401, "Passkey 验证请求已过期，请重试")
		return
	}
	if !a.totpLimit.allowKey("account:" + strconv.FormatInt(uid, 10)) {
		w.Header().Set("Retry-After", "300")
		failure(w, 429, "验证尝试过于频繁，请稍后重试")
		return
	}
	u, err := a.verifyAndUpdatePasskeyTx(r.Context(), tx, credID, payload.Challenge, uid, body.Credential)
	if err != nil {
		failure(w, 401, "Passkey 验证未通过，请重试")
		return
	}
	if u.credentialHash != payload.CredentialHash {
		failure(w, 401, "账号凭据已变化，请重新登录")
		return
	}
	nextPath := ""
	loginMethod := "password"
	if payload.LoginChallengeToken != "" {
		if _, err := a.consumeAuthChallengeTx(r.Context(), tx, payload.LoginChallengeToken, purposeLogin2FA, nil); err != nil {
			failure(w, 401, "登录验证已过期，请重新登录")
			return
		}
	} else if payload.OIDCFlowToken != "" {
		flow, fErr := a.readOIDCFlow(r.Context(), tx, payload.OIDCFlowToken, "totp", true)
		if fErr != nil || flow.UserID != u.ID {
			failure(w, 401, "OIDC 登录验证已失效，请重新登录")
			return
		}
		nextPath = flow.Next
		loginMethod = "oidc"
		if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM oidc_flows WHERE flow_hash=?"), tokenHash(payload.OIDCFlowToken)); err != nil {
			failure(w, 503, "暂时无法完成登录")
			return
		}
	} else {
		failure(w, 401, "登录验证已失效，请重新登录")
		return
	}

	session, err := secret()
	if err == nil {
		err = a.insertWebSession(r.Context(), tx, session, u.ID, r, loginMethod)
	}
	if err == nil {
		a.populateUserSecurityOnboarding(r.Context(), tx, &u)
		err = tx.Commit()
	}
	if err != nil {
		failure(w, 503, "暂时无法完成登录")
		return
	}
	if payload.OIDCFlowToken != "" {
		a.oidcCookie(w, "ws_totp", "", -1)
	}
	a.oidcCookie(w, "ws_session", session, 86400)
	resp := map[string]any{"user": u, "csrfToken": csrf(session)}
	if nextPath != "" {
		resp["next"] = nextPath
	}
	respond(w, 200, resp)
}
