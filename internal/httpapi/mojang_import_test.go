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
