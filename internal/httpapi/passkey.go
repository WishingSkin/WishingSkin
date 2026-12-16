package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/store"
	"github.com/WishingSkin/WishingSkin/internal/webauthn"
)

const (
	maxPasskeysPerUser     = 10
	passkeyChallengeTTL    = 5 * time.Minute
	passkeyStepUpLifetime  = 5 * time.Minute
	purposePasskeyRegister = "passkey_register"
	purposePasskeyLogin    = "passkey_login"
	purposePasskeyStepUp   = "passkey_stepup"
	purposeStepUpVerified  = "stepup_verified"
	purposeLogin2FA        = "login_2fa"
	purposeLogin2FAPasskey = "login_2fa_passkey"
)

var validPasskeyIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{4,512}$`)

type passkeyView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Alg            int      `json:"alg"`
	Transports     []string `json:"transports"`
	BackupEligible bool     `json:"backupEligible"`
	BackupState    bool     `json:"backupState"`
	CreatedAt      int64    `json:"createdAt"`
	LastUsedAt     int64    `json:"lastUsedAt"`
}

type storedPasskey struct {
	CredentialID   string
	UserID         int64
	Name           string
	PublicKeyCOSE  []byte
	Alg            int
	SignCount      uint32
	Transports     string
	BackupEligible bool
	BackupState    bool
	CreatedAt      int64
	LastUsedAt     int64
}

type passkeyChallengePayload struct {
	Challenge           string `json:"challenge"`
	UserID              int64  `json:"userId,omitempty"`
	CredentialHash      string `json:"credentialHash,omitempty"`
	LoginChallengeToken string `json:"loginChallengeToken,omitempty"`
	OIDCFlowToken       string `json:"oidcFlowToken,omitempty"`
}

type passkeyAssertionInput struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	} `json:"response"`
}

func (a *Server) registerPasskeys() {
	a.mux.HandleFunc("GET /api/account/passkeys", a.accountPasskeys)
	a.mux.HandleFunc("POST /api/account/passkeys/register/options", a.passkeyRegisterOptions)
	a.mux.HandleFunc("POST /api/account/passkeys/register/finish", a.passkeyRegisterFinish)
	a.mux.HandleFunc("PATCH /api/account/passkeys/{id}", a.renamePasskey)
	a.mux.HandleFunc("DELETE /api/account/passkeys/{id}", a.deletePasskey)
	a.mux.HandleFunc("POST /api/account/passkeys/verify/options", a.passkeyStepUpOptions)
	a.mux.HandleFunc("POST /api/account/passkeys/verify/finish", a.passkeyStepUpFinish)
	a.mux.HandleFunc("POST /api/auth/passkey/login/options", a.passkeyLoginOptions)
	a.mux.HandleFunc("POST /api/auth/passkey/login/finish", a.passkeyLoginFinish)
}

func (a *Server) webauthnRPID() string {
	u, err := url.Parse(a.cfg.PublicURL)
	if err != nil {
		return "localhost"
	}
	return strings.ToLower(u.Hostname())
}

func (a *Server) webauthnOriginAllowed(origin string) bool {
	if origin == "" {
		return false
	}
	if origin == a.cfg.PublicURL {
		return true
	}
	expected, err1 := url.Parse(a.cfg.PublicURL)
	actual, err2 := url.Parse(origin)
	if err1 != nil || err2 != nil || expected.Scheme != actual.Scheme || expected.Port() != actual.Port() || actual.User != nil || (actual.Path != "" && actual.Path != "/") || actual.RawQuery != "" || actual.Fragment != "" {
		return false
	}
	return loopbackOriginHost(expected.Hostname()) && loopbackOriginHost(actual.Hostname())
}

func randomChallengeB64() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (a *Server) storeAuthChallenge(ctx context.Context, purpose string, userID int64, payload any, ttl time.Duration) (string, error) {
	rawToken, err := secret()
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	expiresAt := time.Now().Add(ttl).Unix()
	_, err = a.s.DB.ExecContext(ctx, a.s.Bind("INSERT INTO auth_challenges(challenge_hash,purpose,user_id,payload_json,expires_at) VALUES(?,?,?,?,?)"), tokenHash(rawToken), purpose, userID, string(encoded), expiresAt)
	if err != nil {
		return "", err
	}
	return rawToken, nil
}

func (a *Server) storeAuthChallengeTx(ctx context.Context, tx *sql.Tx, purpose string, userID int64, payload any, ttl time.Duration) (string, error) {
	rawToken, err := secret()
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	expiresAt := time.Now().Add(ttl).Unix()
	_, err = tx.ExecContext(ctx, a.s.Bind("INSERT INTO auth_challenges(challenge_hash,purpose,user_id,payload_json,expires_at) VALUES(?,?,?,?,?)"), tokenHash(rawToken), purpose, userID, string(encoded), expiresAt)
	if err != nil {
		return "", err
	}
	return rawToken, nil
}

func (a *Server) peekAuthChallenge(ctx context.Context, q yggQuerier, rawToken, expectedPurpose string, dst any) (int64, error) {
	if len(rawToken) != 64 {
		return 0, errCredentials
	}
	var userID int64
	var rawPayload string
	var expiresAt int64
	err := q.QueryRowContext(ctx, a.s.Bind("SELECT user_id,payload_json,expires_at FROM auth_challenges WHERE challenge_hash=? AND purpose=?"), tokenHash(rawToken), expectedPurpose).Scan(&userID, &rawPayload, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errCredentials
	}
	if err != nil {
		return 0, err
	}
	if expiresAt <= time.Now().Unix() {
		return 0, errCredentials
	}
	if dst != nil {
		if err := json.Unmarshal([]byte(rawPayload), dst); err != nil {
			return 0, errCredentials
		}
	}
	return userID, nil
}

func (a *Server) consumeAuthChallengeTx(ctx context.Context, tx *sql.Tx, rawToken, expectedPurpose string, dst any) (int64, error) {
	if len(rawToken) != 64 {
		return 0, errCredentials
	}
	hash := tokenHash(rawToken)
	var userID int64
	var rawPayload string
	var expiresAt int64
	err := tx.QueryRowContext(ctx, a.s.Bind("SELECT user_id,payload_json,expires_at FROM auth_challenges WHERE challenge_hash=? AND purpose=? FOR UPDATE"), hash, expectedPurpose).Scan(&userID, &rawPayload, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errCredentials
	}
	if err != nil {
		return 0, err
	}
	if _, delErr := tx.ExecContext(ctx, a.s.Bind("DELETE FROM auth_challenges WHERE challenge_hash=?"), hash); delErr != nil {
		return 0, delErr
	}
	if expiresAt <= time.Now().Unix() {
		return 0, errCredentials
	}
	if dst != nil {
		if err := json.Unmarshal([]byte(rawPayload), dst); err != nil {
			return 0, errCredentials
		}
	}
	return userID, nil
}

func (a *Server) listUserPasskeys(ctx context.Context, userID int64) ([]passkeyView, error) {
	rows, err := a.s.DB.QueryContext(ctx, a.s.Bind("SELECT credential_id,name,alg,transports,backup_eligible,backup_state,created_at,last_used_at FROM user_passkeys WHERE user_id=? ORDER BY created_at DESC,credential_id ASC"), userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []passkeyView{}
	for rows.Next() {
		var item passkeyView
		var rawTransports string
		if err := rows.Scan(&item.ID, &item.Name, &item.Alg, &rawTransports, &item.BackupEligible, &item.BackupState, &item.CreatedAt, &item.LastUsedAt); err != nil {
			return nil, err
		}
		if rawTransports != "" {
			for _, tr := range strings.Split(rawTransports, ",") {
				tr = strings.TrimSpace(tr)
				if tr != "" {
					item.Transports = append(item.Transports, tr)
				}
			}
		} else {
			item.Transports = []string{}
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

func buildAllowCredentials(list []passkeyView) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		entry := map[string]any{
			"type": "public-key",
			"id":   p.ID,
		}
		if len(p.Transports) > 0 {
			entry["transports"] = p.Transports
		}
		out = append(out, entry)
	}
	return out
}

func (a *Server) accountPasskeys(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	list, err := a.listUserPasskeys(r.Context(), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取 Passkey 列表")
		return
	}
	respond(w, 200, map[string]any{"passkeys": list})
}

func (a *Server) passkeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	u, ok = a.totpPassword(w, r, u, body.CurrentPassword)
	if !ok {
		return
	}
	list, err := a.listUserPasskeys(r.Context(), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取 Passkey 列表")
		return
	}
	if len(list) >= maxPasskeysPerUser {
		failure(w, 409, "每个账号最多绑定 10 个 Passkey 通行密钥")
		return
	}
	brand, err := a.siteBranding(r.Context())
	if err != nil || strings.TrimSpace(brand.Name) == "" {
		brand.Name = "WishingSkin"
	}
	challenge, err := randomChallengeB64()
	if err != nil {
		failure(w, 503, "暂时无法创建 Passkey 注册请求")
		return
	}
	challengeToken, err := a.storeAuthChallenge(r.Context(), purposePasskeyRegister, u.ID, passkeyChallengePayload{
		Challenge:      challenge,
		UserID:         u.ID,
		CredentialHash: u.credentialHash,
	}, passkeyChallengeTTL)
	if err != nil {
		failure(w, 503, "暂时无法保存 Passkey 注册请求")
		return
	}
	_ = token
	displayName := u.Nickname
	if strings.TrimSpace(displayName) == "" {
		displayName = u.Email
	}
	userHandle := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(u.ID, 10)))

	respond(w, 200, map[string]any{
		"challengeToken": challengeToken,
		"publicKey": map[string]any{
			"rp": map[string]string{
				"id":   a.webauthnRPID(),
				"name": brand.Name,
			},
			"user": map[string]string{
				"id":          userHandle,
				"name":        u.Email,
				"displayName": displayName,
			},
			"challenge": challenge,
			"pubKeyCredParams": []map[string]any{
				{"type": "public-key", "alg": webauthn.AlgES256},
				{"type": "public-key", "alg": webauthn.AlgRS256},
				{"type": "public-key", "alg": webauthn.AlgEdDSA},
			},
			"timeout":            60000,
			"excludeCredentials": buildAllowCredentials(list),
			"authenticatorSelection": map[string]any{
				"residentKey":      "preferred",
				"userVerification": "preferred",
			},
			"attestation": "none",
		},
	})
}

func cleanPasskeyName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "Passkey 通行密钥"
	}
	runes := []rune(s)
	if len(runes) > 64 {
		s = string(runes[:64])
	}
	return s
}

func cleanPasskeyTransports(raw []string) string {
	var valid []string
	allowed := map[string]bool{"usb": true, "nfc": true, "ble": true, "hybrid": true, "internal": true, "smart-card": true}
	seen := map[string]bool{}
	for _, t := range raw {
		t = strings.ToLower(strings.TrimSpace(t))
		if allowed[t] && !seen[t] {
			seen[t] = true
			valid = append(valid, t)
		}
	}
	return strings.Join(valid, ",")
}

func (a *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		ChallengeToken  string `json:"challengeToken"`
		Name            string `json:"name"`
		EnableTwoFactor *bool  `json:"enableTwoFactor"`
		Credential      struct {
			ID       string `json:"id"`
			RawID    string `json:"rawId"`
			Response struct {
				ClientDataJSON    string   `json:"clientDataJSON"`
				AttestationObject string   `json:"attestationObject"`
				Transports        []string `json:"transports"`
			} `json:"response"`
		} `json:"credential"`
	}
	if !decodeLimit(w, r, &body, 32768) {
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var payload passkeyChallengePayload
	challUserID, err := a.consumeAuthChallengeTx(r.Context(), tx, body.ChallengeToken, purposePasskeyRegister, &payload)
	if err != nil || challUserID != u.ID {
		failure(w, 400, "Passkey 注册请求已过期，请重新发起")
		return
	}
	var currentHash string
	var banned bool
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT password_hash,banned FROM users WHERE id=? FOR UPDATE"), u.ID).Scan(&currentHash, &banned); err != nil || banned || currentHash != payload.CredentialHash {
		failure(w, 401, "账号凭据已变化，请重新登录")
		return
	}
	reg, err := webauthn.VerifyRegistration(
		a.webauthnRPID(),
		a.webauthnOriginAllowed,
		payload.Challenge,
		body.Credential.Response.ClientDataJSON,
		body.Credential.Response.AttestationObject,
	)
	if err != nil {
		failure(w, 400, "Passkey 注册校验失败，请重试")
		return
	}
	if !validPasskeyIDPattern.MatchString(reg.CredentialID) {
		failure(w, 400, "不支持的凭证 ID 格式")
		return
	}
	var count int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM user_passkeys WHERE user_id=?"), u.ID).Scan(&count); err != nil {
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}
	if count >= maxPasskeysPerUser {
		failure(w, 409, "每个账号最多绑定 10 个 Passkey 通行密钥")
		return
	}
	var exists int
	if err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT COUNT(*) FROM user_passkeys WHERE credential_id=?"), reg.CredentialID).Scan(&exists); err != nil {
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}
	if exists > 0 {
		failure(w, 409, "该 Passkey 凭证已被注册")
		return
	}
	now := time.Now().Unix()
	coseB64 := base64.StdEncoding.EncodeToString(reg.PublicKeyCOSE)
	name := cleanPasskeyName(body.Name)
	transports := cleanPasskeyTransports(body.Credential.Response.Transports)
	_, err = tx.ExecContext(r.Context(), a.s.Bind("INSERT INTO user_passkeys(credential_id,user_id,name,public_key_cose,alg,sign_count,transports,backup_eligible,backup_state,created_at,last_used_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)"),
		reg.CredentialID, u.ID, name, coseB64, reg.Alg, int64(reg.SignCount), transports, reg.BackupEligible, reg.BackupState, now, now)
	if err != nil {
		if uniqueViolation(err) {
			failure(w, 409, "该 Passkey 凭证已被注册")
			return
		}
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}

	enable2FA := false
	if body.EnableTwoFactor != nil {
		enable2FA = *body.EnableTwoFactor
	}
	if err := a.applySecurityPrefAfterPasskeyAdd(r.Context(), tx, u.ID, enable2FA); err != nil {
		failure(w, 503, "暂时无法更新安全偏好")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.passkey.add", "user", strconv.FormatInt(u.ID, 10), store.AdminChange{Field: "name", After: name}); err != nil {
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存 Passkey")
		return
	}
	list, _ := a.listUserPasskeys(r.Context(), u.ID)
	respond(w, 200, map[string]any{"passkeys": list})
}

func (a *Server) renamePasskey(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validPasskeyIDPattern.MatchString(id) {
		failure(w, 404, "Passkey 不存在")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 64 {
		failure(w, 400, "请输入 1–64 个字符的密钥名称")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法更新 Passkey")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	res, err := tx.ExecContext(r.Context(), a.s.Bind("UPDATE user_passkeys SET name=? WHERE credential_id=? AND user_id=?"), name, id, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法更新 Passkey")
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		failure(w, 404, "Passkey 不存在")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法更新 Passkey")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validPasskeyIDPattern.MatchString(id) {
		failure(w, 404, "Passkey 不存在")
		return
	}
	var body struct {
		CurrentPassword string `json:"currentPassword"`
	}
	if !decode(w, r, &body) {
		return
	}
	u, ok = a.totpPassword(w, r, u, body.CurrentPassword)
	if !ok {
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法移除 Passkey")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err == nil {
		err = a.lockAuthenticatedUser(r.Context(), tx, u)
	}
	if err != nil {
		sessionError(w, err)
		return
	}
	res, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM user_passkeys WHERE credential_id=? AND user_id=?"), id, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法移除 Passkey")
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		failure(w, 404, "Passkey 不存在")
		return
	}
	if err := a.reconcileSecurityPrefAfterCredentialRemoval(r.Context(), tx, u.ID); err != nil {
		failure(w, 503, "暂时无法更新安全设置")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.passkey.delete", "user", strconv.FormatInt(u.ID, 10)); err != nil {
		failure(w, 503, "暂时无法移除 Passkey")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法移除 Passkey")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) passkeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.loginLimit.allow(r) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "登录尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &body) {
		return
	}
	challenge, err := randomChallengeB64()
	if err != nil {
		failure(w, 503, "暂时无法发起 Passkey 登录")
		return
	}
	var targetUID int64
	var allowCredentials []map[string]any
	if email := strings.ToLower(strings.TrimSpace(body.Email)); email != "" && len(email) <= 254 {
		var uid int64
		var banned bool
		err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT u.id,u.banned FROM users u LEFT JOIN account_states s ON s.user_id=u.id WHERE u.email_key=? AND (s.user_id IS NULL OR s.email_verified=TRUE OR s.verification_required=FALSE)"), email).Scan(&uid, &banned)
		if err == nil && !banned {
			targetUID = uid
			if list, lErr := a.listUserPasskeys(r.Context(), uid); lErr == nil && len(list) > 0 {
				allowCredentials = buildAllowCredentials(list)
			}
		}
	}
	challengeToken, err := a.storeAuthChallenge(r.Context(), purposePasskeyLogin, targetUID, passkeyChallengePayload{
		Challenge: challenge,
		UserID:    targetUID,
	}, passkeyChallengeTTL)
	if err != nil {
		failure(w, 503, "暂时无法保存 Passkey 登录请求")
		return
	}
	pubKey := map[string]any{
		"challenge":        challenge,
		"rpId":             a.webauthnRPID(),
		"timeout":          60000,
		"userVerification": "preferred",
	}
	if len(allowCredentials) > 0 {
		pubKey["allowCredentials"] = allowCredentials
	}
	respond(w, 200, map[string]any{
		"challengeToken": challengeToken,
		"publicKey":      pubKey,
	})
}

func (a *Server) scanPasskeyWithUserTx(ctx context.Context, tx *sql.Tx, credID string) (storedPasskey, User, bool, bool, error) {
	var pk storedPasskey
	var coseB64 string
	var signCount int64
	var u User
	var permission int
	var banned, verificationRequired bool
	err := tx.QueryRowContext(ctx, a.s.Bind(`SELECT k.credential_id,k.user_id,k.name,k.public_key_cose,k.alg,k.sign_count,k.transports,k.backup_eligible,k.backup_state,k.created_at,k.last_used_at,u.email,u.nickname,u.password_hash,u.permission,u.banned
		FROM user_passkeys k
		JOIN users u ON u.id=k.user_id
		WHERE k.credential_id=? FOR UPDATE`), credID).Scan(
		&pk.CredentialID, &pk.UserID, &pk.Name, &coseB64, &pk.Alg, &signCount, &pk.Transports, &pk.BackupEligible, &pk.BackupState, &pk.CreatedAt, &pk.LastUsedAt,
		&u.Email, &u.Nickname, &u.credentialHash, &permission, &banned,
	)
	if err != nil {
		return pk, u, false, false, err
	}
	err = tx.QueryRowContext(ctx, a.s.Bind("SELECT email_verified,verification_required FROM account_states WHERE user_id=?"), pk.UserID).Scan(&u.EmailVerified, &verificationRequired)
	if errors.Is(err, sql.ErrNoRows) {
		u.LegacyAccount = true
	} else if err != nil {
		return pk, u, false, false, err
	}
	coseBytes, decErr := base64.StdEncoding.DecodeString(coseB64)
	if decErr != nil {
		return pk, u, false, false, webauthn.ErrInvalidPublicKey
	}
	pk.PublicKeyCOSE = coseBytes
	pk.SignCount = uint32(max(0, signCount))
	u.ID = pk.UserID
	u.IsAdmin = permission >= 2
	return pk, u, banned, verificationRequired, nil
}

func (a *Server) verifyAndUpdatePasskeyTx(ctx context.Context, tx *sql.Tx, credID, expectedChallenge string, requiredUserID int64, input passkeyAssertionInput) (User, error) {
	if !validPasskeyIDPattern.MatchString(credID) {
		return User{}, errCredentials
	}
	pk, u, banned, verificationRequired, err := a.scanPasskeyWithUserTx(ctx, tx, credID)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, errCredentials
	}
	if err != nil {
		return User{}, err
	}
	if requiredUserID > 0 && pk.UserID != requiredUserID {
		return User{}, errCredentials
	}
	if banned {
		return User{}, errCredentials
	}
	if !u.EmailVerified && verificationRequired {
		return User{}, errUnverified
	}
	res, err := webauthn.VerifyAssertion(
		a.webauthnRPID(),
		a.webauthnOriginAllowed,
		expectedChallenge,
		pk.PublicKeyCOSE,
		pk.Alg,
		pk.SignCount,
		input.Response.ClientDataJSON,
		input.Response.AuthenticatorData,
		input.Response.Signature,
	)
	if err != nil {
		return User{}, errCredentials
	}
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, a.s.Bind("UPDATE user_passkeys SET sign_count=?,backup_state=?,last_used_at=? WHERE credential_id=?"), int64(res.SignCount), res.BackupState, now, pk.CredentialID); err != nil {
		return User{}, err
	}
	return u, nil
}

func (a *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !a.publicWrite(w, r) {
		return
	}
	if !a.loginLimit.allow(r) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "登录尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		ChallengeToken string                `json:"challengeToken"`
		Credential     passkeyAssertionInput `json:"credential"`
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
		failure(w, 503, "暂时无法使用 Passkey 登录")
		return
	}
	defer tx.Rollback()
	var payload passkeyChallengePayload
	_, err = a.consumeAuthChallengeTx(r.Context(), tx, body.ChallengeToken, purposePasskeyLogin, &payload)
	if err != nil {
		failure(w, 401, "Passkey 登录请求已失效，请重试")
		return
	}
	u, err := a.verifyAndUpdatePasskeyTx(r.Context(), tx, credID, payload.Challenge, payload.UserID, body.Credential)
	if errors.Is(err, errUnverified) {
		respond(w, 403, map[string]any{"error": "请先验证邮箱后登录", "emailVerificationRequired": true})
		return
	}
	if errors.Is(err, errCredentials) {
		failure(w, 401, "Passkey 验证失败，请确认通行密钥属于有效账号")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法使用 Passkey 登录")
		return
	}
	session, err := secret()
	if err != nil {
		failure(w, 503, "无法创建会话")
		return
	}
	if err := a.insertWebSession(r.Context(), tx, session, u.ID, r, "passkey"); err != nil {
		failure(w, 503, "无法创建会话")
		return
	}
	a.populateUserSecurityOnboarding(r.Context(), tx, &u)
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法使用 Passkey 登录")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ws_session", Value: session, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 86400})
	respond(w, 200, map[string]any{"user": u, "csrfToken": csrf(session)})
}

func (a *Server) passkeyStepUpOptions(w http.ResponseWriter, r *http.Request) {
	u, _, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	list, err := a.listUserPasskeys(r.Context(), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取 Passkey 列表")
		return
	}
	if len(list) == 0 {
		failure(w, 400, "当前账号未绑定 Passkey")
		return
	}
	challenge, err := randomChallengeB64()
	if err != nil {
		failure(w, 503, "暂时无法发起 Passkey 验证")
		return
	}
	challengeToken, err := a.storeAuthChallenge(r.Context(), purposePasskeyStepUp, u.ID, passkeyChallengePayload{
		Challenge: challenge,
		UserID:    u.ID,
	}, passkeyChallengeTTL)
	if err != nil {
		failure(w, 503, "暂时无法保存 Passkey 验证请求")
		return
	}
	respond(w, 200, map[string]any{
		"challengeToken": challengeToken,
		"publicKey": map[string]any{
			"challenge":        challenge,
			"rpId":             a.webauthnRPID(),
			"timeout":          60000,
			"allowCredentials": buildAllowCredentials(list),
			"userVerification": "preferred",
		},
	})
}

func (a *Server) passkeyStepUpFinish(w http.ResponseWriter, r *http.Request) {
	u, token, ok := a.totpRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		ChallengeToken string                `json:"challengeToken"`
		Credential     passkeyAssertionInput `json:"credential"`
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
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	var payload passkeyChallengePayload
	challUserID, err := a.consumeAuthChallengeTx(r.Context(), tx, body.ChallengeToken, purposePasskeyStepUp, &payload)
	if err != nil || challUserID != u.ID {
		failure(w, 400, "Passkey 验证请求已失效，请重试")
		return
	}
	if _, err := a.verifyAndUpdatePasskeyTx(r.Context(), tx, credID, payload.Challenge, u.ID, body.Credential); err != nil {
		failure(w, 400, "Passkey 验证未通过")
		return
	}
	stepUpToken, err := a.storeAuthChallengeTx(r.Context(), tx, purposeStepUpVerified, u.ID, map[string]int64{"userId": u.ID}, passkeyStepUpLifetime)
	if err != nil {
		failure(w, 503, "暂时无法签发验证凭据")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法完成 Passkey 验证")
		return
	}
	respond(w, 200, map[string]any{"stepUpToken": stepUpToken})
}
