package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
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

			// Export current appearance.
			expResp := f.raw(3, "GET", "/api/admin/theme-packs/export?id=custom.exp&nameZh=测试&nameEn=Test", "", nil)
			if expResp.Code != 200 || expResp.Header().Get("Content-Type") != "application/zip" {
				t.Fatalf("theme pack export failed: %d", expResp.Code)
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
