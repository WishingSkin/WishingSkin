package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/credential"
	"github.com/WishingSkin/WishingSkin/internal/mailer"
	pluginregistry "github.com/WishingSkin/WishingSkin/internal/plugins"
	"github.com/WishingSkin/WishingSkin/internal/runtimeplugin"
	"github.com/WishingSkin/WishingSkin/internal/store"
	sdk "github.com/WishingSkin/WishingSkin/pkg/plugin"
	blob "github.com/WishingSkin/WishingSkin/pkg/storage"
	"github.com/coreos/go-oidc/v3/oidc"
)

type Config struct {
	PublicURL, TextureDir, Version                  string
	TextureAccountLimitBytes, TextureSiteLimitBytes int64
	PluginDir                                       string
	OfficialPluginPublicKeys                        []ed25519.PublicKey
	Assets                                          fs.FS
	MailSender                                      MailSender
	Challenge                                       ChallengeVerifier
	TurnstileSiteKey                                string
	TrustedProxies                                  []netip.Prefix
	SettingsKey                                     []byte
	SMTP                                            *mailer.SMTP
	TurnstileSecret                                 string
	OIDC                                            OIDCSettings
	CommunityPlugins                                []sdk.Plugin
	MigrationCacheTTL                               time.Duration
}
type Server struct {
	communityRuntime   communityRuntime
	dynamic            *runtimeplugin.Manager
	dynamicMu          sync.Mutex
	hostAPI            *http.Server
	hostAPIListener    net.Listener
	hostAPIURL         string
	hostAuth           *pluginHostAuth
	ops                operationsRuntime
	s                  *store.Store
	cfg                Config
	mux                *http.ServeMux
	hashes             chan struct{}
	uploads            chan struct{}
	uploadAccountLimit limiter
	uploadIPLimit      limiter
	loginLimit         limiter
	gameLoginLimit     limiter
	oidcLimit          limiter
	oauthLimit         limiter
	introspectionLimit limiter
	passwordLimit      limiter
	registrationLimit  limiter
	mailLimit          limiter
	mailCooldown       limiter
	loginFailures      limiter
	mailSlots          chan struct{}
	connectorSlots     chan struct{}
	minecraftClient    *http.Client
	minecraftEndpoints minecraftEndpoints
	mojangLookupLimit  limiter
	mojangClient       *http.Client
	mojangEndpoints    mojangImportEndpoints
	dummy              string
	pointsNow          func() time.Time
	totpNow            func() time.Time
	totpLimit          limiter
	pointRedeemLimit   limiter
	plugins            *pluginregistry.Registry
	pluginEvents       *pluginregistry.EventBus
	dynamicCalls       sync.Map
	storageMu            sync.Mutex
	storageConfigHash    string
	remoteStorage        blob.BlobStore
	offsiteStoreOverride blob.BlobStore
	oidcMu              sync.Mutex
	oidcProvider        *oidc.Provider
	oidcConfigHash      string
	migrationMu         sync.RWMutex
	migrationReadyUntil time.Time
}
type User struct {
	ID                       int64  `json:"id"`
	Email                    string `json:"email"`
	Nickname                 string `json:"nickname"`
	IsAdmin                  bool   `json:"isAdmin"`
	EmailVerified            bool   `json:"emailVerified"`
	LegacyAccount            bool   `json:"legacyAccount"`
	SecurityOnboardingNeeded bool   `json:"securityOnboardingNeeded,omitempty"`
	credentialHash           string
	sessionToken             string
}
type Character struct {
	ID       int64  `json:"id"`
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	SkinHash string `json:"skinHash"`
	CapeHash string `json:"capeHash"`
	Model    string `json:"model"`
}

