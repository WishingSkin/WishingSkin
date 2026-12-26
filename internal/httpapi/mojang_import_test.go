package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
)

func makeTestSkinPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	img.SetNRGBA(8, 8, color.NRGBA{R: 120, G: 180, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestCapePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	img.SetNRGBA(4, 4, color.NRGBA{R: 220, G: 90, B: 60, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeOversizedPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2048, 64))
	img.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAllowedMojangTextureURL(t *testing.T) {
	a := &Server{}
	defaultEP := a.effectiveMojangEndpoints()
	if got, ok := a.allowedMojangTextureURL("http://textures.minecraft.net/texture/abcdef1234", defaultEP); !ok || got != "https://textures.minecraft.net/texture/abcdef1234" {
		t.Fatalf("expected upgrade to https, got %q ok=%v", got, ok)
	}
	for _, bad := range []string{
		"http://127.0.0.1/texture/abc",
		"https://evil.example/texture/abc",
		"https://textures.minecraft.net/other/path",
		"https://user:pass@textures.minecraft.net/texture/abc",
		"ftp://textures.minecraft.net/texture/abc",
	} {
		if _, ok := a.allowedMojangTextureURL(bad, defaultEP); ok {
			t.Fatalf("expected URL %q to be rejected", bad)
		}
	}
}

func TestFetchMojangPlayerTextures(t *testing.T) {
	skinBytes := makeTestSkinPNG(t)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/profiles/Notch":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "069a79f444e94726a5befca90e38aaf5", "name": "Notch"})
		case "/profiles/Missing":
			w.WriteHeader(http.StatusNotFound)
		case "/session/069a79f444e94726a5befca90e38aaf5":
			payload, _ := json.Marshal(map[string]any{
				"textures": map[string]any{
					"SKIN": map[string]any{
						"url":      srvURL + "/tex/skin.png",
						"metadata": map[string]string{"model": "slim"},
					},
				},
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "069a79f444e94726a5befca90e38aaf5",
				"name": "Notch",
				"properties": []map[string]string{
					{"name": "textures", "value": base64.StdEncoding.EncodeToString(payload)},
				},
			})
		case "/tex/skin.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(skinBytes)
		case "/profiles/BadTex":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "11111111111111111111111111111111", "name": "BadTex"})
		case "/session/11111111111111111111111111111111":
			payload, _ := json.Marshal(map[string]any{
				"textures": map[string]any{
					"SKIN": map[string]any{"url": "http://169.254.169.254/latest/meta-data"},
				},
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "11111111111111111111111111111111",
				"name": "BadTex",
				"properties": []map[string]string{
					{"name": "textures", "value": base64.StdEncoding.EncodeToString(payload)},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	parsed, _ := url.Parse(srv.URL)

	a := &Server{
		mojangClient: srv.Client(),
		mojangEndpoints: mojangImportEndpoints{
			profileByName:  srv.URL + "/profiles",
			sessionProfile: srv.URL + "/session",
			textureHost:    parsed.Hostname(),
		},
	}

	got, err := a.fetchMojangPlayerTextures(context.Background(), "Notch")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.HasSkin || got.HasCape || got.SkinModel != "slim" || len(got.SkinBytes) == 0 || got.Name != "Notch" {
		t.Fatalf("unexpected lookup data: %+v", got)
	}

	if _, err := a.fetchMojangPlayerTextures(context.Background(), "Missing"); err != errMojangNotFound {
		t.Fatalf("expected errMojangNotFound, got %v", err)
	}

	if _, err := a.fetchMojangPlayerTextures(context.Background(), "BadTex"); err != errMojangUpstream {
		t.Fatalf("expected SSRF texture URL to be blocked as errMojangUpstream, got %v", err)
	}

	if n, ok := parseOptionalPositiveID("42"); !ok || n != 42 {
		t.Fatalf("expected 42, got %d ok=%v", n, ok)
	}
	if _, ok := parseOptionalPositiveID("-5"); ok {
		t.Fatal("expected negative ID rejected")
	}
	if !strings.Contains(string(skinBytes[:8]), "PNG") {
		t.Fatal("invalid test PNG")
	}
}

func TestFetchMojangPNGRejectsOversizedDimensions(t *testing.T) {
	oversized := makeOversizedPNG(t)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/profiles/Giant":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "22222222222222222222222222222222", "name": "Giant"})
		case "/session/22222222222222222222222222222222":
			payload, _ := json.Marshal(map[string]any{
				"textures": map[string]any{
					"SKIN": map[string]any{"url": srvURL + "/tex/oversized.png"},
				},
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "22222222222222222222222222222222",
				"name": "Giant",
				"properties": []map[string]string{
					{"name": "textures", "value": base64.StdEncoding.EncodeToString(payload)},
				},
			})
		case "/tex/oversized.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(oversized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	parsed, _ := url.Parse(srv.URL)
	a := &Server{
		mojangClient: srv.Client(),
		mojangEndpoints: mojangImportEndpoints{
			profileByName:  srv.URL + "/profiles",
			sessionProfile: srv.URL + "/session",
			textureHost:    parsed.Hostname(),
		},
	}
	if data, err := a.fetchMojangPlayerTextures(context.Background(), "Giant"); err != errMojangUpstream {
		t.Fatalf("expected oversized PNG to fail with errMojangUpstream, got data=%+v err=%v", data, err)
	}
}

func TestMojangImportAtomicityApplicationAndCapacityBothDatabases(t *testing.T) {
	skinBytes := makeTestSkinPNG(t)
	capeBytes := makeTestCapePNG(t)

	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			var srvURL string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/profiles/AlexHero":
					_ = json.NewEncoder(w).Encode(map[string]string{"id": "33333333333333333333333333333333", "name": "AlexHero"})
				case "/session/33333333333333333333333333333333":
					payload, _ := json.Marshal(map[string]any{
						"textures": map[string]any{
							"SKIN": map[string]any{
								"url":      srvURL + "/tex/skin.png",
								"metadata": map[string]string{"model": "slim"},
							},
							"CAPE": map[string]any{
								"url": srvURL + "/tex/cape.png",
							},
						},
					})
					_ = json.NewEncoder(w).Encode(map[string]any{
						"id":   "33333333333333333333333333333333",
						"name": "AlexHero",
						"properties": []map[string]string{
							{"name": "textures", "value": base64.StdEncoding.EncodeToString(payload)},
						},
					})
				case "/tex/skin.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(skinBytes)
				case "/tex/cape.png":
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(capeBytes)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			srvURL = srv.URL
			parsed, _ := url.Parse(srv.URL)
			f.app.mojangClient = srv.Client()
			f.app.mojangEndpoints = mojangImportEndpoints{
				profileByName:  srv.URL + "/profiles",
				sessionProfile: srv.URL + "/session",
				textureHost:    parsed.Hostname(),
			}

			// Enable points: upload cost = 10 per item.
			configurePoints(t, f, true, 0, 10, 0)
			f.exec("UPDATE users SET score=? WHERE id=?", 50, 1)

			// 1. Both selected, capeName too long -> must fail 400 BEFORE charging or creating skin.
			longCape := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":     "AlexHero",
				"importSkin":   true,
				"importCape":   true,
				"skinName":     "Good Skin",
				"capeName":     strings.Repeat("x", 256),
				"expectedCost": 10,
			})
			webStatus(t, longCape, 400)
			if got := pointsBalance(t, f, 1); got != 50 {
				t.Fatalf("expected balance untouched (50) after long capeName rejection, got %d", got)
			}
			var recCount int
			if err := f.db.DB.QueryRow("SELECT COUNT(*) FROM texture_records").Scan(&recCount); err != nil || recCount != 0 {
				t.Fatalf("expected 0 texture_records after long capeName rejection, got %d err=%v", recCount, err)
			}

			// 2. Both selected, balance only enough for 1 item (15 < 2*10) -> atomic rollback: 0 records, 0 charges, 0 files.
			f.exec("UPDATE users SET score=? WHERE id=?", 15, 1)
			lowBal := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":     "AlexHero",
				"importSkin":   true,
				"importCape":   true,
				"expectedCost": 10,
			})
			webStatus(t, lowBal, 402)
			if got := pointsBalance(t, f, 1); got != 15 {
				t.Fatalf("expected balance untouched (15) on atomic rollback, got %d", got)
			}
			var texCount, entryCount int
			_ = f.db.DB.QueryRow("SELECT COUNT(*) FROM texture_records").Scan(&recCount)
			_ = f.db.DB.QueryRow("SELECT COUNT(*) FROM textures").Scan(&texCount)
			_ = f.db.DB.QueryRow("SELECT COUNT(*) FROM point_entries WHERE user_id=1").Scan(&entryCount)
			if recCount != 0 || texCount != 0 || entryCount != 0 {
				t.Fatalf("expected zero rows after rollback, got records=%d textures=%d entries=%d", recCount, texCount, entryCount)
			}
			dirEntries, err := os.ReadDir(f.app.cfg.TextureDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, de := range dirEntries {
				if !de.IsDir() {
					t.Fatalf("expected no stray local texture file after rollback, found %s", de.Name())
				}
			}

			// 3. Capacity error contract: account capacity (409) & site capacity (507).
			opsResp := f.call(3, "GET", "/api/admin/operations", nil)
			webStatus(t, opsResp, 200)
			var ops struct {
				Backup backupSchedule   `json:"backup"`
				CDN    cdnSettings      `json:"cdn"`
				Quota  storageQuotaView `json:"quota"`
			}
			if err := json.Unmarshal(opsResp.Body.Bytes(), &ops); err != nil {
				t.Fatal(err)
			}
			// Account limit smaller than skin+cape combined.
			f.exec("UPDATE users SET score=? WHERE id=?", 100, 1)
			webStatus(t, f.call(3, "PATCH", "/api/admin/operations", map[string]any{
				"backup": ops.Backup,
				"cdn":    ops.CDN,
				"quota":  storageQuotaView{AccountLimitBytes: int64(len(skinBytes)) + 1, SiteLimitBytes: 512 << 20},
			}), 204)
			acctCap := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":     "AlexHero",
				"importSkin":   true,
				"importCape":   true,
				"expectedCost": 10,
			})
			webStatus(t, acctCap, 409)
			var capErr struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(acctCap.Body.Bytes(), &capErr); err != nil || capErr.Code != "texture_account_capacity" || capErr.Error != "无法保存材质文件" {
				t.Fatalf("unexpected account capacity error payload: %s err=%v", acctCap.Body.String(), err)
			}
			if got := pointsBalance(t, f, 1); got != 100 {
				t.Fatalf("expected balance untouched (100) on capacity error, got %d", got)
			}

			// Site limit smaller than skin+cape combined.
			webStatus(t, f.call(3, "PATCH", "/api/admin/operations", map[string]any{
				"backup": ops.Backup,
				"cdn":    ops.CDN,
				"quota":  storageQuotaView{AccountLimitBytes: 64 << 20, SiteLimitBytes: int64(len(skinBytes)) + 1},
			}), 204)
			siteCap := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":     "AlexHero",
				"importSkin":   true,
				"importCape":   true,
				"expectedCost": 10,
			})
			webStatus(t, siteCap, 507)
			capErr = struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}{}
			if err := json.Unmarshal(siteCap.Body.Bytes(), &capErr); err != nil || capErr.Code != "texture_site_capacity" || capErr.Error != "无法保存材质文件" {
				t.Fatalf("unexpected site capacity error payload: %s err=%v", siteCap.Body.String(), err)
			}
			// Direct single upload site capacity contract too.
			webStatus(t, f.call(3, "PATCH", "/api/admin/operations", map[string]any{
				"backup": ops.Backup,
				"cdn":    ops.CDN,
				"quota":  storageQuotaView{AccountLimitBytes: 64 << 20, SiteLimitBytes: 10},
			}), 204)
			directSiteCap := f.upload(1, skinBytes, map[string]string{"name": "TooBigForSite", "expectedCost": "10"})
			webStatus(t, directSiteCap, 507)
			capErr = struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}{}
			if err := json.Unmarshal(directSiteCap.Body.Bytes(), &capErr); err != nil || capErr.Code != "texture_site_capacity" || capErr.Error != "无法保存材质文件" {
				t.Fatalf("unexpected direct upload site capacity error payload: %s err=%v", directSiteCap.Body.String(), err)
			}

			// Restore generous limits.
			webStatus(t, f.call(3, "PATCH", "/api/admin/operations", map[string]any{
				"backup": ops.Backup,
				"cdn":    ops.CDN,
				"quota":  storageQuotaView{AccountLimitBytes: 64 << 20, SiteLimitBytes: 512 << 20},
			}), 204)

			// 4. Both selected with sufficient balance (100) and single-item expectedCost=10 -> charges 20, application=not_requested.
			type importRespBody struct {
				ImportedSkin       *textureRecord    `json:"importedSkin"`
				ImportedCape       *textureRecord    `json:"importedCape"`
				AppliedCharacterID string            `json:"appliedCharacterId"`
				Application        mojangApplyResult `json:"application"`
			}
			okBoth := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":     "AlexHero",
				"importSkin":   true,
				"importCape":   true,
				"expectedCost": 10,
			})
			webStatus(t, okBoth, 201)
			if got := pointsBalance(t, f, 1); got != 80 {
				t.Fatalf("expected balance 80 after charging 2*10, got %d", got)
			}
			var respBoth importRespBody
			if err := json.Unmarshal(okBoth.Body.Bytes(), &respBoth); err != nil {
				t.Fatal(err)
			}
			if respBoth.ImportedSkin == nil || respBoth.ImportedCape == nil || respBoth.AppliedCharacterID != "0" ||
				respBoth.Application.Requested || respBoth.Application.Applied || respBoth.Application.Reason != "not_requested" {
				t.Fatalf("unexpected not_requested response: %+v", respBoth)
			}

			// 5. Application branch: character_not_found.
			notFoundResp := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":         "AlexHero",
				"importSkin":       true,
				"applyCharacterId": 999999,
				"expectedCost":     10,
			})
			webStatus(t, notFoundResp, 201)
			var respNF importRespBody
			_ = json.Unmarshal(notFoundResp.Body.Bytes(), &respNF)
			if !respNF.Application.Requested || respNF.Application.Applied || respNF.Application.CharacterID != "999999" || respNF.Application.Reason != "character_not_found" || respNF.AppliedCharacterID != "0" {
				t.Fatalf("unexpected character_not_found response: %+v", respNF)
			}

			// 6. Application branch: applied (existing character, reviewUploads=false).
			charResp := f.call(1, "POST", "/api/characters", map[string]any{"name": "MojangChar"})
			webStatus(t, charResp, 201)
			var ch Character
			_ = json.Unmarshal(charResp.Body.Bytes(), &ch)
			chIDStr := strconv.FormatInt(ch.ID, 10)

			appliedResp := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":         "AlexHero",
				"importSkin":       true,
				"importCape":       true,
				"applyCharacterId": ch.ID,
				"expectedCost":     10,
			})
			webStatus(t, appliedResp, 201)
			var respApp importRespBody
			_ = json.Unmarshal(appliedResp.Body.Bytes(), &respApp)
			if !respApp.Application.Requested || !respApp.Application.Applied || respApp.Application.CharacterID != chIDStr || respApp.Application.Reason != "applied" || respApp.AppliedCharacterID != chIDStr {
				t.Fatalf("unexpected applied response: %+v", respApp)
			}
			var gotSkin, gotCape, gotModel string
			if err := f.db.DB.QueryRow(f.db.Bind("SELECT skin_hash,cape_hash,model FROM characters WHERE id=?"), ch.ID).Scan(&gotSkin, &gotCape, &gotModel); err != nil {
				t.Fatal(err)
			}
			if gotSkin != respApp.ImportedSkin.FileHash || gotCape != respApp.ImportedCape.FileHash || gotModel != "slim" {
				t.Fatalf("character textures not updated: skin=%s cape=%s model=%s", gotSkin, gotCape, gotModel)
			}

			// 7. Application branch: review_pending (reviewUploads=true).
			webStatus(t, f.call(3, "PATCH", "/api/admin/content-policy", map[string]any{"reviewUploads": true}), 200)
			pendingResp := f.call(1, "POST", "/api/mojang/import", map[string]any{
				"username":         "AlexHero",
				"importSkin":       true,
				"applyCharacterId": ch.ID,
				"expectedCost":     10,
			})
			webStatus(t, pendingResp, 201)
			var respPend importRespBody
			_ = json.Unmarshal(pendingResp.Body.Bytes(), &respPend)
			if !respPend.Application.Requested || respPend.Application.Applied || respPend.Application.CharacterID != chIDStr || respPend.Application.Reason != "review_pending" || respPend.AppliedCharacterID != "0" {
				t.Fatalf("unexpected review_pending response: %+v", respPend)
			}
		})
	}
}
