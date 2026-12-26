package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/WishingSkin/WishingSkin/internal/runtimeplugin"
	"github.com/WishingSkin/WishingSkin/internal/store"
)

const (
	maxThemePackZipBytes      = 16 << 20
	maxThemePackEntries       = 32
	maxThemePackManifestBytes = 256 << 10
	maxThemePackSceneBytes    = 2 << 20
	maxThemePackScenePixels   = 8_300_000
	maxThemePackParticleBytes = 64 << 10
	maxCustomThemePacks       = 32
)

var (
	themePackIDPattern     = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)
	themePackVerPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
	themeParticleKeyRegexp = regexp.MustCompile(`^[a-z0-9_]{1,48}$`)
)

type ThemePackParticles struct {
	Motion   string `json:"motion"`
	Count    int    `json:"count"`
	SizePx   int    `json:"sizePx"`
	AssetKey string `json:"assetKey,omitempty"`
}

type ThemePackParticleSet struct {
	Light *ThemePackParticles `json:"light,omitempty"`
	Dark  *ThemePackParticles `json:"dark,omitempty"`
}

type ThemePackManifest struct {
	SchemaVersion  int                  `json:"schemaVersion"`
	ID             string               `json:"id"`
	Version        string               `json:"version"`
	NameZh         string               `json:"nameZh"`
	NameEn         string               `json:"nameEn"`
	DescriptionZh  string               `json:"descriptionZh,omitempty"`
	DescriptionEn  string               `json:"descriptionEn,omitempty"`
	Author         string               `json:"author,omitempty"`
	DarkOnly       bool                 `json:"darkOnly,omitempty"`
	Swatches       [4]string            `json:"swatches"`
	LightTokens    map[string]string    `json:"lightTokens,omitempty"`
	DarkTokens     map[string]string    `json:"darkTokens,omitempty"`
	SurfaceEffect  string               `json:"surfaceEffect,omitempty"`
	SurfaceOpacity int                  `json:"surfaceOpacity,omitempty"`
	SurfaceBlur    int                  `json:"surfaceBlur,omitempty"`
	FontPreset     string               `json:"fontPreset,omitempty"`
	LayoutPreset   string               `json:"layoutPreset,omitempty"`
	LightScene     string               `json:"lightScene,omitempty"`
	DarkScene      string               `json:"darkScene,omitempty"`
	Particles      ThemePackParticleSet `json:"particles,omitempty"`
	ParticleAssets map[string]string    `json:"particleAssets,omitempty"`
}

type parsedThemePackAsset struct {
	Key         string
	ContentType string
	DataBase64  string
}

type publicThemePackView struct {
	ID                string               `json:"id"`
	Version           string               `json:"version"`
	NameZh            string               `json:"nameZh"`
	NameEn            string               `json:"nameEn"`
	DescriptionZh     string               `json:"descriptionZh,omitempty"`
	DescriptionEn     string               `json:"descriptionEn,omitempty"`
	Author            string               `json:"author,omitempty"`
	DarkOnly          bool                 `json:"darkOnly,omitempty"`
	Swatches          [4]string            `json:"swatches"`
	LightTokens       map[string]string    `json:"lightTokens,omitempty"`
	DarkTokens        map[string]string    `json:"darkTokens,omitempty"`
	SurfaceEffect     string               `json:"surfaceEffect,omitempty"`
	SurfaceOpacity    int                  `json:"surfaceOpacity,omitempty"`
	SurfaceBlur       int                  `json:"surfaceBlur,omitempty"`
	FontPreset        string               `json:"fontPreset,omitempty"`
	LayoutPreset      string               `json:"layoutPreset,omitempty"`
	Particles         ThemePackParticleSet `json:"particles,omitempty"`
	LightSceneURL     string               `json:"lightSceneUrl,omitempty"`
	DarkSceneURL      string               `json:"darkSceneUrl,omitempty"`
	ParticleAssetURLs map[string]string    `json:"particleAssetUrls,omitempty"`
	AssetsVersion     string               `json:"assetsVersion"`
	SourcePluginID    string               `json:"sourcePluginId,omitempty"`
	UpdatedAt         int64                `json:"updatedAt"`
}