func New(s *store.Store, cfg Config) (*Server, error) {
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("public URL must be an http(s) origin")
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	dummy, err := credential.Hash("unavailable-account-timing")
	if err != nil {
		return nil, err
	}
	registry, err := pluginregistry.NewRegistry(pluginregistry.Builtins()...)
	if err != nil {
		return nil, err
	}
	a := &Server{s: s, cfg: cfg, mux: http.NewServeMux(), hashes: make(chan struct{}, 2), uploads: make(chan struct{}, 2), dummy: dummy, plugins: registry, loginLimit: limiter{entries: map[string]bucket{}, now: time.Now}, passwordLimit: limiter{entries: map[string]bucket{}, now: time.Now}}
	a.pluginEvents = pluginregistry.NewEventBus()
	a.communityRuntime.pages = map[string]sdk.Page{}
	a.communityRuntime.tasks = map[string]registeredTask{}
	a.communityRuntime.running = map[string]context.CancelFunc{}
	a.communityRuntime.ctx = context.Background()
	for _, p := range cfg.CommunityPlugins {
		m := p.Manifest()
		if strings.HasPrefix(m.ID, "wishingskin.") {
			return nil, errors.New("reserved official plugin namespace")
		}
		if err := a.plugins.Register(m); err != nil {
			return nil, err
		}
		if err := p.Register(&communityHost{a: a, manifest: m, routes: map[string]bool{}}); err != nil {
			return nil, err
		}
	}
	if err := a.initDynamicPlugins(); err != nil {
		return nil, err
	}
	a.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, map[string]string{"status": "alive"}) })
	a.mux.HandleFunc("GET /readyz", a.ready)
	a.registrationLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 5, window: time.Hour}
	a.mailLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 3, window: time.Hour}
	a.mailCooldown = limiter{entries: map[string]bucket{}, now: time.Now, max: 1}
	a.loginFailures = limiter{entries: map[string]bucket{}, now: time.Now, max: 5, window: 15 * time.Minute}
	a.gameLoginLimit = limiter{entries: map[string]bucket{}, now: time.Now}
	a.oidcLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 20}
	a.oauthLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 120}
	a.introspectionLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 300}
	a.uploadAccountLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 10}
	a.uploadIPLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 30}
	a.mojangLookupLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 20}
	a.mailSlots = make(chan struct{}, 2)
	a.connectorSlots = make(chan struct{}, 2)
	a.mux.HandleFunc("GET /api/site", a.site)
	a.mux.HandleFunc("GET /api/notices", a.notices)
	a.mux.HandleFunc("DELETE /api/admin/notices/{id}", a.deleteNotice)
	a.registerAccountAccess()
	a.registerPasskeys()
	a.registerSecurityPreferences()
	a.registerSessions()
	a.totpNow = time.Now
	a.totpLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 20, window: 5 * time.Minute}
	a.pointRedeemLimit = limiter{entries: map[string]bucket{}, now: time.Now, max: 10, window: 15 * time.Minute}
	a.registerTOTP()
	a.registerOIDC()
	a.registerMinecraft()
	a.registerNotifications()
	a.registerOAuth()
	a.registerConnectors()
	a.registerCustomization()
	a.registerAdministration()
	a.registerAdminTrendsAndBulk()
	a.registerMojangImport()
	a.registerOutfits()
	a.registerCreatorsAndCollections()
	a.registerModeration()
	a.registerContentReview()
	a.registerOperations()
	a.mux.HandleFunc("GET /cdn/textures/{hash}", a.cdnTexture)
	a.registerResourceAdministration()
	a.registerReports()
	a.registerPlugins()
	a.registerPoints()
	a.pointsNow = time.Now
	a.mux.HandleFunc("POST /api/auth/login", a.login)
	a.mux.HandleFunc("GET /api/auth/me", a.me)
	a.mux.HandleFunc("POST /api/auth/logout", a.logout)
	a.mux.HandleFunc("POST /api/auth/password", a.changePassword)
	a.mux.HandleFunc("GET /api/characters", a.characters)
	a.mux.HandleFunc("POST /api/characters", a.createCharacter)
	a.mux.HandleFunc("PATCH /api/characters/{id}", a.updateCharacter)
	a.mux.HandleFunc("DELETE /api/characters/{id}", a.deleteCharacter)
	a.mux.HandleFunc("PUT /api/characters/{id}/textures/{kind}", a.bindTexture)
	a.mux.HandleFunc("GET /api/account/quota", a.accountQuota)
	a.mux.HandleFunc("GET /api/textures", a.listTextures)
	a.mux.HandleFunc("POST /api/textures", a.uploadTexture)
	a.mux.HandleFunc("PATCH /api/textures/{id}", a.manageTextureRecord)
	a.mux.HandleFunc("DELETE /api/textures/{id}", a.manageTextureRecord)
	a.mux.HandleFunc("GET /api/library", a.publicLibrary)
	a.mux.HandleFunc("GET /api/library/{id}", a.publicLibrary)
	a.mux.HandleFunc("PUT /api/library/{id}/like", a.manageTextureLike)
	a.mux.HandleFunc("DELETE /api/library/{id}/like", a.manageTextureLike)
	a.mux.HandleFunc("GET /api/wardrobe", a.wardrobe)
	a.mux.HandleFunc("PUT /api/wardrobe/{id}", a.manageWardrobe)
	a.mux.HandleFunc("PATCH /api/wardrobe/{id}", a.manageWardrobe)
	a.mux.HandleFunc("DELETE /api/wardrobe/{id}", a.manageWardrobe)
	a.mux.HandleFunc("PATCH /api/admin/settings", a.updateAdminSettings)
	a.mux.HandleFunc("GET /textures/{hash}", a.texture)
	a.mux.HandleFunc("GET /csl/textures/{hash}", a.texture)
	a.mux.HandleFunc("GET /defaults/skins/{model}", a.defaultSkin)
	a.mux.HandleFunc("GET /raw/{tid}", a.legacyRawTexture)
	a.mux.HandleFunc("GET /api/integration", a.integration)
	a.mux.HandleFunc("GET /{file}", a.legacyRoot)
	a.mux.HandleFunc("GET /csl/{file}", a.legacyPlayerJSON)
	a.mux.HandleFunc("GET /skin/{file}", a.legacyPlayerTexture)
	a.mux.HandleFunc("GET /cape/{file}", a.legacyPlayerTexture)
	a.mux.HandleFunc("GET /csl/skin/{file}", a.legacyPlayerTexture)
	a.mux.HandleFunc("GET /csl/cape/{file}", a.legacyPlayerTexture)
	a.registerYggdrasil()
	a.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { failure(w, 404, "接口不存在") })
	if cfg.Assets != nil {
		a.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			a.serveAssetOrSPA(w, r)
		})
	}
	return a, nil
}

