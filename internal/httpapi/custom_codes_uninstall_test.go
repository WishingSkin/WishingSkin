package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	rp "github.com/WishingSkin/WishingSkin/internal/runtimeplugin"
	sdk "github.com/WishingSkin/WishingSkin/pkg/plugin"
)

func TestCustomInvitationCodeBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			webStatus(t, f.call(3, "PATCH", "/api/admin/registration", map[string]any{
				"mode":                    "invitation",
				"manualEmailVerification": true,
			}), 204)

			const createPath = "/api/admin/plugins/invitations/codes"
			for _, bad := range []map[string]any{
				{"customCode": "abc"},
				{"customCode": "-BADCODE"},
				{"customCode": "_BADCODE"},
				{"customCode": "BAD CODE"},
				{"customCode": "BAD!CODE"},
				{"customCode": strings.Repeat("A", 33)},
				{"customCode": "WELCOME-2026", "count": 2},
			} {
				webStatus(t, f.call(3, "POST", createPath, bad), 400)
			}

			w := f.call(3, "POST", createPath, map[string]any{
				"customCode": "WELCOME-2026",
				"maxUses":    2,
				"hours":      24,
			})
			webStatus(t, w, 201)
			var created struct {
				Codes   []string `json:"codes"`
				MaxUses int      `json:"maxUses"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || len(created.Codes) != 1 || created.Codes[0] != "WELCOME-2026" || created.MaxUses != 2 {
				t.Fatalf("unexpected custom invitation response: %s err=%v", w.Body.String(), err)
			}

			// Duplicate custom code must fail with 409.
			webStatus(t, f.call(3, "POST", createPath, map[string]any{
				"customCode": "WELCOME-2026",
				"maxUses":    1,
			}), 409)

			// Export TXT and CSV both contain the custom code.
			txt := f.call(3, "GET", "/api/admin/plugins/invitations/export?status=available&format=txt", nil)
			webStatus(t, txt, 200)
			if !strings.Contains(txt.Body.String(), "WELCOME-2026") {
				t.Fatalf("txt export missing custom invitation: %q", txt.Body.String())
			}
			csvResp := f.call(3, "GET", "/api/admin/plugins/invitations/export?status=all&format=csv", nil)
			webStatus(t, csvResp, 200)
			if !strings.Contains(csvResp.Body.String(), "WELCOME-2026") {
				t.Fatalf("csv export missing custom invitation: %q", csvResp.Body.String())
			}

			// Register with the custom code and verify remaining_uses decrements.
			reg := f.call(0, "POST", "/api/auth/register", map[string]any{
				"email":      "invitee@example.com",
				"nickname":   "Invitee",
				"password":   "ValidPass1!",
				"invitation": "WELCOME-2026",
			})
			webStatus(t, reg, 201)
			var remaining int
			if err := f.db.DB.QueryRow(f.db.Bind("SELECT remaining_uses FROM invitation_codes WHERE code_hash=?"), tokenHash("WELCOME-2026")).Scan(&remaining); err != nil || remaining != 1 {
				t.Fatalf("expected remaining_uses=1, got %d err=%v", remaining, err)
			}

			// Case-sensitive mismatch fails.
			badCase := f.call(0, "POST", "/api/auth/register", map[string]any{
				"email":      "invitee2@example.com",
				"nickname":   "Invitee2",
				"password":   "ValidPass1!",
				"invitation": "welcome-2026",
			})
			webStatus(t, badCase, 400)
		})
	}
}

func TestCustomPointCodeBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			configurePoints(t, f, true, 0, 0, 0)

			const codesPath = "/api/admin/points/codes"
			const redeemPath = "/api/points/redeem"
			for _, bad := range []map[string]any{
				{"customCode": "ab", "points": 10},
				{"customCode": "-VIP2026", "points": 10},
				{"customCode": "_VIP2026", "points": 10},
				{"customCode": "VIP 2026", "points": 10},
				{"customCode": "VIP*2026", "points": 10},
				{"customCode": strings.Repeat("Z", 33), "points": 10},
				{"customCode": "VIP_2026-01", "count": 2, "points": 10},
			} {
				webStatus(t, f.call(3, "POST", codesPath, bad), 400)
			}

			// Non-random format (includes _, -, 0, 1).
			w := f.call(3, "POST", codesPath, map[string]any{
				"customCode": "VIP_2026-01",
				"points":     25,
				"maxUses":    5,
				"hours":      48,
				"note":       "Custom event",
			})
			webStatus(t, w, 201)
			var created struct {
				Codes []string `json:"codes"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || len(created.Codes) != 1 || created.Codes[0] != "VIP_2026-01" {
				t.Fatalf("unexpected custom point code response: %s err=%v", w.Body.String(), err)
			}

			// Case-insensitive duplicate rejected with 409.
			webStatus(t, f.call(3, "POST", codesPath, map[string]any{
				"customCode": "vip_2026-01",
				"points":     25,
			}), 409)

			// Redeem lowercase succeeds; second redeem by same user returns 409.
			webStatus(t, f.call(1, "POST", redeemPath, map[string]string{"code": "vip_2026-01"}), 200)
			if got := pointsBalance(t, f, 1); got != 25 {
				t.Fatalf("expected balance 25, got %d", got)
			}
			webStatus(t, f.call(1, "POST", redeemPath, map[string]string{"code": "VIP_2026-01"}), 409)

			// Random 20-char code still works alongside custom codes.
			rw := f.call(3, "POST", codesPath, map[string]any{"count": 1, "points": 10})
			webStatus(t, rw, 201)
			var rCreated struct {
				Codes []string `json:"codes"`
			}
			if err := json.Unmarshal(rw.Body.Bytes(), &rCreated); err != nil || len(rCreated.Codes) != 1 {
				t.Fatalf("random point code creation failed: %s err=%v", rw.Body.String(), err)
			}
			webStatus(t, f.call(2, "POST", redeemPath, map[string]string{"code": strings.ToLower(rCreated.Codes[0])}), 200)
			if got := pointsBalance(t, f, 2); got != 10 {
				t.Fatalf("expected user 2 balance 10, got %d", got)
			}

			// List & export include the custom code.
			list := f.call(3, "GET", codesPath+"?limit=10", nil)
			webStatus(t, list, 200)
			if !strings.Contains(list.Body.String(), "VIP_2026-01") {
				t.Fatalf("list missing custom code: %s", list.Body.String())
			}
			exp := f.call(3, "GET", codesPath+"/export?status=available&format=txt", nil)
			webStatus(t, exp, 200)
			if !strings.Contains(exp.Body.String(), "VIP_2026-01") {
				t.Fatalf("export missing custom code: %q", exp.Body.String())
			}
		})
	}
}

