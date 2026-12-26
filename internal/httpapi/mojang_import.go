package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/textureimport"
)

const (
	defaultMojangProfileByNameURL = "https://api.mojang.com/users/profiles/minecraft/"
	defaultMojangSessionURL       = "https://sessionserver.mojang.com/session/minecraft/profile/"
	maxMojangTextureBytes         = 2 << 20
)

type mojangImportEndpoints struct {
	profileByName  string
	sessionProfile string
	textureHost    string
}

type mojangLookupData struct {
	UUID       string
	Name       string
	HasSkin    bool
	SkinModel  string
	SkinBytes  []byte
	HasCape    bool
	CapeBytes  []byte
}

type mojangApplyResult struct {
	Requested   bool   `json:"requested"`
	Applied     bool   `json:"applied"`
	CharacterID string `json:"characterId"`
	Reason      string `json:"reason"`
}

var (
	errMojangNotFound = errors.New("未找到该正版玩家")
	errMojangUpstream = errors.New("暂时无法连接 Mojang 服务，请稍后重试")
)

func (a *Server) registerMojangImport() {
	a.mux.HandleFunc("GET /api/mojang/lookup", a.lookupMojangPlayer)
	a.mux.HandleFunc("POST /api/mojang/import", a.importMojangPlayerTextures)
}

func (a *Server) effectiveMojangEndpoints() mojangImportEndpoints {
	ep := a.mojangEndpoints
	if ep.profileByName == "" {
		ep.profileByName = defaultMojangProfileByNameURL
	}
	if ep.sessionProfile == "" {
		ep.sessionProfile = defaultMojangSessionURL
	}
	if ep.textureHost == "" {
		ep.textureHost = "textures.minecraft.net"
	}
	return ep
}

func (a *Server) mojangHTTPClient() *http.Client {
	if a.mojangClient != nil {
		return a.mojangClient
	}
	return newSafeExtensionClient(10 * time.Second)
}

func (a *Server) allowedMojangTextureURL(raw string, ep mojangImportEndpoints) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	allowedHost := strings.ToLower(ep.textureHost)
	if allowedHost == "textures.minecraft.net" {
		if host != "textures.minecraft.net" || !strings.HasPrefix(u.Path, "/texture/") {
			return "", false
		}
		if u.Scheme == "http" {
			u.Scheme = "https"
		}
		if u.Scheme != "https" {
			return "", false
		}
		return u.String(), true
	}
	// Custom endpoint override (used by local tests).
	if host == allowedHost && (u.Scheme == "https" || (u.Scheme == "http" && loopbackOriginHost(host))) {
		return u.String(), true
	}
	return "", false
}

func (a *Server) fetchMojangJSON(ctx context.Context, rawURL string, target any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, errMojangUpstream
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.mojangHTTPClient().Do(req)
	if err != nil {
		return 0, errMojangUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return resp.StatusCode, errMojangNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, errMojangUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return resp.StatusCode, errMojangUpstream
	}
	if err := json.Unmarshal(body, target); err != nil {
		return resp.StatusCode, errMojangUpstream
	}
	return resp.StatusCode, nil
}

