package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	rp "github.com/WishingSkin/WishingSkin/internal/runtimeplugin"
	sdk "github.com/WishingSkin/WishingSkin/pkg/plugin"
)

func buildTestThemeZIP(t *testing.T, manifest ThemePackManifest, extra map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create("theme.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(raw)
	for name, data := range extra {
		ew, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = ew.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeSmallPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	img.SetNRGBA(0, 0, color.NRGBA{R: 50, G: 120, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseThemePackArchiveAndRejections(t *testing.T) {
	scenePNG := makeSmallPNG(t, 128, 72)
	particlePNG := makeSmallPNG(t, 16, 16)
	valid := ThemePackManifest{
		SchemaVersion: 1,
		ID:            "demo.sunset",
		Version:       "1.0.0",
		NameZh:        "落日主题",
		NameEn:        "Sunset Theme",
		Swatches:      [4]string{"#fff4e6", "#ea580c", "#1c1917", "#fb923c"},
		LightTokens:   map[string]string{"bg": "#fff4e6", "accent": "#ea580c"},
		DarkTokens:    map[string]string{"bg": "#1c1917", "accent": "#fb923c"},
		SurfaceEffect: "glass",
		SurfaceOpacity: 72,
		SurfaceBlur:   18,
		FontPreset:    "fusion_pixel",
		LayoutPreset:  "mc_official_portal",
		LightScene:    "assets/light.png",
		ParticleAssets: map[string]string{
			"spark": "assets/spark.png",
		},
		Particles: ThemePackParticleSet{
			Light: &ThemePackParticles{Motion: "float", Count: 6, SizePx: 14, AssetKey: "spark"},
		},
	}
	raw := buildTestThemeZIP(t, valid, map[string][]byte{
		"assets/light.png": scenePNG,
		"assets/spark.png": particlePNG,
	})
	m, assets, ver, err := parseThemePackArchive(raw)
	if err != nil {
		t.Fatalf("expected valid theme pack, got %v", err)
	}
	if m.ID != "demo.sunset" || len(assets) != 2 || len(ver) != 16 {
		t.Fatalf("unexpected parsed result: id=%s assets=%d ver=%s", m.ID, len(assets), ver)
	}

	// Export round-trip must succeed and never bundle official wallpapers.
	exported, err := buildExportThemePackZip(appearance{
		ThemePack:      "plains",
		LayoutPreset:   "gallery_first",
		SurfaceEffect:  "translucent",
		SurfaceOpacity: 80,
		FontPreset:     "monocraft",
		Advanced:       advancedAppearance{Light: map[string]string{"accent": "#22c55e"}},
	}, "custom.my-pack", "我的主题", "My Theme")
	if err != nil {
		t.Fatalf("export failed: %v", err)
	}
	em, eAssets, _, err := parseThemePackArchive(exported)
	if err != nil || em.ID != "custom.my-pack" || len(eAssets) != 0 || em.LayoutPreset != "gallery_first" {
		t.Fatalf("export round-trip mismatch: m=%+v assets=%d err=%v", em, len(eAssets), err)
	}

	// Built-in ID collision.
	badID := valid
	badID.ID = "plains"
	if _, _, _, err := parseThemePackArchive(buildTestThemeZIP(t, badID, map[string][]byte{"assets/light.png": scenePNG, "assets/spark.png": particlePNG})); err == nil {
		t.Fatal("expected built-in ID collision to fail")
	}

	// Disallowed CSS token.
	badToken := valid
	badToken.LightTokens = map[string]string{"background-image": "#123456"}
	if _, _, _, err := parseThemePackArchive(buildTestThemeZIP(t, badToken, map[string][]byte{"assets/light.png": scenePNG, "assets/spark.png": particlePNG})); err == nil {
		t.Fatal("expected unknown token key to fail")
	}

	// SVG disguised as PNG.
	if _, _, _, err := parseThemePackArchive(buildTestThemeZIP(t, valid, map[string][]byte{"assets/light.png": []byte("<svg><script>alert(1)</script></svg>"), "assets/spark.png": particlePNG})); err == nil {
		t.Fatal("expected SVG scene image to fail")
	}

	// Oversized particle.
	if _, _, _, err := parseThemePackArchive(buildTestThemeZIP(t, valid, map[string][]byte{"assets/light.png": scenePNG, "assets/spark.png": makeSmallPNG(t, 128, 128)})); err == nil {
		t.Fatal("expected oversized particle to fail")
	}

	// Path traversal.
	badPath := valid
	badPath.LightScene = "../secret.png"
	if _, _, _, err := parseThemePackArchive(buildTestThemeZIP(t, badPath, map[string][]byte{"assets/spark.png": particlePNG})); err == nil {
		t.Fatal("expected path traversal to fail")
	}

	// Export rejects invalid names (too long or control chars).
	for _, tc := range []struct {
		nameZh, nameEn string
	}{
		{strings.Repeat("中", 121), "Valid"},
		{"合法", strings.Repeat("a", 121)},
		{"非法\n换行", "Valid"},
		{"合法", "Bad\x00Null"},
	} {
		if _, err := buildExportThemePackZip(appearance{}, "custom.bad-name", tc.nameZh, tc.nameEn); err == nil {
			t.Fatalf("expected buildExportThemePackZip to reject nameZh=%q nameEn=%q", tc.nameZh, tc.nameEn)
		}
	}
}

func TestCustomThemePacksBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			raw := buildTestThemeZIP(t, ThemePackManifest{
				SchemaVersion: 1,
				ID:            "studio.obsidian",
				Version:       "0.1.0",
				NameZh:        "黑曜石",
				NameEn:        "Obsidian",
				DarkOnly:      true,
				Swatches:      [4]string{"#111111", "#8b5cf6", "#0b0b0f", "#a78bfa"},
				DarkTokens:    map[string]string{"bg": "#0b0b0f", "accent": "#a78bfa"},
				DarkScene:     "dark.png",
				LayoutPreset:  "mc_official_portal",
			}, map[string][]byte{"dark.png": makeSmallPNG(t, 64, 36)})

			installResp := f.raw(3, "POST", "/api/admin/theme-packs", "application/zip", raw)
			if installResp.Code != 201 {
				t.Fatalf("install theme pack: %d %s", installResp.Code, installResp.Body.String())
			}
			var installed publicThemePackView
			_ = json.Unmarshal(installResp.Body.Bytes(), &installed)
			if installed.DarkSceneURL == "" {
				t.Fatalf("expected darkSceneUrl, got %+v", installed)
			}

			// Activate custom theme + layoutPreset.
			appResp := f.raw(3, "PATCH", "/api/admin/appearance", "application/json", []byte(`{"accent":"blue","defaultTheme":"dark","themePack":"studio.obsidian","layoutPreset":"mc_official_portal","surfaceEffect":"glass","fontPreset":"system","fontScope":"headings","advanced":{}}`))
			if appResp.Code != 200 {
				t.Fatalf("apply custom theme pack: %d %s", appResp.Code, appResp.Body.String())
			}

			siteResp := f.raw(0, "GET", "/api/site", "", nil)
			if siteResp.Code != 200 || !strings.Contains(siteResp.Body.String(), `"studio.obsidian"`) || !strings.Contains(siteResp.Body.String(), `"mc_official_portal"`) {
				t.Fatalf("site response missing custom theme pack or layoutPreset: %d %s", siteResp.Code, siteResp.Body.String())
			}

			assetResp := f.raw(0, "GET", installed.DarkSceneURL, "", nil)
			if assetResp.Code != 200 || !strings.Contains(assetResp.Header().Get("Cache-Control"), "immutable") {
				t.Fatalf("theme pack asset serve failed: %d headers=%v", assetResp.Code, assetResp.Header())
			}

			// Export current appearance and re-import round-trip.
			expResp := f.raw(3, "GET", "/api/admin/theme-packs/export?id=custom.exp&nameZh=测试&nameEn=Test", "", nil)
			if expResp.Code != 200 || expResp.Header().Get("Content-Type") != "application/zip" {
				t.Fatalf("theme pack export failed: %d", expResp.Code)
			}
			reimportResp := f.raw(3, "POST", "/api/admin/theme-packs", "application/zip", expResp.Body.Bytes())
			if reimportResp.Code != 201 {
				t.Fatalf("exported theme pack re-import failed: %d %s", reimportResp.Code, reimportResp.Body.String())
			}
			// Invalid export name returns 400.
			badExp := f.raw(3, "GET", "/api/admin/theme-packs/export?id=custom.bad&nameZh="+strings.Repeat("a", 121)+"&nameEn=Ok", "", nil)
			if badExp.Code != 400 {
				t.Fatalf("expected 400 for oversized export nameZh, got %d %s", badExp.Code, badExp.Body.String())
			}

			// Delete pack -> resets active themePack to default.
			delResp := f.raw(3, "DELETE", "/api/admin/theme-packs/studio.obsidian", "", nil)
			if delResp.Code != 204 {
				t.Fatalf("delete theme pack: %d %s", delResp.Code, delResp.Body.String())
			}
			siteAfter := f.raw(0, "GET", "/api/site", "", nil)
			if strings.Contains(siteAfter.Body.String(), `"themePack":"studio.obsidian"`) {
				t.Fatalf("expected active themePack reset to default after delete, got %s", siteAfter.Body.String())
			}
		})
	}
}

func buildPluginWithThemesArchive(t *testing.T, pkg rp.Package, executable string, binary []byte, themeFiles map[string][]byte) []byte {
	t.Helper()
	manifest, _ := json.Marshal(pkg)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	entries := []struct {
		name string
		data []byte
	}{{"plugin.json", manifest}, {executable, binary}, {"index.html", []byte("<h1>ThemePlugin</h1>")}}
	for name, data := range themeFiles {
		entries = append(entries, struct {
			name string
			data []byte
		}{name, data})
	}
	for _, entry := range entries {
		fw, err := z.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDynamicPluginThemeUpgradeCapacityAndUninstallBothDatabases(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "echo")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", exe, "../runtimeplugin/testdata/echo")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build echo fixture: %v %s", err, out)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}

	makeThemeZip := func(id, name string) []byte {
		return buildTestThemeZIP(t, ThemePackManifest{
			SchemaVersion: 1,
			ID:            id,
			Version:       "1.0.0",
			NameZh:        name,
			NameEn:        name,
			Swatches:      [4]string{"#f5f7fb", "#2563eb", "#0f172a", "#60a5fa"},
		}, nil)
	}

	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			defer f.app.dynamic.Close()

			// Install plugin v1 with theme "plug.v1".
			pkgV1 := rp.Package{
				Manifest: sdk.Manifest{
					ID:                "example.themeplug",
					Name:              "Theme Plugin",
					Version:           "1.0.0",
					SettingsNamespace: "example.themeplug",
					Permissions:       []string{"routes.admin", "themes"},
				},
				Protocol:    2,
				Executables: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: filepath.Base(exe)},
				Routes:      []rp.Route{{Method: "POST", Path: "/data", Access: "admin"}},
				Themes:      []sdk.ThemeContribution{{ID: "plug.v1", Path: "themes/v1.wstheme.zip"}},
			}
			arcV1 := buildPluginWithThemesArchive(t, pkgV1, filepath.Base(exe), binary, map[string][]byte{
				"themes/v1.wstheme.zip": makeThemeZip("plug.v1", "Plug V1"),
			})
			webStatus(t, postPluginTestPackage(f, "/api/admin/plugin-packages/install", bytes.NewReader(arcV1), rp.Digest(arcV1), pkgV1.Manifest.Permissions), 200)

			// Activate plug.v1 as active site themePack.
			webStatus(t, f.call(3, "PATCH", "/api/admin/appearance", map[string]any{
				"accent": "blue", "defaultTheme": "dark", "themePack": "plug.v1",
				"surfaceEffect": "solid", "fontPreset": "system", "fontScope": "headings", "advanced": map[string]any{},
			}), 200)

			// Fill custom_theme_packs up to maxCustomThemePacks (32 total: 1 from plugin + 31 standalone).
			for i := 1; i <= maxCustomThemePacks-1; i++ {
				tid := fmt.Sprintf("fill.pack-%02d", i)
				w := f.raw(3, "POST", "/api/admin/theme-packs", "application/zip", makeThemeZip(tid, tid))
				webStatus(t, w, 201)
			}

			// Upgrade plugin to v2 replacing plug.v1 -> plug.v2 (total stays 32 - 1 + 1 = 32): MUST succeed and reset active appearance from obsolete plug.v1 to default.
			pkgV2 := pkgV1
			pkgV2.Manifest.Version = "2.0.0"
			pkgV2.Themes = []sdk.ThemeContribution{{ID: "plug.v2", Path: "themes/v2.wstheme.zip"}}
			arcV2 := buildPluginWithThemesArchive(t, pkgV2, filepath.Base(exe), binary, map[string][]byte{
				"themes/v2.wstheme.zip": makeThemeZip("plug.v2", "Plug V2"),
			})
			webStatus(t, postPluginTestPackage(f, "/api/admin/plugin-packages/install", bytes.NewReader(arcV2), rp.Digest(arcV2), pkgV2.Manifest.Permissions), 200)

			siteAfterV2 := f.call(0, "GET", "/api/site", nil)
			webStatus(t, siteAfterV2, 200)
			if !strings.Contains(siteAfterV2.Body.String(), `"themePack":"default"`) || !strings.Contains(siteAfterV2.Body.String(), `"plug.v2"`) || strings.Contains(siteAfterV2.Body.String(), `"plug.v1"`) {
				t.Fatalf("expected plug.v1 retired & appearance reset to default & plug.v2 active, got %s", siteAfterV2.Body.String())
			}

			// Activate plug.v2, then uninstall plugin -> removes plug.v2 and resets appearance to default.
			webStatus(t, f.call(3, "PATCH", "/api/admin/appearance", map[string]any{
				"accent": "blue", "defaultTheme": "dark", "themePack": "plug.v2",
				"surfaceEffect": "solid", "fontPreset": "system", "fontScope": "headings", "advanced": map[string]any{},
			}), 200)
			webStatus(t, f.call(3, "DELETE", "/api/admin/plugin-packages/example.themeplug?keepConfig=false", nil), 200)
			siteAfterUninstall := f.call(0, "GET", "/api/site", nil)
			webStatus(t, siteAfterUninstall, 200)
			if !strings.Contains(siteAfterUninstall.Body.String(), `"themePack":"default"`) || strings.Contains(siteAfterUninstall.Body.String(), `"plug.v2"`) {
				t.Fatalf("expected plug.v2 removed & appearance reset to default after plugin uninstall, got %s", siteAfterUninstall.Body.String())
			}
		})
	}
}