func TestUninstallDynamicPackageKeepOrPurgeConfigBothDatabases(t *testing.T) {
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
	pkg := rp.Package{
		Manifest: sdk.Manifest{
			ID:                "example.uninstall",
			Name:              "Uninstall Test",
			Version:           "1.0.0",
			SettingsNamespace: "example.uninstall",
			MigrationVersion:  1,
			Permissions:       []string{"routes.admin", "database", "events", "webhooks"},
			Events:            []string{"character.create"},
			Settings: []sdk.SettingField{
				{Key: "api_key", Label: "API Key", Type: "secret"},
				{Key: "greeting", Label: "Greeting", Type: "string", Default: "hi"},
			},
		},
		Protocol:    1,
		Executables: map[string]string{runtime.GOOS + "/" + runtime.GOARCH: filepath.Base(exe)},
		Routes:      []rp.Route{{Method: "POST", Path: "/data", Access: "admin"}},
		Migrations: []rp.Migration{{
			Version:  1,
			MySQL:    []string{"CREATE TABLE IF NOT EXISTS {{prefix}}items (id BIGINT AUTO_INCREMENT PRIMARY KEY)"},
			Postgres: []string{"CREATE TABLE IF NOT EXISTS {{prefix}}items (id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY)"},
		}},
	}
	archive := pluginTestArchive(t, pkg, filepath.Base(exe), binary)

	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			defer f.app.dynamic.Close()

			install := func() *httptest.ResponseRecorder {
				return postPluginTestPackage(f, "/api/admin/plugin-packages/install", bytes.NewReader(archive), rp.Digest(archive), pkg.Manifest.Permissions)
			}
			webStatus(t, install(), 200)
			webStatus(t, f.call(3, "PATCH", "/api/admin/plugins/example.uninstall", map[string]bool{"enabled": true}), 200)

			// Verify removable flag differentiates dynamic vs built-in plugins.
			listResp := f.call(3, "GET", "/api/admin/plugins", nil)
			webStatus(t, listResp, 200)
			var listData struct {
				Plugins []struct {
					ID        string `json:"id"`
					Removable bool   `json:"removable"`
				} `json:"plugins"`
			}
			if err := json.Unmarshal(listResp.Body.Bytes(), &listData); err != nil {
				t.Fatal(err)
			}
			sawDyn, sawBuiltin := false, false
			for _, p := range listData.Plugins {
				if p.ID == "example.uninstall" {
					sawDyn = true
					if !p.Removable {
						t.Fatal("expected dynamic plugin removable=true")
					}
				}
				if p.ID == "wishingskin.invitations" {
					sawBuiltin = true
					if p.Removable {
						t.Fatal("expected built-in plugin removable=false")
					}
				}
			}
			if !sawDyn || !sawBuiltin {
				t.Fatalf("missing expected plugins in list: dyn=%v builtin=%v", sawDyn, sawBuiltin)
			}

			// Invalid keepConfig returns 400.
			webStatus(t, f.call(3, "DELETE", "/api/admin/plugin-packages/example.uninstall?keepConfig=invalid", nil), 400)

			// Save encrypted settings, write plugin_data, and attach a webhook.
			webStatus(t, f.call(3, "PATCH", "/api/admin/plugin-settings/example.uninstall", map[string]any{
				"api_key":  "secret-token-123",
				"greeting": "custom-hello",
			}), 200)
			webStatus(t, f.call(3, "POST", "/api/plugins/example.uninstall/data", map[string]string{}), 200)
			f.exec("INSERT INTO webhook_subscriptions(id,plugin_id,url,events_json,secret_json,enabled) VALUES(?,?,?,?,?,?)", "wh-test-1", "example.uninstall", "https://example.com/hook", `["character.create"]`, `{}`, true)

			// Uninstall with keepConfig=true -> reinstall preserves config & plugin_data.
			delKeep := f.call(3, "DELETE", "/api/admin/plugin-packages/example.uninstall?keepConfig=true", nil)
			webStatus(t, delKeep, 200)
			if !strings.Contains(delKeep.Body.String(), `"configKept":true`) {
				t.Fatalf("unexpected keepConfig=true response: %s", delKeep.Body.String())
			}
			webStatus(t, install(), 200)
			settingsAfterKeep := f.call(3, "GET", "/api/admin/plugin-settings/example.uninstall", nil)
			webStatus(t, settingsAfterKeep, 200)
			if !strings.Contains(settingsAfterKeep.Body.String(), "custom-hello") || !strings.Contains(settingsAfterKeep.Body.String(), `"api_key":true`) {
				t.Fatalf("expected preserved settings after keepConfig=true reinstall, got %s", settingsAfterKeep.Body.String())
			}
			var dataCount int
			if err := f.db.DB.QueryRow(f.db.Bind("SELECT COUNT(*) FROM plugin_data WHERE plugin_id=?"), "example.uninstall").Scan(&dataCount); err != nil || dataCount == 0 {
				t.Fatalf("expected plugin_data retained, count=%d err=%v", dataCount, err)
			}

			// Uninstall with keepConfig=false -> purges plugins row, plugin_data, checkpoint, webhooks (keeps plugin_migrations).
			delPurge := f.call(3, "DELETE", "/api/admin/plugin-packages/example.uninstall?keepConfig=false", nil)
			webStatus(t, delPurge, 200)
			if !strings.Contains(delPurge.Body.String(), `"configKept":false`) {
				t.Fatalf("unexpected keepConfig=false response: %s", delPurge.Body.String())
			}
			for _, check := range []struct {
				name  string
				query string
				arg   string
				want  int
			}{
				{"plugins", "SELECT COUNT(*) FROM plugins WHERE plugin_id=?", "example.uninstall", 0},
				{"plugin_data", "SELECT COUNT(*) FROM plugin_data WHERE plugin_id=?", "example.uninstall", 0},
				{"checkpoint", "SELECT COUNT(*) FROM settings WHERE setting_key=?", dynamicCheckpointKey("example.uninstall"), 0},
				{"webhooks", "SELECT COUNT(*) FROM webhook_subscriptions WHERE plugin_id=?", "example.uninstall", 0},
				{"migrations_kept", "SELECT COUNT(*) FROM plugin_migrations WHERE plugin_id=?", "example.uninstall", 1},
			} {
				var count int
				if err := f.db.DB.QueryRow(f.db.Bind(check.query), check.arg).Scan(&count); err != nil || count != check.want {
					t.Fatalf("%s count=%d want=%d err=%v", check.name, count, check.want, err)
				}
			}

			// Reinstall same package succeeds cleanly with default empty config.
			webStatus(t, install(), 200)
			settingsAfterPurge := f.call(3, "GET", "/api/admin/plugin-settings/example.uninstall", nil)
			webStatus(t, settingsAfterPurge, 200)
			if strings.Contains(settingsAfterPurge.Body.String(), "custom-hello") || !strings.Contains(settingsAfterPurge.Body.String(), `"api_key":false`) {
				t.Fatalf("expected clean defaults after keepConfig=false reinstall, got %s", settingsAfterPurge.Body.String())
			}
		})
	}
}

func TestInvitationListAndRevokeBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			webStatus(t, f.call(3, "PATCH", "/api/admin/registration", map[string]any{
				"mode":                    "invitation",
				"manualEmailVerification": true,
			}), 204)

			// Non-admin cannot list or revoke.
			webStatus(t, f.call(1, "GET", "/api/admin/plugins/invitations/codes", nil), 403)
			webStatus(t, f.call(1, "POST", "/api/admin/plugins/invitations/codes/"+tokenHash("REVOKE-ME-1")+"/revoke", nil), 403)

			// Create custom invitation code.
			webStatus(t, f.call(3, "POST", "/api/admin/plugins/invitations/codes", map[string]any{
				"customCode": "REVOKE-ME-1",
				"maxUses":    3,
				"hours":      24,
			}), 201)

			// Invalid limit / ID validation.
			webStatus(t, f.call(3, "GET", "/api/admin/plugins/invitations/codes?limit=0", nil), 400)
			webStatus(t, f.call(3, "GET", "/api/admin/plugins/invitations/codes?limit=51", nil), 400)
			webStatus(t, f.call(3, "POST", "/api/admin/plugins/invitations/codes/bad-id/revoke", nil), 404)

			// List returns code with no-store header and available status.
			listResp := f.call(3, "GET", "/api/admin/plugins/invitations/codes?limit=10", nil)
			webStatus(t, listResp, 200)
			if listResp.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("expected Cache-Control: no-store, got %q", listResp.Header().Get("Cache-Control"))
			}
			var listData struct {
				Total int64 `json:"total"`
				Codes []struct {
					ID            string `json:"id"`
					Code          string `json:"code"`
					Status        string `json:"status"`
					RemainingUses int    `json:"remainingUses"`
				} `json:"codes"`
			}
			if err := json.Unmarshal(listResp.Body.Bytes(), &listData); err != nil || len(listData.Codes) != 1 {
				t.Fatalf("unexpected list response: %s err=%v", listResp.Body.String(), err)
			}
			if listData.Codes[0].Code != "REVOKE-ME-1" || listData.Codes[0].Status != "available" || listData.Codes[0].RemainingUses != 3 {
				t.Fatalf("unexpected item: %+v", listData.Codes[0])
			}

			// Revoke returns 204, sets exhausted, blocks registration, and records admin event.
			webStatus(t, f.call(3, "POST", "/api/admin/plugins/invitations/codes/"+listData.Codes[0].ID+"/revoke", nil), 204)
			listAfter := f.call(3, "GET", "/api/admin/plugins/invitations/codes?limit=10", nil)
			webStatus(t, listAfter, 200)
			if !strings.Contains(listAfter.Body.String(), `"status":"exhausted"`) || !strings.Contains(listAfter.Body.String(), `"remainingUses":0`) {
				t.Fatalf("expected exhausted after revoke, got %s", listAfter.Body.String())
			}
			webStatus(t, f.call(0, "POST", "/api/auth/register", map[string]any{
				"email":      "revoked@example.com",
				"nickname":   "Revoked",
				"password":   "ValidPass1!",
				"invitation": "REVOKE-ME-1",
			}), 400)
			var auditCount int
			if err := f.db.DB.QueryRow(f.db.Bind("SELECT COUNT(*) FROM admin_events WHERE action='invitation.revoke' AND target_id=?"), listData.Codes[0].ID).Scan(&auditCount); err != nil || auditCount != 1 {
				t.Fatalf("expected invitation.revoke audit event, count=%d err=%v", auditCount, err)
			}
		})
	}
}

