package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/credential"
)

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
			webStatus(t, f.call(3, "PATCH", "/api/admin/registration", map[string]any{"blockedEmailDomains": []string{"blocked.test"}}), 204)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "user@blocked.test"}), 400)

			// Request email change
			w := f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "Updated@Example.test"})
			webStatus(t, w, 202)
			var reqRes struct {
				PendingEmail string `json:"pendingEmail"`
				ExpiresAt    int64  `json:"expiresAt"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reqRes); err != nil || reqRes.PendingEmail != "Updated@Example.test" || reqRes.ExpiresAt <= time.Now().Unix() {
				t.Fatalf("unexpected email-change response: %s (%v)", w.Body.String(), err)
			}

			mailbox.mu.Lock()
			if len(mailbox.messages) != 1 || mailbox.messages[0].To != "Updated@Example.test" || mailbox.messages[0].Purpose != "change-email" {
				t.Fatalf("unexpected mailbox messages: %+v", mailbox.messages)
			}
			token := strings.Split(mailbox.messages[0].Link, "=")[1]
			mailbox.mu.Unlock()

			// GET status reflects pending email
			statusResp := f.call(1, "GET", "/api/account/email-change", nil)
			webStatus(t, statusResp, 200)
			if !strings.Contains(statusResp.Body.String(), `"pendingEmail":"Updated@Example.test"`) {
				t.Fatalf("expected pendingEmail in GET status: %s", statusResp.Body.String())
			}

			// Cancel and confirm canceled token is rejected
			webStatus(t, f.call(1, "DELETE", "/api/account/email-change", nil), 204)
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 400)

			// Request again and confirm
			clearMailLimits(f)
			webStatus(t, f.call(1, "POST", "/api/account/email-change", map[string]string{"currentPassword": "CurrentPass123!", "newEmail": "Final@Example.test"}), 202)
			token = mailbox.token()

			// Insert game token to verify credential revocation on confirm
			f.exec("INSERT INTO game_tokens(token_hash,client_token,user_id,profile_uuid,expires_at) VALUES(?,?,?,?,?)", strings.Repeat("a", 64), "c1", 1, "", time.Now().Add(time.Hour).Unix())
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 204)
			// Token cannot be replayed
			webStatus(t, f.call(0, "POST", "/api/auth/email-change/confirm", map[string]string{"token": token}), 400)
			// Old session & game token revoked
			webStatus(t, f.call(1, "GET", "/api/auth/me", nil), 401)
			var gameTokens int
			if err := f.db.DB.QueryRow("SELECT COUNT(*) FROM game_tokens WHERE user_id=1").Scan(&gameTokens); err != nil || gameTokens != 0 {
				t.Fatalf("game tokens survived email change: %d (%v)", gameTokens, err)
			}

			// Can sign in with new email, old email fails
			webStatus(t, f.call(0, "POST", "/api/auth/login", map[string]string{"email": "1@example.test", "password": "CurrentPass123!"}), 401)
			webStatus(t, f.call(0, "POST", "/api/auth/login", map[string]string{"email": "final@example.test", "password": "CurrentPass123!"}), 200)

			// Admin change email
			webStatus(t, f.call(3, "PATCH", "/api/admin/users/1", map[string]string{"newEmail": "2@example.test"}), 409)
			webStatus(t, f.call(3, "PATCH", "/api/admin/users/1", map[string]string{"newEmail": "adminset@example.test"}), 204)
			webStatus(t, f.call(0, "POST", "/api/auth/login", map[string]string{"email": "adminset@example.test", "password": "CurrentPass123!"}), 200)

			var auditCount int
			if err := f.db.DB.QueryRow("SELECT COUNT(*) FROM admin_events WHERE action='user.change_email' AND target_id='1'").Scan(&auditCount); err != nil || auditCount != 1 {
				t.Fatalf("missing user.change_email audit event: %d (%v)", auditCount, err)
			}
		})
	}
}
