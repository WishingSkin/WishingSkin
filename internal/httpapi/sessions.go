package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var validShortIDPattern = regexp.MustCompile(`^[a-f0-9]{24}$`)

type webSessionView struct {
	ID          string `json:"id"`
	Current     bool   `json:"current"`
	CreatedAt   int64  `json:"createdAt"`
	LastSeenAt  int64  `json:"lastSeenAt"`
	ExpiresAt   int64  `json:"expiresAt"`
	IPAddress   string `json:"ipAddress"`
	UserAgent   string `json:"userAgent"`
	DeviceLabel string `json:"deviceLabel"`
	LoginMethod string `json:"loginMethod"`
}

type gameTokenView struct {
	ID          string `json:"id"`
	ClientToken string `json:"clientToken"`
	ProfileUUID string `json:"profileUuid"`
	ProfileName string `json:"profileName"`
	CreatedAt   int64  `json:"createdAt"`
	LastUsedAt  int64  `json:"lastUsedAt"`
	ExpiresAt   int64  `json:"expiresAt"`
	IPAddress   string `json:"ipAddress"`
	DeviceLabel string `json:"deviceLabel"`
}

func (a *Server) registerSessions() {
	a.mux.HandleFunc("GET /api/account/sessions", a.accountSessions)
	a.mux.HandleFunc("DELETE /api/account/sessions/web/{id}", a.revokeWebSession)
	a.mux.HandleFunc("DELETE /api/account/sessions/web", a.revokeOtherWebSessions)
	a.mux.HandleFunc("DELETE /api/account/sessions/game/{id}", a.revokeGameToken)
	a.mux.HandleFunc("DELETE /api/account/sessions/game", a.revokeAllGameTokens)
}

func sessionPublicID(hash string) string {
	return tokenHash("ws-session-id:" + hash)[:24]
}

func gameTokenPublicID(hash string) string {
	return tokenHash("ws-game-id:" + hash)[:24]
}