func TestCollectionAddItemAndHomepageFeaturedSourceBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f := newManagementApp(t, dialect)
			now := time.Now().Unix()
			hash1 := strings.Repeat("1", 64)
			rec1 := "cccccccccccccccccccccccccccccccc"
			f.exec("INSERT INTO textures(hash,name,kind,model,is_public,deleted) VALUES(?,?,?,?,?,?)", hash1, "col-skin", "skin", "default", true, false)
			f.exec("INSERT INTO texture_records(record_id,file_hash,owner_id,name,description,kind,model,is_public,deleted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)", rec1, hash1, 1, "Showcase Skin", "", "skin", "default", true, false, now)
			f.exec("INSERT INTO texture_metadata(record_id,category,tags,review_state,review_reason) VALUES(?,?,?,?,?)", rec1, "", "[]", "approved", "")

			colResp := f.call(3, "POST", "/api/admin/collections", map[string]any{
				"slug":       "featured-test",
				"title":      "Featured Test",
				"isFeatured": true,
			})
			webStatus(t, colResp, 201)
			var created struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(colResp.Body.Bytes(), &created); err != nil || created.ID == "" {
				t.Fatalf("create collection failed: %s err=%v", colResp.Body.String(), err)
			}

			// Non-admin forbidden.
			webStatus(t, f.call(1, "POST", "/api/admin/collections/"+created.ID+"/items", map[string]string{"recordId": rec1}), 403)
			// Invalid record id rejected.
			webStatus(t, f.call(3, "POST", "/api/admin/collections/"+created.ID+"/items", map[string]string{"recordId": "invalid"}), 400)

			// First add inserts and sets cover.
			add1 := f.call(3, "POST", "/api/admin/collections/"+created.ID+"/items", map[string]string{"recordId": rec1})
			webStatus(t, add1, 200)
			if !strings.Contains(add1.Body.String(), `"alreadyPresent":false`) {
				t.Fatalf("expected alreadyPresent:false, got %s", add1.Body.String())
			}

			// Second add is idempotent.
			add2 := f.call(3, "POST", "/api/admin/collections/"+created.ID+"/items", map[string]string{"recordId": rec1})
			webStatus(t, add2, 200)
			if !strings.Contains(add2.Body.String(), `"alreadyPresent":true`) {
				t.Fatalf("expected alreadyPresent:true, got %s", add2.Body.String())
			}

			// adminListCollections returns preview items metadata.
			listResp := f.call(3, "GET", "/api/admin/collections", nil)
			webStatus(t, listResp, 200)
			if !strings.Contains(listResp.Body.String(), `"Showcase Skin"`) || !strings.Contains(listResp.Body.String(), `"fileHash":"`+hash1+`"`) {
				t.Fatalf("expected item preview in admin collections list, got %s", listResp.Body.String())
			}

			// Homepage showcase block accepts featured_collections.
			webStatus(t, f.call(3, "PATCH", "/api/admin/homepage", homepageSettings{
				Background: homepageBackground{Overlay: 65},
				Blocks: []homepageBlock{{
					ID:      "col-showcase",
					Kind:    "showcase",
					Enabled: true,
					Title:   "精选合集",
					Source:  "featured_collections",
				}},
			}), 200)
		})
	}
}