func (a *Server) serveAssetOrSPA(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Assets == nil {
		http.NotFound(w, r)
		return
	}
	pagePath := strings.TrimSuffix(r.URL.Path, "/")
	known := isSPAPath(r.URL.Path)
	pluginPage := strings.HasPrefix(pagePath, "/admin/plugins/")
	userToolPage := strings.HasPrefix(pagePath, "/user/tools/")
	if known && pluginPage && a.plugins != nil {
		_, known = a.plugins.State(strings.TrimPrefix(pagePath, "/admin/plugins/"))
	}
	if known && userToolPage {
		rest := strings.TrimPrefix(pagePath, "/user/tools/")
		pid, fid, ok := strings.Cut(rest, "/")
		known = false
		if ok && a.dynamic != nil {
			if item, exists := a.dynamic.Get(pid); exists && slices.Contains(item.Grants, "user.frontend") {
				for _, uf := range item.Package.UserFrontends {
					if uf.ID == fid {
						known = true
						break
					}
				}
			}
		}
	}
	if known {
		clone := r.Clone(r.Context())
		// Serve the root directory so FileServerFS can select index.html without
		// redirecting the SPA route back to ./.
		clone.URL.Path = "/"
		clone.URL.RawPath = ""
		http.FileServerFS(a.cfg.Assets).ServeHTTP(w, clone)
		return
	}
	if file, err := fs.Stat(a.cfg.Assets, strings.TrimPrefix(r.URL.Path, "/")); err == nil && !file.IsDir() {
		http.FileServerFS(a.cfg.Assets).ServeHTTP(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/assets/") || (path.Ext(r.URL.Path) != "" && !pluginPage && !userToolPage) {
		http.FileServerFS(a.cfg.Assets).ServeHTTP(w, r)
		return
	}
	index, err := fs.ReadFile(a.cfg.Assets, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(index)
	}
}

func (a *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r = a.proxyRequest(r)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Authlib-Injector-API-Location", a.cfg.PublicURL+"/api/yggdrasil/")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/oauth/") || strings.HasPrefix(r.URL.Path, "/cdn/") || strings.HasPrefix(r.URL.Path, "/textures/") || strings.HasPrefix(r.URL.Path, "/csl/") || strings.HasPrefix(r.URL.Path, "/skin/") || strings.HasPrefix(r.URL.Path, "/cape/") || strings.HasPrefix(r.URL.Path, "/raw/") || strings.HasSuffix(r.URL.Path, ".json") {
		pending, err := a.isMigrationPending(r.Context())
		if err != nil || pending {
			if strings.HasPrefix(r.URL.Path, "/api/yggdrasil") {
				yfail(w, 503, "ServiceUnavailableException", "Migration pending")
			} else {
				failure(w, 503, "站点正在迁移，暂不可用")
			}
			return
		}
	}
	a.mux.ServeHTTP(w, r)
}