func validSafeZipPath(name string) bool {
	return name != "" && name != "." && path.Clean(name) == name && !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && !strings.Contains(name, ":") && !strings.ContainsRune(name, '\\') && strings.IndexFunc(name, func(r rune) bool { return r < 32 }) < 0
}

func validThemeText(s string, minRunes, maxRunes int, allowNewline bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	n := utf8.RuneCountInString(s)
	if n < minRunes || n > maxRunes {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && (!allowNewline || (r != '\n' && r != '\t')) {
			return false
		}
	}
	return true
}

func validateThemePackTokens(tokens map[string]string) error {
	for k, v := range tokens {
		if !appearanceTokens[k] {
			return fmt.Errorf("不支持的主题颜色项：%s", k)
		}
		if v != "" && !appearanceColor.MatchString(v) {
			return fmt.Errorf("主题颜色值须为 #RRGGBB：%s", k)
		}
	}
	return nil
}

func validateThemeParticles(p *ThemePackParticles, assets map[string]string) error {
	if p == nil {
		return nil
	}
	if p.Motion != "fall" && p.Motion != "rise" && p.Motion != "float" {
		return errors.New("粒子运动类型无效")
	}
	if p.Count < 1 || p.Count > 12 {
		return errors.New("粒子数量须在 1–12 之间")
	}
	if p.SizePx < 8 || p.SizePx > 28 {
		return errors.New("粒子大小须在 8–28 px 之间")
	}
	if p.AssetKey != "" {
		if _, ok := assets[p.AssetKey]; !ok {
			return fmt.Errorf("粒子引用的贴图键不存在：%s", p.AssetKey)
		}
	}
	return nil
}

