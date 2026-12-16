package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/credential"
)

func TestRandomSixDigitCodeAndHash(t *testing.T) {
	code, err := randomSixDigitCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 6 {
		t.Fatalf("code length = %d, want 6", len(code))
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			t.Fatalf("non-digit rune %q in %q", r, code)
		}
	}
	if emailChangeOldCodeHash(42, code) != emailChangeOldCodeHash(42, " "+code+" ") {
		t.Fatal("emailChangeOldCodeHash did not normalize whitespace")
	}
	if emailChangeOldCodeHash(42, code) == emailChangeOldCodeHash(43, code) {
		t.Fatal("emailChangeOldCodeHash collided across users")
	}
}

func TestEmailChangeWorkflowBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f, mailbox := accessApp(t, dialect)
			hash, err := credential.Hash("CurrentPass123!")
			if err != nil {
				t.Fatal(err)
			}
			f.exec("UPDATE users SET password_hash=?,password_method='ARGON2ID',password_salt='' WHERE id=1", hash)
			f.exec("INSERT INTO account_states(user_id,email_verified,verification_required) VALUES(1,TRUE,FALSE)")

			webStatus(t, f.call(0, "GET", "/api/account/email-change", nil), 401)
			webStatus(t, f.call(0, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "next@example.test"}), 401)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "WrongPass123!", "newEmail": "next@example.test"}), 400)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "1@EXAMPLE.TEST"}), 400)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "2@example.test"}), 409)

			// Domain policy enforcement
			webStatus(t, f.call(3, "PATCH", "/api/admin/registration", map[string]any{"mode": "open", "blockedEmailDomains": []string{"blocked.test"}}), 204)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "user@blocked.test"}), 400)

			// Stage 1: Request email change -> sends 6-digit code to old email
			w := f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "Updated@Example.test"})
			webStatus(t, w, 202)
			var reqRes struct {
				Stage              string `json:"stage"`
				PendingEmail       string `json:"pendingEmail"`
				ExpiresAt          int64  `json:"expiresAt"`
				OldVerifyExpiresAt int64  `json:"oldVerifyExpiresAt"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reqRes); err != nil || reqRes.Stage != "verify_old" || reqRes.PendingEmail != "Updated@Example.test" || reqRes.ExpiresAt <= time.Now().Unix() || reqRes.OldVerifyExpiresAt <= time.Now().Unix() {
				t.Fatalf("unexpected email-change response: %s (%v)", w.Body.String(), err)
			}
			oldCode := mailbox.lastAlertCode()
			if len(oldCode) != 6 || mailbox.alertCount() != 1 {
				t.Fatalf("expected 6-digit verification code sent to old email, alerts=%d code=%q", mailbox.alertCount(), oldCode)
			}
			mailbox.mu.Lock()
			if len(mailbox.messages) != 0 || mailbox.alerts[0].To != "1@example.test" {
				t.Fatalf("expected code sent only to old email before verify-old: messages=%+v alerts=%+v", mailbox.messages, mailbox.alerts)
			}
			mailbox.mu.Unlock()

			// GET status reflects verify_old stage
			statusResp := f.call(1, "GET", "/api/account/email-change", nil)
			webStatus(t, statusResp, 200)
			if !strings.Contains(statusResp.Body.String(), `"pendingEmail":"Updated@Example.test"`) || !strings.Contains(statusResp.Body.String(), `"stage":"verify_old"`) {
				t.Fatalf("unexpected GET status: %s", statusResp.Body.String())
			}

			// Stage 2: Wrong old-email code fails, right code advances to verify_new & mails new email
			webStatus(t, f.call(1, "POST", "/api/account/email-change/verify-old", map[string]string{"verifyMethod": "old_email", "code": "000000"}), 400)
			verifyOldResp := f.call(1, "POST", "/api/account/email-change/verify-old", map[string]string{"verifyMethod": "old_email", "code": oldCode})
			webStatus(t, verifyOldResp, 200)
			if !strings.Contains(verifyOldResp.Body.String(), `"stage":"verify_new"`) {
				t.Fatalf("expected verify_new stage: %s", verifyOldResp.Body.String())
			}

			mailbox.mu.Lock()
			if len(mailbox.messages) != 1 || mailbox.messages[0].To != "Updated@Example.test" || mailbox.messages[0].Purpose != "change-email" {
				t.Fatalf("unexpected mailbox messages: %+v", mailbox.messages)
			}
			token := strings.Split(mailbox.messages[0].Link, "=")[1]
			mailbox.mu.Unlock()

			// Cancel and confirm canceled token is rejected
			webStatus(t, f.call(1, "DELETE", "/api/account/email-change", nil), 204)
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 400)

			// Re-request, verify old email, and confirm new email
			clearMailLimits(f)
			f.app.totpLimit.entries = map[string]bucket{}
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "Final@Example.test"}), 202)
			oldCode = mailbox.lastAlertCode()
			webStatus(t, f.call(1, "POST", "/api/account/email-change/verify-old", map[string]string{"verifyMethod": "old_email", "code": oldCode}), 200)
			token = mailbox.token()

			// Insert game token to verify credential revocation on confirm
			f.exec("INSERT INTO game_tokens(token_hash,client_token,user_id,profile_uuid,expires_at) VALUES(?,?,?,?,?)", strings.Repeat("a", 64), "c1", 1, "", time.Now().Add(time.Hour).Unix())
			alertsBeforeConfirm := mailbox.alertCount()
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 204)
			// Token cannot be replayed
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 400)
			// Security alert delivered to previous email
			mailbox.mu.Lock()
			if len(mailbox.alerts) <= alertsBeforeConfirm || mailbox.alerts[len(mailbox.alerts)-1].To != "1@example.test" {
				t.Fatalf("expected security alert to old email after confirm, got %+v", mailbox.alerts)
			}
			mailbox.mu.Unlock()

			// Old session & game token revoked
			webStatus(t, f.call(1, "GET", "/api/auth/me", nil), 401)
			var gameTokens int
			if err := f.db.DB.QueryRow("SELECT COUNT(*) FROM game_tokens WHERE user_id=1").Scan(&gameTokens); err != nil || gameTokens != 0 {
				t.Fatalf("game tokens survived email change: %d (%v)", gameTokens, err)
			}

			// Old email fails, new email signs in and lets user enable TOTP for fallback test
			webStatus(t, f.call(0, "POST", "/api/auth/login", map[string]string{"email": "1@example.test", "password": "CurrentPass123!"}), 401)
			loginResp := f.call(0, "POST", "/api/auth/login", map[string]string{"email": "final@example.test", "password": "CurrentPass123!"})
			webStatus(t, loginResp, 200)
			var loginBody struct {
				CSRFToken string `json:"csrfToken"`
			}
			_ = json.Unmarshal(loginResp.Body.Bytes(), &loginBody)

			// Seed a fresh web session for fixture caller 1 so we can enable TOTP and test TOTP fallback
			f.exec("INSERT INTO web_sessions(token_hash,user_id,expires_at) VALUES(?,?,?)", tokenHash(strings.Repeat("0", 63)+"1"), 1, time.Now().Add(time.Hour).Unix())
			now := time.Now()
			f.app.totpNow = func() time.Time { return now }
			f.app.totpLimit.entries = map[string]bucket{}
			clearMailLimits(f)
			setupResp := f.call(1, "POST", "/api/account/totp/setup", map[string]string{"currentPassword": "CurrentPass123!"})
			webStatus(t, setupResp, 200)
			var setupData struct {
				Secret string `json:"secret"`
			}
			_ = json.Unmarshal(setupResp.Body.Bytes(), &setupData)
			webStatus(t, f.call(1, "POST", "/api/account/totp/enable", map[string]string{"code": totpCode(setupData.Secret, now.Unix()/30)}), 200)

			// TOTP fallback skips old-email code and dispatches confirm mail directly to new email
			now = now.Add(35 * time.Second)
			totpVerify := f.call(1, "POST", "/api/account/email-change", map[string]string{
				"currentPassword": "CurrentPass123!",
				"newEmail":        "Fallback@Example.test",
				"verifyMethod":    "totp",
				"totpCode":        totpCode(setupData.Secret, now.Unix()/30),
			})
			webStatus(t, totpVerify, 202)
			if !strings.Contains(totpVerify.Body.String(), `"stage":"verify_new"`) {
				t.Fatalf("expected verify_new via totp fallback: %s", totpVerify.Body.String())
			}
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": mailbox.token()}), 204)

			// Admin change email also sends security alert to previous email and logs audit event
			alertsBeforeAdmin := mailbox.alertCount()
			webStatus(t, f.call(3, "PATCH", "/api/admin/users/1", map[string]string{"newEmail": "2@example.test"}), 409)
			webStatus(t, f.call(3, "PATCH", "/api/admin/users/1", map[string]string{"newEmail": "adminset@example.test"}), 204)
			mailbox.mu.Lock()
			if len(mailbox.alerts) <= alertsBeforeAdmin || mailbox.alerts[len(mailbox.alerts)-1].To != "Fallback@Example.test" {
				t.Fatalf("expected security alert on admin email change, got %+v", mailbox.alerts)
			}
			mailbox.mu.Unlock()

			var auditCount int
			if err := f.db.DB.QueryRow("SELECT COUNT(*) FROM admin_events WHERE action='user.change_email' AND target_id='1'").Scan(&auditCount); err != nil || auditCount != 1 {
				t.Fatalf("missing user.change_email audit event: %d (%v)", auditCount, err)
			}
		})
	}
}