func (a *Server) isMigrationPending(ctx context.Context) (bool, error) {
	if a.cfg.MigrationCacheTTL > 0 {
		a.migrationMu.RLock()
		until := a.migrationReadyUntil
		a.migrationMu.RUnlock()
		if time.Now().Before(until) {
			return false, nil
		}
	}
	var status string
	err := a.s.DB.QueryRowContext(ctx, "SELECT status FROM migration_state WHERE id=1").Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		status = ""
		err = nil
	}
	if err != nil {
		return false, err
	}
	if status == "pending" {
		return true, nil
	}
	if a.cfg.MigrationCacheTTL > 0 {
		a.migrationMu.Lock()
		a.migrationReadyUntil = time.Now().Add(a.cfg.MigrationCacheTTL)
		a.migrationMu.Unlock()
	}
	return false, nil
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func failure(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]string{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 8192)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	if err := d.Decode(v); err != nil {
		failure(w, 400, "请求内容无效")
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		failure(w, 400, "请求内容无效")
		return false
	}
	return true
}
func secret() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}
func tokenHash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func csrf(s string) string      { return tokenHash("wishingskin-csrf:" + s) }

func (a *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.s.DB.PingContext(ctx); err != nil {
		failure(w, 503, "数据库暂不可用")
		return
	}
	var status string
	err := a.s.DB.QueryRowContext(ctx, "SELECT status FROM migration_state WHERE id=1").Scan(&status)
	if (err != nil && !errors.Is(err, sql.ErrNoRows)) || status == "pending" {
		failure(w, 503, "站点迁移尚未完成")
		return
	}
	if _, _, err := a.serviceSettings(ctx); err != nil {
		failure(w, 503, "服务设置不可用，请检查本地设置密钥")
		return
	}
	if _, err := a.oidcSettings(ctx); err != nil {
		failure(w, 503, "OIDC 设置不可用，请检查本地设置密钥")
		return
	}
	if _, err := a.minecraftSettings(ctx, a.s.DB); err != nil {
		failure(w, 503, "正版验证设置不可用，请检查本地设置密钥")
		return
	}
	respond(w, 200, map[string]string{"status": "ready"})
}

func (a *Server) authenticate(ctx context.Context, email, password string) (User, error) {
	var u User
	var hash, method, salt string
	var banned bool
	if len(email) > 254 || len(password) > 1024 || password == "" {
		return u, errCredentials
	}
	select {
	case a.hashes <- struct{}{}:
		defer func() { <-a.hashes }()
	default:
		return u, errBusy
	}
	var permission int
	var verificationRequired bool
	err := a.s.DB.QueryRowContext(ctx, a.s.Bind("SELECT u.id,u.email,u.nickname,u.password_hash,u.password_method,u.password_salt,u.banned,u.permission,COALESCE(s.email_verified,FALSE),s.user_id IS NULL,COALESCE(s.verification_required,FALSE) FROM users u LEFT JOIN account_states s ON s.user_id=u.id WHERE u.email_key=?"), strings.ToLower(strings.TrimSpace(email))).Scan(&u.ID, &u.Email, &u.Nickname, &hash, &method, &salt, &banned, &permission, &u.EmailVerified, &u.LegacyAccount, &verificationRequired)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = credential.Verify("ARGON2ID", a.dummy, "", password)
		return User{}, errCredentials
	}
	if err != nil {
		return User{}, err
	}
	u.IsAdmin = permission >= 2
	return a.verifyUserCredential(ctx, u, hash, method, salt, password, banned, permission, verificationRequired)
}

func (a *Server) verifyUserCredential(ctx context.Context, u User, hash, method, salt, password string, banned bool, permission int, verificationRequired bool) (User, error) {
	u.IsAdmin = permission >= 2
	ok, err := credential.Verify(method, hash, salt, password)
	if err != nil || !ok || banned {
		return User{}, errCredentials
	}
	if !u.EmailVerified && verificationRequired {
		return User{}, errUnverified
	}
	u.credentialHash = hash
	if method != "ARGON2ID" || !strings.HasPrefix(hash, "$argon2id$") {
		updated, err := credential.Hash(password)
		if err != nil {
			return User{}, err
		}
		result, err := a.s.DB.ExecContext(ctx, a.s.Bind("UPDATE users SET password_hash=?,password_method='ARGON2ID',password_salt='' WHERE id=? AND password_hash=? AND banned=?"), updated, u.ID, hash, false)
		if err != nil {
			return User{}, err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return User{}, err
		}
		if rows != 1 {
			return User{}, errCredentials
		}
		u.credentialHash = updated
	}
	return u, nil
}