func reencodeThemeSceneImage(raw []byte) (string, []byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg") {
		return "", nil, errors.New("场景壁纸仅支持有效的 PNG 或 JPEG 图片")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 3840 || cfg.Height > 2160 || int64(cfg.Width)*int64(cfg.Height) > maxThemePackScenePixels {
		return "", nil, errors.New("场景壁纸尺寸超出上限（最大 3840×2160）")
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", nil, errors.New("场景壁纸解码失败")
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	maxSide := max(w, h)
	dstImg := src
	if maxSide > 1920 {
		nw := max(1, w*1920/maxSide)
		nh := max(1, h*1920/maxSide)
		scaled := image.NewNRGBA(image.Rect(0, 0, nw, nh))
		for y := 0; y < nh; y++ {
			for x := 0; x < nw; x++ {
				scaled.Set(x, y, src.At(bounds.Min.X+x*w/nw, bounds.Min.Y+y*h/nh))
			}
		}
		dstImg = scaled
	}
	var out bytes.Buffer
	contentType := "image/jpeg"
	if err := jpeg.Encode(&out, dstImg, &jpeg.Options{Quality: 86}); err != nil {
		return "", nil, errors.New("场景壁纸重编码失败")
	}
	if out.Len() > maxThemePackSceneBytes {
		return "", nil, errors.New("场景壁纸重编码后超过 2 MiB")
	}
	return contentType, out.Bytes(), nil
}

func reencodeThemeParticlePNG(raw []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "png" {
		return nil, errors.New("粒子贴图仅支持 PNG 格式")
	}
	if cfg.Width < 4 || cfg.Height < 4 || cfg.Width > 64 || cfg.Height > 64 {
		return nil, errors.New("粒子贴图尺寸须在 4×4 至 64×64 像素之间")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("粒子贴图解码失败")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, errors.New("粒子贴图重编码失败")
	}
	if out.Len() > maxThemePackParticleBytes {
		return nil, errors.New("粒子贴图超过 64 KiB")
	}
	return out.Bytes(), nil
}

func parseThemePackArchive(zipBytes []byte) (ThemePackManifest, []parsedThemePackAsset, string, error) {
	var manifest ThemePackManifest
	if len(zipBytes) == 0 || len(zipBytes) > maxThemePackZipBytes {
		return manifest, nil, "", errors.New("主题包大小须在 1 字节至 16 MiB 之间")
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return manifest, nil, "", errors.New("主题包不是有效的 ZIP 文件")
	}
	if len(zr.File) > maxThemePackEntries {
		return manifest, nil, "", errors.New("主题包内文件数量超过上限（最多 32 项）")
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !validSafeZipPath(name) || f.Mode()&0o170000 == 0o120000 {
			return manifest, nil, "", errors.New("主题包内包含不安全的文件路径或符号链接")
		}
		if _, dup := files[name]; dup {
			return manifest, nil, "", errors.New("主题包内存在重复文件路径")
		}
		if f.FileInfo().IsDir() {
			continue
		}
		files[f.Name] = f
	}
	manifestFile, ok := files["theme.json"]
	if !ok {
		return manifest, nil, "", errors.New("主题包缺少 theme.json 清单")
	}
	if manifestFile.UncompressedSize64 > maxThemePackManifestBytes {
		return manifest, nil, "", errors.New("theme.json 体积超过 256 KiB")
	}
	rc, err := manifestFile.Open()
	if err != nil {
		return manifest, nil, "", errors.New("无法读取 theme.json")
	}
	rawManifest, readErr := io.ReadAll(io.LimitReader(rc, maxThemePackManifestBytes+1))
	rc.Close()
	if readErr != nil || len(rawManifest) > maxThemePackManifestBytes {
		return manifest, nil, "", errors.New("无法读取 theme.json")
	}
	dec := json.NewDecoder(bytes.NewReader(rawManifest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		return manifest, nil, "", fmt.Errorf("theme.json 格式无效：%w", err)
	}
	if manifest.SchemaVersion != 1 {
		return manifest, nil, "", errors.New("不支持的主题包清单版本（仅支持 schemaVersion: 1）")
	}
	if !themePackIDPattern.MatchString(manifest.ID) || len(manifest.ID) < 3 || len(manifest.ID) > 64 {
		return manifest, nil, "", errors.New("主题 ID 须为 3–64 位小写字母、数字、点、下划线或短横线")
	}
	if slices.Contains(runtimeplugin.BuiltInThemeIDs, manifest.ID) {
		return manifest, nil, "", errors.New("主题 ID 不能与内置主题重名")
	}
	if !themePackVerPattern.MatchString(manifest.Version) || len(manifest.Version) > 32 {
		return manifest, nil, "", errors.New("主题版本号无效")
	}
	manifest.NameZh = strings.TrimSpace(manifest.NameZh)
	manifest.NameEn = strings.TrimSpace(manifest.NameEn)
	if !validThemeText(manifest.NameZh, 1, 120, false) || !validThemeText(manifest.NameEn, 1, 120, false) {
		return manifest, nil, "", errors.New("主题中英文名称须为 1–120 个字符")
	}
	if manifest.DescriptionZh != "" && !validThemeText(manifest.DescriptionZh, 1, 256, true) {
		return manifest, nil, "", errors.New("主题中文描述无效")
	}
	if manifest.DescriptionEn != "" && !validThemeText(manifest.DescriptionEn, 1, 256, true) {
		return manifest, nil, "", errors.New("主题英文描述无效")
	}
	if manifest.Author != "" && !validThemeText(manifest.Author, 1, 80, false) {
		return manifest, nil, "", errors.New("主题作者名称无效")
	}
	for i, sw := range manifest.Swatches {
		if !appearanceColor.MatchString(sw) {
			return manifest, nil, "", fmt.Errorf("预览色板第 %d 项须为 #RRGGBB", i+1)
		}
	}
	if err := validateThemePackTokens(manifest.LightTokens); err != nil {
		return manifest, nil, "", err
	}
	if err := validateThemePackTokens(manifest.DarkTokens); err != nil {
		return manifest, nil, "", err
	}
	if manifest.SurfaceEffect != "" && manifest.SurfaceEffect != "solid" && manifest.SurfaceEffect != "translucent" && manifest.SurfaceEffect != "glass" {
		return manifest, nil, "", errors.New("面板效果预设无效")
	}
	if manifest.SurfaceOpacity != 0 && (manifest.SurfaceOpacity < 35 || manifest.SurfaceOpacity > 98) {
		return manifest, nil, "", errors.New("面板不透明度须在 35–98 之间")
	}
	if manifest.SurfaceBlur != 0 && (manifest.SurfaceBlur < 4 || manifest.SurfaceBlur > 36) {
		return manifest, nil, "", errors.New("毛玻璃模糊度须在 4–36 之间")
	}
	if manifest.FontPreset != "" && manifest.FontPreset != "system" && manifest.FontPreset != "monocraft" && manifest.FontPreset != "fusion_pixel" && manifest.FontPreset != "ark_pixel" {
		return manifest, nil, "", errors.New("字体预设无效")
	}
	if manifest.LayoutPreset != "" && !validLayoutPreset(manifest.LayoutPreset) {
		return manifest, nil, "", errors.New("布局预设无效")
	}
	if len(manifest.ParticleAssets) > 8 {
		return manifest, nil, "", errors.New("自定义粒子贴图最多 8 张")
	}
	for k := range manifest.ParticleAssets {
		if !themeParticleKeyRegexp.MatchString(k) {
			return manifest, nil, "", fmt.Errorf("粒子贴图键无效：%s", k)
		}
	}
	if err := validateThemeParticles(manifest.Particles.Light, manifest.ParticleAssets); err != nil {
		return manifest, nil, "", err
	}
	if err := validateThemeParticles(manifest.Particles.Dark, manifest.ParticleAssets); err != nil {
		return manifest, nil, "", err
	}

	readZipEntry := func(entryPath string, limit int64) ([]byte, error) {
		if !validSafeZipPath(entryPath) {
			return nil, fmt.Errorf("非法资源路径：%s", entryPath)
		}
		zf, exists := files[entryPath]
		if !exists {
			return nil, fmt.Errorf("主题包缺少引用文件：%s", entryPath)
		}
		if zf.UncompressedSize64 > uint64(limit) {
			return nil, fmt.Errorf("资源文件超过体积上限：%s", entryPath)
		}
		r, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("无法读取资源文件：%s", entryPath)
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil || int64(len(b)) > limit {
			return nil, fmt.Errorf("资源文件读取失败或超出上限：%s", entryPath)
		}
		return b, nil
	}

	var assets []parsedThemePackAsset
	for _, scene := range []struct {
		key  string
		path string
	}{
		{"scene_light", strings.TrimSpace(manifest.LightScene)},
		{"scene_dark", strings.TrimSpace(manifest.DarkScene)},
	} {
		if scene.path == "" {
			continue
		}
		raw, err := readZipEntry(scene.path, 6<<20)
		if err != nil {
			return manifest, nil, "", err
		}
		ct, encoded, err := reencodeThemeSceneImage(raw)
		if err != nil {
			return manifest, nil, "", err
		}
		assets = append(assets, parsedThemePackAsset{
			Key:         scene.key,
			ContentType: ct,
			DataBase64:  base64.StdEncoding.EncodeToString(encoded),
		})
	}
	pKeys := make([]string, 0, len(manifest.ParticleAssets))
	for k := range manifest.ParticleAssets {
		pKeys = append(pKeys, k)
	}
	sort.Strings(pKeys)
	for _, k := range pKeys {
		raw, err := readZipEntry(strings.TrimSpace(manifest.ParticleAssets[k]), maxThemePackParticleBytes)
		if err != nil {
			return manifest, nil, "", err
		}
		encoded, err := reencodeThemeParticlePNG(raw)
		if err != nil {
			return manifest, nil, "", err
		}
		assets = append(assets, parsedThemePackAsset{
			Key:         "particle_" + k,
			ContentType: "image/png",
			DataBase64:  base64.StdEncoding.EncodeToString(encoded),
		})
	}

	h := sha256.New()
	canonManifest, _ := json.Marshal(manifest)
	h.Write(canonManifest)
	for _, as := range assets {
		h.Write([]byte("\x00" + as.Key + "\x00" + as.ContentType + "\x00" + as.DataBase64))
	}
	assetsVer := hex.EncodeToString(h.Sum(nil))[:16]
	return manifest, assets, assetsVer, nil
}

func toPublicThemePackView(manifest ThemePackManifest, assetsVersion, sourcePluginID string, updatedAt int64, assetKeys []string) publicThemePackView {
	view := publicThemePackView{
		ID:             manifest.ID,
		Version:        manifest.Version,
		NameZh:         manifest.NameZh,
		NameEn:         manifest.NameEn,
		DescriptionZh:  manifest.DescriptionZh,
		DescriptionEn:  manifest.DescriptionEn,
		Author:         manifest.Author,
		DarkOnly:       manifest.DarkOnly,
		Swatches:       manifest.Swatches,
		LightTokens:    manifest.LightTokens,
		DarkTokens:     manifest.DarkTokens,
		SurfaceEffect:  manifest.SurfaceEffect,
		SurfaceOpacity: manifest.SurfaceOpacity,
		SurfaceBlur:    manifest.SurfaceBlur,
		FontPreset:     manifest.FontPreset,
		LayoutPreset:   manifest.LayoutPreset,
		Particles:      manifest.Particles,
		AssetsVersion:  assetsVersion,
		SourcePluginID: sourcePluginID,
		UpdatedAt:      updatedAt,
	}
	for _, k := range assetKeys {
		urlPath := "/api/theme-packs/" + manifest.ID + "/assets/" + assetsVersion + "/" + k
		switch {
		case k == "scene_light":
			view.LightSceneURL = urlPath
		case k == "scene_dark":
			view.DarkSceneURL = urlPath
		case strings.HasPrefix(k, "particle_"):
			if view.ParticleAssetURLs == nil {
				view.ParticleAssetURLs = map[string]string{}
			}
			view.ParticleAssetURLs[strings.TrimPrefix(k, "particle_")] = urlPath
		}
	}
	return view
}

func (a *Server) hasCustomThemePack(ctx context.Context, q settingReader, packID string) (bool, error) {
	if !themePackIDPattern.MatchString(packID) {
		return false, nil
	}
	var exists int
	err := q.QueryRowContext(ctx, a.s.Bind("SELECT 1 FROM custom_theme_packs WHERE pack_id=?"), packID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (a *Server) removeThemePacksAndResetAppearanceTx(ctx context.Context, tx *sql.Tx, packIDs []string) error {
	if len(packIDs) == 0 {
		return nil
	}
	var rawApp string
	err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE setting_key='site_appearance' FOR UPDATE").Scan(&rawApp)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var currentApp appearance
		if err := json.Unmarshal([]byte(rawApp), &currentApp); err != nil {
			return err
		}
		if slices.Contains(packIDs, currentApp.ThemePack) {
			currentApp.ThemePack = "default"
			if err := a.putSetting(ctx, tx, "site_appearance", currentApp); err != nil {
				return err
			}
		}
	}
	ph := strings.Repeat("?,", len(packIDs)-1) + "?"
	args := make([]any, len(packIDs))
	for i, id := range packIDs {
		args[i] = id
	}
	_, err = tx.ExecContext(ctx, a.s.Bind("DELETE FROM custom_theme_packs WHERE pack_id IN ("+ph+")"), args...)
	return err
}

func (a *Server) upsertThemePackTx(ctx context.Context, tx *sql.Tx, manifest ThemePackManifest, assets []parsedThemePackAsset, assetsVersion, sourcePluginID string) error {
	var existingOwner string
	err := tx.QueryRowContext(ctx, a.s.Bind("SELECT source_plugin_id FROM custom_theme_packs WHERE pack_id=? FOR UPDATE"), manifest.ID).Scan(&existingOwner)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if exists && existingOwner != sourcePluginID {
		return errors.New("主题 ID 已被其他来源占用")
	}
	if !exists {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM custom_theme_packs").Scan(&count); err != nil {
			return err
		}
		if count >= maxCustomThemePacks {
			return errors.New("自定义主题包数量已达上限（32 个）")
		}
	}
	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	if exists {
		_, err = tx.ExecContext(ctx, a.s.Bind("UPDATE custom_theme_packs SET version=?,name_zh=?,name_en=?,dark_only=?,manifest_json=?,assets_version=?,source_plugin_id=?,updated_at=? WHERE pack_id=?"),
			manifest.Version, manifest.NameZh, manifest.NameEn, manifest.DarkOnly, string(rawManifest), assetsVersion, sourcePluginID, now, manifest.ID)
	} else {
		_, err = tx.ExecContext(ctx, a.s.Bind("INSERT INTO custom_theme_packs(pack_id,version,name_zh,name_en,dark_only,manifest_json,assets_version,source_plugin_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)"),
			manifest.ID, manifest.Version, manifest.NameZh, manifest.NameEn, manifest.DarkOnly, string(rawManifest), assetsVersion, sourcePluginID, now, now)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, a.s.Bind("DELETE FROM custom_theme_pack_assets WHERE pack_id=?"), manifest.ID); err != nil {
		return err
	}
	for _, as := range assets {
		if _, err := tx.ExecContext(ctx, a.s.Bind("INSERT INTO custom_theme_pack_assets(pack_id,asset_key,content_type,data_base64) VALUES(?,?,?,?)"),
			manifest.ID, as.Key, as.ContentType, as.DataBase64); err != nil {
			return err
		}
	}
	return nil
}

func (a *Server) listPublicThemePacks(ctx context.Context) ([]publicThemePackView, error) {
	rows, err := a.s.DB.QueryContext(ctx, "SELECT pack_id,version,manifest_json,assets_version,source_plugin_id,updated_at FROM custom_theme_packs ORDER BY pack_id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type rowItem struct {
		id, ver, raw, assetsVer, srcPlugin string
		updatedAt                          int64
	}
	var list []rowItem
	for rows.Next() {
		var it rowItem
		if err := rows.Scan(&it.id, &it.ver, &it.raw, &it.assetsVer, &it.srcPlugin, &it.updatedAt); err != nil {
			return nil, err
		}
		list = append(list, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out := make([]publicThemePackView, 0, len(list))
	if len(list) == 0 {
		return out, nil
	}
	assetKeysByPack := map[string][]string{}
	aRows, err := a.s.DB.QueryContext(ctx, "SELECT pack_id,asset_key FROM custom_theme_pack_assets ORDER BY pack_id,asset_key")
	if err != nil {
		return nil, err
	}
	defer aRows.Close()
	for aRows.Next() {
		var pid, k string
		if err := aRows.Scan(&pid, &k); err != nil {
			return nil, err
		}
		assetKeysByPack[pid] = append(assetKeysByPack[pid], k)
	}
	if err := aRows.Err(); err != nil {
		return nil, err
	}
	for _, it := range list {
		var manifest ThemePackManifest
		if err := json.Unmarshal([]byte(it.raw), &manifest); err != nil {
			continue
		}
		out = append(out, toPublicThemePackView(manifest, it.assetsVer, it.srcPlugin, it.updatedAt, assetKeysByPack[it.id]))
	}
	return out, nil
}

func buildExportThemePackZip(app appearance, id, nameZh, nameEn string) ([]byte, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = "custom.exported-theme"
	}
	if !themePackIDPattern.MatchString(id) || len(id) < 3 || len(id) > 64 || slices.Contains(runtimeplugin.BuiltInThemeIDs, id) {
		return nil, errors.New("导出主题 ID 无效或与内置主题重名")
	}
	nameZh = strings.TrimSpace(nameZh)
	nameEn = strings.TrimSpace(nameEn)
	if nameZh == "" {
		nameZh = "导出的自定义主题"
	}
	if nameEn == "" {
		nameEn = "Exported Custom Theme"
	}
	if !validThemeText(nameZh, 1, 120, false) || !validThemeText(nameEn, 1, 120, false) {
		return nil, errors.New("主题中英文名称须为 1–120 个字符且不能包含控制字符")
	}
	pickColor := func(m map[string]string, key, fallback string) string {
		if m != nil && appearanceColor.MatchString(m[key]) {
			return m[key]
		}
		return fallback
	}
	font := app.FontPreset
	if font == "custom" || font == "" {
		font = "system"
	}
	layout := app.LayoutPreset
	if !validLayoutPreset(layout) {
		layout = "default"
	}
	surfaceEffect := app.SurfaceEffect
	if surfaceEffect != "" && surfaceEffect != "solid" && surfaceEffect != "translucent" && surfaceEffect != "glass" {
		surfaceEffect = ""
	}
	surfaceOpacity := app.SurfaceOpacity
	if surfaceOpacity != 0 && (surfaceOpacity < 35 || surfaceOpacity > 98) {
		surfaceOpacity = 0
	}
	surfaceBlur := app.SurfaceBlur
	if surfaceBlur != 0 && (surfaceBlur < 4 || surfaceBlur > 36) {
		surfaceBlur = 0
	}
	manifest := ThemePackManifest{
		SchemaVersion: 1,
		ID:            id,
		Version:       "1.0.0",
		NameZh:        nameZh,
		NameEn:        nameEn,
		DarkOnly:      false,
		Swatches: [4]string{
			pickColor(app.Advanced.Light, "bg", "#f5f7fb"),
			pickColor(app.Advanced.Light, "accent", "#2563eb"),
			pickColor(app.Advanced.Dark, "bg", "#0f172a"),
			pickColor(app.Advanced.Dark, "accent", "#60a5fa"),
		},
		LightTokens:    app.Advanced.Light,
		DarkTokens:     app.Advanced.Dark,
		SurfaceEffect:  surfaceEffect,
		SurfaceOpacity: surfaceOpacity,
		SurfaceBlur:    surfaceBlur,
		FontPreset:     font,
		LayoutPreset:   layout,
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("theme.json")
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *Server) adminListThemePacks(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	packs, err := a.listPublicThemePacks(r.Context())
	if err != nil {
		failure(w, 503, "暂时无法读取自定义主题包")
		return
	}
	respond(w, 200, map[string]any{"themePacks": packs})
}

func (a *Server) adminInstallThemePack(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	release, ok := a.acquirePluginUploadSlot(w)
	if !ok {
		return
	}
	defer release()
	r.Body = http.MaxBytesReader(w, r.Body, maxThemePackZipBytes+(1<<20))
	var zipBytes []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxThemePackZipBytes + (1 << 20)); err != nil {
			failure(w, 400, "主题包上传无效或超过 16 MiB")
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			failure(w, 400, "请选择 .wstheme.zip 主题包文件")
			return
		}
		defer file.Close()
		zipBytes, err = io.ReadAll(io.LimitReader(file, maxThemePackZipBytes+1))
		if err != nil || len(zipBytes) > maxThemePackZipBytes {
			failure(w, 400, "主题包体积超过 16 MiB")
			return
		}
	} else {
		var err error
		zipBytes, err = io.ReadAll(io.LimitReader(r.Body, maxThemePackZipBytes+1))
		if err != nil || len(zipBytes) > maxThemePackZipBytes {
			failure(w, 400, "主题包体积超过 16 MiB")
			return
		}
	}
	manifest, assets, assetsVer, err := parseThemePackArchive(zipBytes)
	if err != nil {
		failure(w, 400, err.Error())
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	if err := a.upsertThemePackTx(r.Context(), tx, manifest, assets, assetsVer, ""); err != nil {
		failure(w, 409, err.Error())
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "theme_pack.install", "theme", manifest.ID,
		store.AdminChange{Field: "version", Before: "", After: manifest.Version}); err != nil {
		failure(w, 503, "暂时无法记录操作日志")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法保存主题包")
		return
	}
	keys := make([]string, 0, len(assets))
	for _, as := range assets {
		keys = append(keys, as.Key)
	}
	respond(w, 201, toPublicThemePackView(manifest, assetsVer, "", time.Now().Unix(), keys))
}

func (a *Server) adminDeleteThemePack(w http.ResponseWriter, r *http.Request) {
	u, ok := a.adminRequest(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !themePackIDPattern.MatchString(id) {
		failure(w, 404, "主题包不存在")
		return
	}
	tx, ok := a.beginAdminWrite(w, r, u)
	if !ok {
		return
	}
	defer tx.Rollback()
	var sourcePlugin string
	err := tx.QueryRowContext(r.Context(), a.s.Bind("SELECT source_plugin_id FROM custom_theme_packs WHERE pack_id=? FOR UPDATE"), id).Scan(&sourcePlugin)
	if errors.Is(err, sql.ErrNoRows) {
		failure(w, 404, "主题包不存在")
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取主题包")
		return
	}
	if sourcePlugin != "" {
		failure(w, 409, "该主题包由插件「"+sourcePlugin+"」提供，请通过卸载或升级对应插件管理")
		return
	}
	if err := a.removeThemePacksAndResetAppearanceTx(r.Context(), tx, []string{id}); err != nil {
		failure(w, 503, "暂时无法卸载主题包")
		return
	}
	if err := a.s.RecordAdminEvent(r.Context(), tx, u.ID, "theme_pack.delete", "theme", id); err != nil {
		failure(w, 503, "暂时无法记录操作日志")
		return
	}
	if err := tx.Commit(); err != nil {
		failure(w, 503, "暂时无法卸载主题包")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Server) adminExportThemePack(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminRead(w, r); !ok {
		return
	}
	app, err := a.appearance(r.Context())
	if err != nil {
		failure(w, 503, "暂时无法读取当前外观设置")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	nameZh := strings.TrimSpace(r.URL.Query().Get("nameZh"))
	nameEn := strings.TrimSpace(r.URL.Query().Get("nameEn"))
	data, err := buildExportThemePackZip(app, id, nameZh, nameEn)
	if err != nil {
		failure(w, 400, err.Error())
		return
	}
	if id == "" {
		id = "custom.exported-theme"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.wstheme.zip"`, id))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (a *Server) serveThemePackAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	version := r.PathValue("version")
	key := r.PathValue("key")
	if !themePackIDPattern.MatchString(id) || len(version) != 16 || key == "" || len(key) > 64 {
		http.NotFound(w, r)
		return
	}
	var currentVer string
	err := a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT assets_version FROM custom_theme_packs WHERE pack_id=?"), id).Scan(&currentVer)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && currentVer != version) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取主题资源")
		return
	}
	var contentType, b64 string
	err = a.s.DB.QueryRowContext(r.Context(), a.s.Bind("SELECT content_type,data_base64 FROM custom_theme_pack_assets WHERE pack_id=? AND asset_key=?"), id, key).Scan(&contentType, &b64)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		failure(w, 503, "暂时无法读取主题资源")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(raw)
}

func (a *Server) extractAndValidatePluginThemes(pluginZip []byte, pkg runtimeplugin.Package) ([]struct {
	manifest  ThemePackManifest
	assets    []parsedThemePackAsset
	assetsVer string
}, error) {
	if len(pkg.Themes) == 0 {
		return nil, nil
	}
	zr, err := zip.NewReader(bytes.NewReader(pluginZip), int64(len(pluginZip)))
	if err != nil {
		return nil, err
	}
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		entries[f.Name] = f
	}
	var out []struct {
		manifest  ThemePackManifest
		assets    []parsedThemePackAsset
		assetsVer string
	}
	for _, th := range pkg.Themes {
		zf, ok := entries[th.Path]
		if !ok {
			return nil, fmt.Errorf("插件缺少主题文件：%s", th.Path)
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, maxThemePackZipBytes+1))
		rc.Close()
		if readErr != nil || len(raw) > maxThemePackZipBytes {
			return nil, errors.New("插件内主题包体积超过 16 MiB")
		}
		m, as, ver, err := parseThemePackArchive(raw)
		if err != nil {
			return nil, err
		}
		if m.ID != th.ID {
			return nil, fmt.Errorf("插件声明的主题 ID (%s) 与包内 ID (%s) 不一致", th.ID, m.ID)
		}
		out = append(out, struct {
			manifest  ThemePackManifest
			assets    []parsedThemePackAsset
			assetsVer string
		}{manifest: m, assets: as, assetsVer: ver})
	}
	return out, nil
}