func sanitizeUserAgent(raw string) string {
	var b strings.Builder
	b.Grow(min(len(raw), 255))
	lastSpace := false
	for _, r := range raw {
		if unicode.IsControl(r) || r == '\ufffd' {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() == 0 || lastSpace {
				continue
			}
			r = ' '
			lastSpace = true
		} else {
			lastSpace = false
		}
		if b.Len()+len(string(r)) > 255 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func requestMeta(r *http.Request) (ip, ua string) {
	if r == nil {
		return "", ""
	}
	ip = clientIP(r)
	if len(ip) > 64 {
		ip = ip[:64]
	}
	ua = sanitizeUserAgent(r.UserAgent())
	return ip, ua
}

func summarizeUserAgent(ua string) string {
	low := strings.ToLower(ua)
	if low == "" {
		return "未知设备"
	}
	browser := ""
	switch {
	case strings.Contains(low, "edg/"):
		browser = "Edge"
	case strings.Contains(low, "opr/") || strings.Contains(low, "opera"):
		browser = "Opera"
	case strings.Contains(low, "firefox/"):
		browser = "Firefox"
	case strings.Contains(low, "chrome/") || strings.Contains(low, "crios/"):
		browser = "Chrome"
	case strings.Contains(low, "safari/"):
		browser = "Safari"
	case strings.Contains(low, "hmcl"):
		return "HMCL 启动器"
	case strings.Contains(low, "pcl"):
		return "PCL2 启动器"
	case strings.Contains(low, "bakaxl"):
		return "BakaXL 启动器"
	case strings.Contains(low, "prism"):
		return "Prism Launcher"
	case strings.Contains(low, "multimc"):
		return "MultiMC"
	case strings.Contains(low, "authlib-injector"):
		return "authlib-injector"
	case strings.Contains(low, "java/"):
		return "Java 客户端"
	}
	osName := ""
	switch {
	case strings.Contains(low, "windows"):
		osName = "Windows"
	case strings.Contains(low, "iphone") || strings.Contains(low, "ipad"):
		osName = "iOS"
	case strings.Contains(low, "android"):
		osName = "Android"
	case strings.Contains(low, "mac os x") || strings.Contains(low, "macintosh"):
		osName = "macOS"
	case strings.Contains(low, "linux"):
		osName = "Linux"
	}
	switch {
	case browser != "" && osName != "":
		return browser + " · " + osName
	case browser != "":
		return browser
	case osName != "":
		return osName
	}
	if len([]rune(ua)) > 48 {
		return string([]rune(ua)[:48]) + "…"
	}
	return ua
}

func (a *Server) insertWebSession(ctx context.Context, tx *sql.Tx, rawToken string, userID int64, r *http.Request, loginMethod string) error {
	now := time.Now().Unix()
	expires := now + 86400
	ip, ua := requestMeta(r)
	if loginMethod == "" {
		loginMethod = "password"
	}
	hash := tokenHash(rawToken)
	if _, err := tx.ExecContext(ctx, a.s.Bind("INSERT INTO web_sessions(token_hash,user_id,expires_at,created_at,last_seen_at,ip_address,user_agent,login_method) VALUES(?,?,?,?,?,?,?,?)"), hash, userID, expires, now, now, ip, ua, loginMethod); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, a.s.Bind("INSERT INTO web_session_auth(token_hash,auth_time) VALUES(?,?)"), hash, now)
	return err
}

func (a *Server) touchWebSession(ctx context.Context, hash string, lastSeen int64) {
	now := time.Now().Unix()
	if lastSeen > 0 && now-lastSeen < 300 {
		return
	}
	_, _ = a.s.DB.ExecContext(ctx, a.s.Bind("UPDATE web_sessions SET last_seen_at=? WHERE token_hash=? AND (last_seen_at=0 OR last_seen_at<?)"), now, hash, now-300)
}

func (a *Server) accountSessions(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	now := time.Now().Unix()
	currentHash := tokenHash(token)

	rows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT token_hash,created_at,last_seen_at,expires_at,ip_address,user_agent,login_method FROM web_sessions WHERE user_id=? AND expires_at>? ORDER BY last_seen_at DESC,expires_at DESC"), u.ID, now)
	if err != nil {
		failure(w, 503, "暂时无法读取设备会话")
		return
	}
	webSessions := []webSessionView{}
	for rows.Next() {
		var hash, ip, ua, method string
		var createdAt, lastSeenAt, expiresAt int64
		if err := rows.Scan(&hash, &createdAt, &lastSeenAt, &expiresAt, &ip, &ua, &method); err != nil {
			rows.Close()
			failure(w, 503, "暂时无法读取设备会话")
			return
		}
		if createdAt == 0 {
			createdAt = expiresAt - 86400
		}
		if lastSeenAt == 0 {
			lastSeenAt = createdAt
		}
		webSessions = append(webSessions, webSessionView{
			ID:          sessionPublicID(hash),
			Current:     hash == currentHash,
			CreatedAt:   createdAt,
			LastSeenAt:  lastSeenAt,
			ExpiresAt:   expiresAt,
			IPAddress:   ip,
			UserAgent:   ua,
			DeviceLabel: summarizeUserAgent(ua),
			LoginMethod: method,
		})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		failure(w, 503, "暂时无法读取设备会话")
		return
	}
	rows.Close()

	gRows, err := a.s.DB.QueryContext(r.Context(), a.s.Bind("SELECT g.token_hash,g.client_token,g.profile_uuid,COALESCE(c.name,''),g.created_at,g.last_used_at,g.expires_at,g.ip_address,g.user_agent FROM game_tokens g LEFT JOIN characters c ON c.uuid=g.profile_uuid AND c.user_id=g.user_id WHERE g.user_id=? AND g.expires_at>? ORDER BY g.last_used_at DESC,g.expires_at DESC"), u.ID, now)
	if err != nil {
		failure(w, 503, "暂时无法读取游戏令牌")
		return
	}
	gameTokens := []gameTokenView{}
	for gRows.Next() {
		var hash, clientTok, profileUUID, profileName, ip, ua string
		var createdAt, lastUsedAt, expiresAt int64
		if err := gRows.Scan(&hash, &clientTok, &profileUUID, &profileName, &createdAt, &lastUsedAt, &expiresAt, &ip, &ua); err != nil {
			gRows.Close()
			failure(w, 503, "暂时无法读取游戏令牌")
			return
		}
		if createdAt == 0 {
			createdAt = expiresAt - int64(gameTokenLifetime/time.Second)
		}
		if lastUsedAt == 0 {
			lastUsedAt = createdAt
		}
		maskedClient := clientTok
		if len(maskedClient) > 16 {
			maskedClient = maskedClient[:8] + "…" + maskedClient[len(maskedClient)-4:]
		}
		gameTokens = append(gameTokens, gameTokenView{
			ID:          gameTokenPublicID(hash),
			ClientToken: maskedClient,
			ProfileUUID: profileUUID,
			ProfileName: profileName,
			CreatedAt:   createdAt,
			LastUsedAt:  lastUsedAt,
			ExpiresAt:   expiresAt,
			IPAddress:   ip,
			DeviceLabel: summarizeUserAgent(ua),
		})
	}
	if err := gRows.Err(); err != nil {
		gRows.Close()
		failure(w, 503, "暂时无法读取游戏令牌")
		return
	}
	gRows.Close()

	respond(w, 200, map[string]any{
		"webSessions": webSessions,
		"gameTokens":  gameTokens,
	})
}

func (a *Server) revokeWebSession(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id := r.PathValue("id")
	if !validShortIDPattern.MatchString(id) {
		failure(w, 404, "会话不存在")
		return
	}
	currentHash := tokenHash(token)
	if id == sessionPublicID(currentHash) {
		failure(w, 400, "不能在此处撤销当前正在使用的会话，请点击退出登录")
		return
	}

	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	rows, err := tx.QueryContext(r.Context(), a.s.Bind("SELECT token_hash FROM web_sessions WHERE user_id=? AND expires_at>? FOR UPDATE"), u.ID, time.Now().Unix())
	if err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	var targetHash string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			failure(w, 503, "暂时无法撤销会话")
			return
		}
		if sessionPublicID(h) == id {
			targetHash = h
			break
		}
	}
	rows.Close()
	if targetHash == "" {
		failure(w, 404, "会话不存在或已失效")
		return
	}
	if targetHash == currentHash {
		failure(w, 400, "不能在此处撤销当前正在使用的会话，请点击退出登录")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_session_auth WHERE token_hash=?"), targetHash); err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_sessions WHERE token_hash=? AND user_id=?"), targetHash, u.ID); err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.session.revoke", "user", strconv.FormatInt(u.ID, 10)); err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法撤销会话")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) revokeOtherWebSessions(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	currentHash := tokenHash(token)
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法撤销其他会话")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_session_auth WHERE token_hash<>? AND token_hash IN (SELECT token_hash FROM web_sessions WHERE user_id=?)"), currentHash, u.ID); err != nil {
		failure(w, 503, "暂时无法撤销其他会话")
		return
	}
	res, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_sessions WHERE user_id=? AND token_hash<>?"), u.ID, currentHash)
	if err != nil {
		failure(w, 503, "暂时无法撤销其他会话")
		return
	}
	revoked, _ := res.RowsAffected()
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.sessions.revoke_other", "user", strconv.FormatInt(u.ID, 10)); err != nil {
		failure(w, 503, "暂时无法撤销其他会话")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法撤销其他会话")
		return
	}
	respond(w, 200, map[string]int64{"revoked": revoked})
}