func (a *Server) authenticateCharacter(ctx context.Context, characterName, password string) (User, gameProfile, error) {
	var u User
	var profile gameProfile
	var hash, method, salt string
	var banned bool
	if characterName == "" || len(characterName) > 64 || len(password) > 1024 || password == "" {
		return u, profile, errCredentials
	}
	select {
	case a.hashes <- struct{}{}:
		defer func() { <-a.hashes }()
	default:
		return u, profile, errBusy
	}
	var permission int
	var verificationRequired bool
	err := a.s.DB.QueryRowContext(ctx, a.s.Bind("SELECT u.id,u.email,u.nickname,u.password_hash,u.password_method,u.password_salt,u.banned,u.permission,COALESCE(s.email_verified,FALSE),s.user_id IS NULL,COALESCE(s.verification_required,FALSE),c.uuid,c.name FROM characters c JOIN users u ON u.id=c.user_id LEFT JOIN account_states s ON s.user_id=u.id WHERE c.name_key=?"), strings.ToLower(strings.TrimSpace(characterName))).Scan(&u.ID, &u.Email, &u.Nickname, &hash, &method, &salt, &banned, &permission, &u.EmailVerified, &u.LegacyAccount, &verificationRequired, &profile.ID, &profile.Name)
	if errors.Is(err, sql.ErrNoRows) {
		_, _ = credential.Verify("ARGON2ID", a.dummy, "", password)
		return User{}, gameProfile{}, errCredentials
	}
	if err != nil {
		return User{}, gameProfile{}, err
	}
	verified, err := a.verifyUserCredential(ctx, u, hash, method, salt, password, banned, permission, verificationRequired)
	if err != nil {
		return User{}, gameProfile{}, err
	}
	return verified, profile, nil
}

var errCredentials = errors.New("invalid credentials")
var errBusy = errors.New("authentication busy")