func (a *Server) fetchMojangPNG(ctx context.Context, rawURL string, ep mojangImportEndpoints) ([]byte, error) {
	safeURL, ok := a.allowedMojangTextureURL(rawURL, ep)
	if !ok {
		return nil, errMojangUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, safeURL, nil)
	if err != nil {
		return nil, errMojangUpstream
	}
	resp, err := a.mojangHTTPClient().Do(req)
	if err != nil {
		return nil, errMojangUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errMojangUpstream
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMojangTextureBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxMojangTextureBytes {
		return nil, errMojangUpstream
	}
	decoded, _, err := textureimport.DecodePNG(bytes.NewReader(raw))
	if err != nil {
		return nil, errMojangUpstream
	}
	return decoded, nil
}

func (a *Server) fetchMojangPlayerTextures(ctx context.Context, username string) (mojangLookupData, error) {
	ep := a.effectiveMojangEndpoints()
	var profile struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	lookupURL := strings.TrimRight(ep.profileByName, "/") + "/" + url.PathEscape(username)
	if _, err := a.fetchMojangJSON(ctx, lookupURL, &profile); err != nil {
		return mojangLookupData{}, err
	}
	if !isHexID(profile.ID, 32) {
		return mojangLookupData{}, errMojangUpstream
	}
	var session struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Properties []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"properties"`
	}
	sessionURL := strings.TrimRight(ep.sessionProfile, "/") + "/" + strings.ToLower(profile.ID)
	if _, err := a.fetchMojangJSON(ctx, sessionURL, &session); err != nil {
		return mojangLookupData{}, err
	}
	canonicalName := strings.TrimSpace(session.Name)
	if canonicalName == "" {
		canonicalName = strings.TrimSpace(profile.Name)
	}
	out := mojangLookupData{
		UUID:      strings.ToLower(profile.ID),
		Name:      canonicalName,
		SkinModel: "default",
	}
	var texProp string
	for _, prop := range session.Properties {
		if prop.Name == "textures" {
			texProp = prop.Value
			break
		}
	}
	if texProp == "" {
		return out, nil
	}
	rawProp, err := base64.StdEncoding.DecodeString(texProp)
	if err != nil || len(rawProp) > 128<<10 {
		return mojangLookupData{}, errMojangUpstream
	}
	var payload struct {
		Textures struct {
			Skin *struct {
				URL      string `json:"url"`
				Metadata struct {
					Model string `json:"model"`
				} `json:"metadata"`
			} `json:"SKIN"`
			Cape *struct {
				URL string `json:"url"`
			} `json:"CAPE"`
		} `json:"textures"`
	}
	if err := json.Unmarshal(rawProp, &payload); err != nil {
		return mojangLookupData{}, errMojangUpstream
	}
	if payload.Textures.Skin != nil && strings.TrimSpace(payload.Textures.Skin.URL) != "" {
		data, err := a.fetchMojangPNG(ctx, payload.Textures.Skin.URL, ep)
		if err != nil {
			return mojangLookupData{}, err
		}
		out.HasSkin = true
		out.SkinBytes = data
		if strings.EqualFold(payload.Textures.Skin.Metadata.Model, "slim") {
			out.SkinModel = "slim"
		}
	}
	if payload.Textures.Cape != nil && strings.TrimSpace(payload.Textures.Cape.URL) != "" {
		data, err := a.fetchMojangPNG(ctx, payload.Textures.Cape.URL, ep)
		if err != nil {
			return mojangLookupData{}, err
		}
		out.HasCape = true
		out.CapeBytes = data
	}
	return out, nil
}

func (a *Server) lookupMojangPlayer(w http.ResponseWriter, r *http.Request) {
	u, _, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.mojangLookupLimit.allowKey(strconv.FormatInt(u.ID, 10)) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "查询过于频繁，请稍后重试")
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if !characterNamePattern.MatchString(name) {
		failure(w, 400, "请输入有效的 3–16 位 Minecraft 玩家名")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	data, err := a.fetchMojangPlayerTextures(ctx, name)
	if errors.Is(err, errMojangNotFound) {
		failure(w, 404, "未找到该正版玩家")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法查询该正版玩家的材质，请稍后重试")
		return
	}
	resp := map[string]any{
		"uuid":      data.UUID,
		"name":      data.Name,
		"hasSkin":   data.HasSkin,
		"skinModel": data.SkinModel,
		"hasCape":   data.HasCape,
	}
	if data.HasSkin {
		resp["skinBase64"] = base64.StdEncoding.EncodeToString(data.SkinBytes)
	}
	if data.HasCape {
		resp["capeBase64"] = base64.StdEncoding.EncodeToString(data.CapeBytes)
	}
	respond(w, 200, resp)
}

func (a *Server) importMojangPlayerTextures(w http.ResponseWriter, r *http.Request) {
	if !a.uploadIPLimit.allow(r) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "上传请求过于频繁，请一分钟后重试")
		return
	}
	u, token, err := a.current(r)
	if err != nil {
		sessionError(w, err)
		return
	}
	if !a.uploadAccountLimit.allowKey(strconv.FormatInt(u.ID, 10)) {
		w.Header().Set("Retry-After", "60")
		failure(w, 429, "上传请求过于频繁，请一分钟后重试")
		return
	}
	if !a.validWriteRequest(w, r, token) {
		return
	}
	var body struct {
		Username         string `json:"username"`
		ImportSkin       bool   `json:"importSkin"`
		ImportCape       bool   `json:"importCape"`
		SkinName         string `json:"skinName"`
		CapeName         string `json:"capeName"`
		IsPublic         bool   `json:"isPublic"`
		ApplyCharacterID any    `json:"applyCharacterId"`
		ExpectedCost     *int64 `json:"expectedCost"`
	}
	if !decode(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	if !characterNamePattern.MatchString(username) {
		failure(w, 400, "请输入有效的 3–16 位 Minecraft 玩家名")
		return
	}
	if !body.ImportSkin && !body.ImportCape {
		failure(w, 400, "请至少选择导入皮肤或披风")
		return
	}
	skinName := strings.TrimSpace(body.SkinName)
	capeName := strings.TrimSpace(body.CapeName)
	if body.ImportSkin && utf8.RuneCountInString(skinName) > 255 {
		failure(w, 400, "材质名称不能超过 255 个字符")
		return
	}
	if body.ImportCape && utf8.RuneCountInString(capeName) > 255 {
		failure(w, 400, "材质名称不能超过 255 个字符")
		return
	}
	if body.ExpectedCost != nil && (*body.ExpectedCost < 0 || *body.ExpectedCost > 1_000_000_000) {
		failure(w, 400, "费用确认值无效")
		return
	}
	var applyCharID int64
	if body.ApplyCharacterID != nil {
		parsed, ok := parseOptionalPositiveID(body.ApplyCharacterID)
		if !ok {
			failure(w, 400, "角色编号无效")
			return
		}
		applyCharID = parsed
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	data, err := a.fetchMojangPlayerTextures(ctx, username)
	if errors.Is(err, errMojangNotFound) {
		failure(w, 404, "未找到该正版玩家")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取该正版玩家的材质，请稍后重试")
		return
	}
	if body.ImportSkin && !data.HasSkin {
		failure(w, 404, "该正版玩家未设置自定义皮肤")
		return
	}
	if body.ImportCape && !data.HasCape {
		failure(w, 404, "该正版玩家当前未装备披风")
		return
	}
	select {
	case a.uploads <- struct{}{}:
		defer func() { <-a.uploads }()
	default:
		failure(w, 429, "正在处理其他上传，请稍后重试")
		return
	}

	inputs := make([]textureUploadInput, 0, 2)
	skinIdx, capeIdx := -1, -1
	if body.ImportSkin {
		name := skinName
		if name == "" {
			name = data.Name + " 皮肤"
		}
		if utf8.RuneCountInString(name) > 255 {
			failure(w, 400, "材质名称不能超过 255 个字符")
			return
		}
		skinIdx = len(inputs)
		inputs = append(inputs, textureUploadInput{
			Kind:         "skin",
			Model:        data.SkinModel,
			Name:         name,
			Description:  "从正版玩家 " + data.Name + " 导入",
			IsPublic:     body.IsPublic,
			ExpectedCost: body.ExpectedCost,
			RawFile:      data.SkinBytes,
		})
	}
	if body.ImportCape {
		name := capeName
		if name == "" {
			name = data.Name + " 披风"
		}
		if utf8.RuneCountInString(name) > 255 {
			failure(w, 400, "材质名称不能超过 255 个字符")
			return
		}
		capeIdx = len(inputs)
		inputs = append(inputs, textureUploadInput{
			Kind:         "cape",
			Model:        "default",
			Name:         name,
			Description:  "从正版玩家 " + data.Name + " 导入",
			IsPublic:     body.IsPublic,
			ExpectedCost: body.ExpectedCost,
			RawFile:      data.CapeBytes,
		})
	}

	records, status, errInfo := a.createTextureRecordsBatchInternal(r, u.ID, token, inputs)
	if status != 0 {
		writeTextureUploadError(w, status, errInfo)
		return
	}
	var importedSkin, importedCape *textureRecord
	if skinIdx >= 0 {
		rec := records[skinIdx]
		importedSkin = &rec
	}
	if capeIdx >= 0 {
		rec := records[capeIdx]
		importedCape = &rec
	}

	var appliedCharID int64
	application := mojangApplyResult{
		Requested:   applyCharID > 0,
		Applied:     false,
		CharacterID: "",
		Reason:      "not_requested",
	}
	if applyCharID > 0 {
		application.CharacterID = strconv.FormatInt(applyCharID, 10)
		canApplySkin := importedSkin != nil && importedSkin.ReviewState == "approved"
		canApplyCape := importedCape != nil && importedCape.ReviewState == "approved"
		tx, err := a.s.DB.BeginTx(r.Context(), nil)
		if err != nil {
			slog.Error("mojang import auto-apply begin tx failed", "userId", u.ID, "characterId", applyCharID, "err", err)
			application.Reason = "error"
		} else {
			defer tx.Rollback()
			var existingID int64
			err = tx.QueryRowContext(r.Context(), a.s.Bind("SELECT id FROM characters WHERE id=? AND user_id=? FOR UPDATE"), applyCharID, u.ID).Scan(&existingID)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				application.Reason = "character_not_found"
			case err != nil:
				slog.Error("mojang import auto-apply lookup character failed", "userId", u.ID, "characterId", applyCharID, "err", err)
				application.Reason = "error"
			case !canApplySkin && !canApplyCape:
				application.Reason = "review_pending"
			default:
				if canApplySkin {
					_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE characters SET skin_hash=?,model=? WHERE id=? AND user_id=?"), importedSkin.FileHash, importedSkin.Model, applyCharID, u.ID)
				}
				if err == nil && canApplyCape {
					_, err = tx.ExecContext(r.Context(), a.s.Bind("UPDATE characters SET cape_hash=? WHERE id=? AND user_id=?"), importedCape.FileHash, applyCharID, u.ID)
				}
				if err != nil {
					slog.Error("mojang import auto-apply update character failed", "userId", u.ID, "characterId", applyCharID, "err", err)
					application.Reason = "error"
				} else if err = tx.Commit(); err != nil {
					slog.Error("mojang import auto-apply commit failed", "userId", u.ID, "characterId", applyCharID, "err", err)
					application.Reason = "error"
				} else {
					appliedCharID = applyCharID
					application.Applied = true
					application.Reason = "applied"
				}
			}
		}
	}

	respond(w, 201, map[string]any{
		"importedSkin":       importedSkin,
		"importedCape":       importedCape,
		"appliedCharacterId": strconv.FormatInt(appliedCharID, 10),
		"application":        application,
	})
}

func parseOptionalPositiveID(v any) (int64, bool) {
	switch val := v.(type) {
	case nil:
		return 0, true
	case float64:
		if val == 0 {
			return 0, true
		}
		n := int64(val)
		return n, n > 0 && float64(n) == val
	case string:
		s := strings.TrimSpace(val)
		if s == "" || s == "0" {
			return 0, true
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n > 0
	default:
		return 0, false
	}
}