func (a *Server) revokeGameToken(w http.ResponseWriter, r *http.Request) {
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	id := r.PathValue("id")
	if !validShortIDPattern.MatchString(id) {
		failure(w, 404, "游戏令牌不存在")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	rows, err := tx.QueryContext(r.Context(), a.s.Bind("SELECT token_hash FROM game_tokens WHERE user_id=? FOR UPDATE"), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	var targetHash string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			failure(w, 503, "暂时无法吊销游戏令牌")
			return
		}
		if gameTokenPublicID(h) == id {
			targetHash = h
			break
		}
	}
	rows.Close()
	if targetHash == "" {
		failure(w, 404, "游戏令牌不存在或已失效")
		return
	}
	if _, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM game_tokens WHERE token_hash=? AND user_id=?"), targetHash, u.ID); err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.game_token.revoke", "user", strconv.FormatInt(u.ID, 10)); err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) revokeAllGameTokens(w http.ResponseWriter, r *http.Request) {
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
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	defer tx.Rollback()
	if err := a.lockWebAccount(r.Context(), tx, u.ID, token); err != nil {
		sessionError(w, err)
		return
	}
	res, err := tx.ExecContext(r.Context(), a.s.Bind("DELETE FROM game_tokens WHERE user_id=?"), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	revoked, _ := res.RowsAffected()
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "account.game_tokens.revoke_all", "user", strconv.FormatInt(u.ID, 10)); err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法吊销游戏令牌")
		return
	}
	respond(w, 200, map[string]int64{"revoked": revoked})
}