func (a *Server) login(w http.ResponseWriter, r *http.Request) {
	if !a.sameOrigin(r) {
		failure(w, 403, "请求来源无效")
		return
	}
	if !a.loginLimit.allow(r) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "登录尝试过于频繁，请稍后重试")
		return
	}
	var body struct {
		Email          string `json:"email"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstileToken"`
		TOTPCode       string `json:"totpCode"`
	}
	if !decode(w, r, &body) {
		return
	}
	accountKey := "account:" + tokenHash(strings.ToLower(strings.TrimSpace(body.Email)))
	ipKey := "ip:" + connectionIP(r)
	if !a.loginLimit.allowKey(accountKey) {
		a.authError(w, errBusy)
		return
	}
	retryAfter := max(a.loginFailures.retryAfter(accountKey), a.loginFailures.retryAfter(ipKey))
	challenged := retryAfter > 0
	if challenged {
		services, err := a.services(r.Context())
		if err != nil {
			failure(w, 503, "人机验证暂不可用，请重试")
			return
		}
		if !services.challengeConfigured() {
			w.Header().Set("Retry-After", strconv.FormatInt(int64((retryAfter+time.Second-1)/time.Second), 10))
			failure(w, 429, "登录尝试过于频繁，请稍后重试")
			return
		}
		if !verifyChallenge(w, r, services.Challenge, body.TurnstileToken, "login") {
			return
		}
	}
	u, err := a.authenticate(r.Context(), body.Email, body.Password)
	if err != nil {
		if errors.Is(err, errCredentials) {
			a.loginFailures.allowKey(accountKey)
			a.loginFailures.allowKey(ipKey)
			if !challenged && (a.loginFailures.retryAfter(accountKey) > 0 || a.loginFailures.retryAfter(ipKey) > 0) {
				services, err := a.services(r.Context())
				challenged = err == nil && services.challengeConfigured()
			}
			respond(w, 401, map[string]any{"error": "邮箱或密码不正确", "captchaRequired": challenged})
			return
		}
		a.authError(w, err)
		return
	}
	// A valid password and any required challenge clear password guessing state.
	// Second-factor failures are governed by the separate TOTP limiter below.
	a.loginFailures.reset(accountKey)
	if challenged {
		a.loginFailures.reset(ipKey)
	}
	token, err := secret()
	if err != nil {
		failure(w, 500, "无法创建会话")
		return
	}
	tx, err := a.s.DB.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		a.authError(w, err)
		return
	}
	defer tx.Rollback()
	err = a.lockAuthenticatedUser(r.Context(), tx, u)
	var twoFactorState userTwoFactorState
	if err == nil {
		twoFactorState, err = a.loadTwoFactorState(r.Context(), tx, u.ID)
	}
	if err != nil {
		a.authError(w, err)
		return
	}
	if twoFactorState.EffectiveEnabled {
		if !a.totpLimit.allow(r) || !a.totpLimit.allowKey("account:"+strconv.FormatInt(u.ID, 10)) {
			w.Header().Set("Retry-After", "300")
			respond(w, 429, map[string]any{
				"error":                 "验证尝试过于频繁，请五分钟后重试",
				"twoFactorRequired":     true,
				"totpRequired":          twoFactorState.TOTPEnabled,
				"passkeyRequired":       twoFactorState.PasskeyCount > 0,
				"preferredSecondFactor": twoFactorState.EffectivePreferred,
				"captchaRequired":       false,
			})
			return
		}
		if strings.TrimSpace(body.TOTPCode) != "" && twoFactorState.TOTPEnabled {
			if err := a.consumeTOTP(r.Context(), tx, u.ID, body.TOTPCode); err != nil {
				if errors.Is(err, errTOTPRequired) || errors.Is(err, errTOTP) {
					respond(w, 401, map[string]any{
						"error":             "验证码或恢复码无效，请重试",
						"twoFactorRequired": true,
						"totpRequired":      true,
						"captchaRequired":   false,
					})
					return
				}
				a.authError(w, err)
				return
			}
		} else {
			challengeToken, cErr := a.storeAuthChallengeTx(r.Context(), tx, purposeLogin2FA, u.ID, login2FAPayload{
				UserID:         u.ID,
				CredentialHash: u.credentialHash,
			}, passkeyChallengeTTL)
			if cErr != nil {
				a.authError(w, cErr)
				return
			}
			if cErr := tx.Commit(); cErr != nil {
				a.authError(w, cErr)
				return
			}
			methods := []string{}
			if twoFactorState.PasskeyCount > 0 {
				methods = append(methods, "passkey")
			}
			if twoFactorState.TOTPEnabled {
				methods = append(methods, "totp")
			}
			respond(w, 401, map[string]any{
				"error":                 "此账号已开启双重验证，请完成验证",
				"twoFactorRequired":     true,
				"totpRequired":          twoFactorState.TOTPEnabled,
				"passkeyRequired":       twoFactorState.PasskeyCount > 0,
				"preferredSecondFactor": twoFactorState.EffectivePreferred,
				"availableMethods":      methods,
				"challengeToken":        challengeToken,
				"captchaRequired":       false,
			})
			return
		}
	}
	err = a.insertWebSession(r.Context(), tx, token, u.ID, r, "password")
	if err == nil {
		a.populateUserSecurityOnboarding(r.Context(), tx, &u)
		err = tx.Commit()
	}
	if err != nil {
		a.authError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ws_session", Value: token, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: 86400})
	respond(w, 200, map[string]any{"user": u, "csrfToken": csrf(token)})
}
func (a *Server) sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" || o == a.cfg.PublicURL {
		return true
	}
	// Local previews are commonly opened once as localhost and once as
	// 127.0.0.1. Keep production origins strict while allowing only equivalent
	// loopback hosts on the same scheme and port.
	expected, expectedErr := url.Parse(a.cfg.PublicURL)
	actual, actualErr := url.Parse(o)
	if expectedErr != nil || actualErr != nil || expected.Scheme != actual.Scheme || expected.Port() != actual.Port() || expected.User != nil || actual.User != nil || expected.Path != "" && expected.Path != "/" || actual.Path != "" && actual.Path != "/" {
		return false
	}
	return loopbackOriginHost(expected.Hostname()) && loopbackOriginHost(actual.Hostname())
}

func loopbackOriginHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address, err := netip.ParseAddr(host)
	return err == nil && address.IsLoopback()
}
func (a *Server) authError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errBusy):
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "登录繁忙，请稍后重试")
	case errors.Is(err, errCredentials):
		failure(w, 401, "邮箱或密码不正确")
	case errors.Is(err, errUnverified):
		respond(w, 403, map[string]any{"error": "请先验证邮箱后登录", "emailVerificationRequired": true})
	default:
		failure(w, 503, "暂时无法登录")
	}
}
func (a *Server) current(r *http.Request) (User, string, error) {
	c, err := r.Cookie("ws_session")
	if err != nil || len(c.Value) != 64 {
		return User{}, "", errCredentials
	}
	var u User
	var permission int
	var lastSeen int64
	hash := tokenHash(c.Value)
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT u.id,u.email,u.nickname,u.permission,COALESCE(a.email_verified,FALSE),a.user_id IS NULL,s.last_seen_at FROM web_sessions s JOIN users u ON u.id=s.user_id LEFT JOIN account_states a ON a.user_id=u.id WHERE s.token_hash=? AND s.expires_at>? AND u.banned=? AND (a.user_id IS NULL OR a.email_verified=TRUE OR a.verification_required=FALSE)"), hash, time.Now().Unix(), false).Scan(&u.ID, &u.Email, &u.Nickname, &permission, &u.EmailVerified, &u.LegacyAccount, &lastSeen)
	u.IsAdmin = permission >= 2
	u.sessionToken = c.Value
	if err == nil {
		a.touchWebSession(r.Context(), hash, lastSeen)
	}
	return u, c.Value, err
}

func (a *Server) lockWebSession(ctx context.Context, tx *sql.Tx, user int64, token string) error {
	if token == "" {
		return errCredentials
	}
	var active bool
	err := tx.QueryRowContext(ctx, a.s.Bind("SELECT TRUE FROM web_sessions WHERE token_hash=? AND user_id=? AND expires_at>? AND NOT EXISTS (SELECT 1 FROM account_states WHERE user_id=? AND verification_required=TRUE AND email_verified=FALSE) FOR UPDATE"), tokenHash(token), user, time.Now().Unix(), user).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		return errCredentials
	}
	return err
}

func sessionError(w http.ResponseWriter, err error) {
	if errors.Is(err, errCredentials) || errors.Is(err, sql.ErrNoRows) {
		failure(w, 401, "请先登录")
		return
	}
	failure(w, 503, "暂时无法验证会话")
}
func (a *Server) me(w http.ResponseWriter, r *http.Request) {
	u, t, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	a.populateUserSecurityOnboarding(r.Context(), a.s.DB, &u)
	respond(w, 200, map[string]any{"user": u, "csrfToken": csrf(t)})
}
func (a *Server) logout(w http.ResponseWriter, r *http.Request) {
	_, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.sameOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(csrf(token))) != 1 {
		failure(w, 403, "请求校验失败")
		return
	}
	hash := tokenHash(token)
	_, _ = a.s.DB.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_session_auth WHERE token_hash=?"), hash)
	if _, err = a.s.DB.ExecContext(r.Context(), a.s.Bind("DELETE FROM web_sessions WHERE token_hash=?"), hash); err != nil {
		failure(w, 503, "暂时无法退出")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ws_session", Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.cfg.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(204)
}
func (a *Server) userCharacters(ctx context.Context, id int64) ([]Character, error) {
	rows, err := a.s.DB.QueryContext(ctx, a.s.Bind("SELECT c.id,c.uuid,c.name,CASE WHEN EXISTS (SELECT 1 FROM textures f WHERE f.hash=c.skin_hash AND (f.deleted=TRUE OR NOT "+availableTextureSQL+")) THEN '' ELSE c.skin_hash END,CASE WHEN EXISTS (SELECT 1 FROM textures f WHERE f.hash=c.cape_hash AND (f.deleted=TRUE OR NOT "+availableTextureSQL+")) THEN '' ELSE c.cape_hash END,c.model FROM characters c WHERE c.user_id=? ORDER BY c.id"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Character{}
	for rows.Next() {
		var c Character
		if err := rows.Scan(&c.ID, &c.UUID, &c.Name, &c.SkinHash, &c.CapeHash, &c.Model); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (a *Server) characters(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	out, err := a.userCharacters(r.Context(), u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取角色")
		return
	}
	limit, err := effectiveCharacterLimit(r.Context(), a.s.DB, a.s.Bind, u.ID)
	if err != nil {
		failure(w, 503, "暂时无法读取站点设置")
		return
	}
	respond(w, 200, map[string]any{"characters": out, "characterLimit": limit})
}
