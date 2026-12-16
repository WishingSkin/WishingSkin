package httpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/webauthn"
)

func TestSummarizeUserAgent(t *testing.T) {
	cases := []struct {
		ua   string
		want string
	}{
		{"", "未知设备"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36", "Chrome · Windows"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36 Edg/124.0.0.0", "Edge · Windows"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:125.0) Gecko/20100101 Firefox/125.0", "Firefox · Linux"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 14_4) AppleWebKit/605.1.15 Version/17.4 Safari/605.1.15", "Safari · macOS"},
		{"HMCL/3.5.7", "HMCL 启动器"},
		{"PCL2/2.8.1", "PCL2 启动器"},
		{"BakaXL/3.0", "BakaXL 启动器"},
		{"authlib-injector/1.2.5", "authlib-injector"},
		{strings.Repeat("x", 60), strings.Repeat("x", 48) + "…"},
	}
	for _, tc := range cases {
		if got := summarizeUserAgent(tc.ua); got != tc.want {
			t.Fatalf("summarizeUserAgent(%q) = %q, want %q", tc.ua, got, tc.want)
		}
	}
}

func TestLimiterPeriodicSweepAndExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := &limiter{
		entries: map[string]bucket{},
		now:     func() time.Time { return now },
		max:     2,
		window:  time.Minute,
	}

	if !l.allowKey("user:1") || !l.allowKey("user:1") {
		t.Fatal("expected first two requests within window to be allowed")
	}
	if l.allowKey("user:1") {
		t.Fatal("expected third request to be rate-limited")
	}
	if ra := l.retryAfter("user:1"); ra <= 0 || ra > time.Minute {
		t.Fatalf("unexpected retryAfter: %v", ra)
	}

	// Single-key O(1) expiry works even before full periodic sweep triggers.
	now = now.Add(61 * time.Second)
	if !l.allowKey("user:1") {
		t.Fatal("expected key to reset after window elapsed")
	}
	if ra := l.retryAfter("user:1"); ra != 0 {
		t.Fatalf("expected retryAfter=0 when under limit, got %v", ra)
	}

	// Populate stale key before lastSweep window, then verify sweep removes it once sweep interval elapses.
	l.entries["stale:old"] = bucket{start: now.Add(-2 * time.Minute), count: 2}
	now = now.Add(20 * time.Second)
	_ = l.allowKey("user:fresh")
	if _, exists := l.entries["stale:old"]; exists {
		t.Fatal("expected periodic sweep to purge expired bucket")
	}

	l.reset("user:fresh")
	if _, exists := l.entries["user:fresh"]; exists {
		t.Fatal("expected reset to remove entry")
	}
}

// Synthetic CBOR/WebAuthn credential builders for testing the HTTP handlers without a browser authenticator.
func testCBORHead(major byte, val uint64) []byte {
	m := major << 5
	switch {
	case val < 24:
		return []byte{m | byte(val)}
	case val <= 0xff:
		return []byte{m | 24, byte(val)}
	case val <= 0xffff:
		out := []byte{m | 25, 0, 0}
		binary.BigEndian.PutUint16(out[1:], uint16(val))
		return out
	default:
		out := make([]byte, 5)
		out[0] = m | 26
		binary.BigEndian.PutUint32(out[1:], uint32(val))
		return out
	}
}

func testCBORBytes(b []byte) []byte { return append(testCBORHead(2, uint64(len(b))), b...) }
func testCBORText(s string) []byte { return append(testCBORHead(3, uint64(len(s))), s...) }
func testCBORInt(n int64) []byte {
	if n >= 0 {
		return testCBORHead(0, uint64(n))
	}
	return testCBORHead(1, uint64(-1-n))
}

func testEncodeCOSEEC2(pub *ecdsa.PublicKey) []byte {
	x, y := make([]byte, 32), make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	var out bytes.Buffer
	out.Write(testCBORHead(5, 5))
	out.Write(testCBORInt(1))
	out.Write(testCBORInt(2))
	out.Write(testCBORInt(3))
	out.Write(testCBORInt(webauthn.AlgES256))
	out.Write(testCBORInt(-1))
	out.Write(testCBORInt(1))
	out.Write(testCBORInt(-2))
	out.Write(testCBORBytes(x))
	out.Write(testCBORInt(-3))
	out.Write(testCBORBytes(y))
	return out.Bytes()
}

func makeSyntheticAttestation(t *testing.T, rpID, origin, challenge string, credID []byte, priv *ecdsa.PrivateKey) (string, string) {
	t.Helper()
	clientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.create",
		"challenge": challenge,
		"origin":    origin,
	})
	rpHash := sha256.Sum256([]byte(rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(0x01 | 0x04 | 0x40 | 0x08) // UP | UV | AT | BE
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], 1)
	auth.Write(sc[:])
	auth.Write(make([]byte, 16))
	var cl [2]byte
	binary.BigEndian.PutUint16(cl[:], uint16(len(credID)))
	auth.Write(cl[:])
	auth.Write(credID)
	auth.Write(testEncodeCOSEEC2(&priv.PublicKey))

	var att bytes.Buffer
	att.Write(testCBORHead(5, 2))
	att.Write(testCBORText("fmt"))
	att.Write(testCBORText("none"))
	att.Write(testCBORText("authData"))
	att.Write(testCBORBytes(auth.Bytes()))
	return base64.RawURLEncoding.EncodeToString(clientJSON), base64.RawURLEncoding.EncodeToString(att.Bytes())
}

func makeSyntheticAssertion(t *testing.T, rpID, origin, challenge string, signCount uint32, priv *ecdsa.PrivateKey) (string, string, string) {
	t.Helper()
	clientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.get",
		"challenge": challenge,
		"origin":    origin,
	})
	clientHash := sha256.Sum256(clientJSON)
	rpHash := sha256.Sum256([]byte(rpID))
	authData := make([]byte, 37)
	copy(authData[:32], rpHash[:])
	authData[32] = 0x01 | 0x04 // UP | UV
	binary.BigEndian.PutUint32(authData[33:37], signCount)
	signed := append(append([]byte{}, authData...), clientHash[:]...)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(clientJSON), base64.RawURLEncoding.EncodeToString(authData), base64.RawURLEncoding.EncodeToString(sig)
}

func TestPasskeyRegistrationLogin2FAAndOnboardingBothDatabases(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			f, mailbox := accessApp(t, dialect)
			webStatus(t, f.call(3, "PATCH", "/api/admin/registration", map[string]string{"mode": "open"}), 204)

			// 1. Register a brand-new user -> should flag securityOnboardingNeeded once verified and logged in.
			webStatus(t, f.call(0, "POST", "/api/auth/register", registrationBody("PasskeyUser@Example.test")), 201)
			verifyTok := mailbox.token()
			webStatus(t, f.call(0, "POST", "/api/auth/verify", map[string]string{"token": verifyTok}), 204)

			loginW := f.call(0, "POST", "/api/auth/login", map[string]string{"email": "passkeyuser@example.test", "password": "Register123!"})
			webStatus(t, loginW, 200)
			var session struct {
				User struct {
					ID                       int64 `json:"id"`
					SecurityOnboardingNeeded bool  `json:"securityOnboardingNeeded"`
				} `json:"user"`
				CSRFToken string `json:"csrfToken"`
			}
			if err := json.Unmarshal(loginW.Body.Bytes(), &session); err != nil || !session.User.SecurityOnboardingNeeded {
				t.Fatalf("expected securityOnboardingNeeded=true for newly registered user: %s (%v)", loginW.Body.String(), err)
			}
			cookie := loginW.Result().Cookies()[0]
			userCall := func(method, path string, body any) *httptest.ResponseRecorder {
				raw, _ := json.Marshal(body)
				r := httptest.NewRequest(method, "http://example.test"+path, bytes.NewReader(raw))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Origin", "http://example.test")
				r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/125.0.0.0 Safari/537.36")
				r.AddCookie(cookie)
				r.Header.Set("X-CSRF-Token", session.CSRFToken)
				w := httptest.NewRecorder()
				f.app.ServeHTTP(w, r)
				return w
			}

			// 2. Dismiss onboarding prompt -> me reflects dismissed state
			webStatus(t, userCall("POST", "/api/account/security/onboarding/dismiss", map[string]any{}), 204)
			meAfterDismiss := userCall("GET", "/api/auth/me", nil)
			webStatus(t, meAfterDismiss, 200)
			if strings.Contains(meAfterDismiss.Body.String(), `"securityOnboardingNeeded":true`) {
				t.Fatalf("expected onboarding dismissed in /me: %s", meAfterDismiss.Body.String())
			}

			// 3. Register optional ES256 Passkey without enabling 2FA by default
			optW := userCall("POST", "/api/account/passkeys/register/options", map[string]string{"currentPassword": "Register123!"})
			webStatus(t, optW, 200)
			var regOpts struct {
				ChallengeToken string `json:"challengeToken"`
				PublicKey      struct {
					Challenge string `json:"challenge"`
				} `json:"publicKey"`
			}
			if err := json.Unmarshal(optW.Body.Bytes(), &regOpts); err != nil || regOpts.ChallengeToken == "" {
				t.Fatalf("invalid passkey register options: %s", optW.Body.String())
			}
			priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			credIDBytes := []byte("ws-test-cred-id-01")
			credIDB64 := base64.RawURLEncoding.EncodeToString(credIDBytes)
			cData, attObj := makeSyntheticAttestation(t, "example.test", "http://example.test", regOpts.PublicKey.Challenge, credIDBytes, priv)
			finW := userCall("POST", "/api/account/passkeys/register/finish", map[string]any{
				"challengeToken": regOpts.ChallengeToken,
				"name":           "Desktop YubiKey",
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"response": map[string]any{
						"clientDataJSON":    cData,
						"attestationObject": attObj,
						"transports":        []string{"usb", "internal"},
					},
				},
			})
			webStatus(t, finW, 200)

			// Verify Passkey alone defaults twoFactorEnabled=false
			secW := userCall("GET", "/api/account/security", nil)
			webStatus(t, secW, 200)
			if !strings.Contains(secW.Body.String(), `"passkeyCount":1`) || !strings.Contains(secW.Body.String(), `"twoFactorEnabled":false`) {
				t.Fatalf("expected optional passkey with 2FA disabled by default: %s", secW.Body.String())
			}

			// 4. Passwordless login using Passkey creates session with loginMethod=passkey
			plOptW := f.call(0, "POST", "/api/auth/passkey/login/options", map[string]string{"email": "passkeyuser@example.test"})
			webStatus(t, plOptW, 200)
			var plOpts struct {
				ChallengeToken string `json:"challengeToken"`
				PublicKey      struct {
					Challenge string `json:"challenge"`
				} `json:"publicKey"`
			}
			_ = json.Unmarshal(plOptW.Body.Bytes(), &plOpts)
			acData, aAuth, aSig := makeSyntheticAssertion(t, "example.test", "http://example.test", plOpts.PublicKey.Challenge, 2, priv)
			plFinW := f.call(0, "POST", "/api/auth/passkey/login/finish", map[string]any{
				"challengeToken": plOpts.ChallengeToken,
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"response": map[string]any{
						"clientDataJSON":    acData,
						"authenticatorData": aAuth,
						"signature":         aSig,
					},
				},
			})
			webStatus(t, plFinW, 200)

			// Verify sessions list contains both password and passkey web sessions
			sessW := userCall("GET", "/api/account/sessions", nil)
			webStatus(t, sessW, 200)
			if !strings.Contains(sessW.Body.String(), `"loginMethod":"passkey"`) || !strings.Contains(sessW.Body.String(), `"loginMethod":"password"`) {
				t.Fatalf("expected both password and passkey sessions in device list: %s", sessW.Body.String())
			}

			// 5. Enable 2FA & set preferredSecondFactor=passkey; password login must challenge for Passkey 2FA
			webStatus(t, userCall("PATCH", "/api/account/security", map[string]any{
				"twoFactorEnabled":      true,
				"preferredSecondFactor": "passkey",
			}), 200)
			challW := f.call(0, "POST", "/api/auth/login", map[string]string{"email": "passkeyuser@example.test", "password": "Register123!"})
			webStatus(t, challW, 401)
			var challResp struct {
				TwoFactorRequired     bool   `json:"twoFactorRequired"`
				PreferredSecondFactor string `json:"preferredSecondFactor"`
				ChallengeToken        string `json:"challengeToken"`
			}
			if err := json.Unmarshal(challW.Body.Bytes(), &challResp); err != nil || !challResp.TwoFactorRequired || challResp.PreferredSecondFactor != "passkey" || challResp.ChallengeToken == "" {
				t.Fatalf("unexpected 2FA challenge payload: %s (%v)", challW.Body.String(), err)
			}

			// Attempting /api/auth/2fa/totp on Passkey-only account must be rejected (cannot bypass via empty TOTP)
			webStatus(t, f.call(0, "POST", "/api/auth/2fa/totp", map[string]string{"challengeToken": challResp.ChallengeToken, "code": "000000"}), 400)

			// Complete 2FA via Passkey
			pk2faOptW := f.call(0, "POST", "/api/auth/2fa/passkey/options", map[string]string{"challengeToken": challResp.ChallengeToken})
			webStatus(t, pk2faOptW, 200)
			var pk2faOpts struct {
				PasskeyChallengeToken string `json:"passkeyChallengeToken"`
				PublicKey             struct {
					Challenge string `json:"challenge"`
				} `json:"publicKey"`
			}
			_ = json.Unmarshal(pk2faOptW.Body.Bytes(), &pk2faOpts)
			ac2, aa2, as2 := makeSyntheticAssertion(t, "example.test", "http://example.test", pk2faOpts.PublicKey.Challenge, 3, priv)
			webStatus(t, f.call(0, "POST", "/api/auth/2fa/passkey/finish", map[string]any{
				"passkeyChallengeToken": pk2faOpts.PasskeyChallengeToken,
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"response": map[string]any{
						"clientDataJSON":    ac2,
						"authenticatorData": aa2,
						"signature":         as2,
					},
				},
			}), 200)

			// 6. Disabling 2FA requires password + Passkey step-up
			webStatus(t, userCall("PATCH", "/api/account/security", map[string]any{
				"twoFactorEnabled": false,
				"currentPassword":  "Register123!",
			}), 400)

			suOptW := userCall("POST", "/api/account/passkeys/verify/options", map[string]any{})
			webStatus(t, suOptW, 200)
			var suOpts struct {
				ChallengeToken string `json:"challengeToken"`
				PublicKey      struct {
					Challenge string `json:"challenge"`
				} `json:"publicKey"`
			}
			_ = json.Unmarshal(suOptW.Body.Bytes(), &suOpts)
			ac3, aa3, as3 := makeSyntheticAssertion(t, "example.test", "http://example.test", suOpts.PublicKey.Challenge, 4, priv)
			suFinW := userCall("POST", "/api/account/passkeys/verify/finish", map[string]any{
				"challengeToken": suOpts.ChallengeToken,
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"response": map[string]any{
						"clientDataJSON":    ac3,
						"authenticatorData": aa3,
						"signature":         as3,
					},
				},
			})
			webStatus(t, suFinW, 200)
			var suFin struct {
				StepUpToken string `json:"stepUpToken"`
			}
			_ = json.Unmarshal(suFinW.Body.Bytes(), &suFin)
			webStatus(t, userCall("PATCH", "/api/account/security", map[string]any{
				"twoFactorEnabled": false,
				"currentPassword":  "Register123!",
				"stepUpToken":      suFin.StepUpToken,
			}), 200)

			// 7. Device & game session revocation
			f.exec("INSERT INTO game_tokens(token_hash,client_token,user_id,profile_uuid,expires_at,ip_address,user_agent) VALUES(?,?,?,?,?,?,?)",
				tokenHash("game-tok-test"), "hmcl-client-token-12345678", session.User.ID, "", time.Now().Add(time.Hour).Unix(), "203.0.113.10", "HMCL/3.5.7")
			sessListW := userCall("GET", "/api/account/sessions", nil)
			webStatus(t, sessListW, 200)
			var sessList struct {
				WebSessions []webSessionView `json:"webSessions"`
				GameTokens  []gameTokenView  `json:"gameTokens"`
			}
			_ = json.Unmarshal(sessListW.Body.Bytes(), &sessList)
			if len(sessList.GameTokens) != 1 || sessList.GameTokens[0].DeviceLabel != "HMCL 启动器" {
				t.Fatalf("unexpected gameTokens: %+v", sessList.GameTokens)
			}
			webStatus(t, userCall("DELETE", "/api/account/sessions/game/"+sessList.GameTokens[0].ID, nil), 204)
			var revOther struct {
				Revoked int64 `json:"revoked"`
			}
			revOtherW := userCall("DELETE", "/api/account/sessions/web", nil)
			webStatus(t, revOtherW, 200)
			_ = json.Unmarshal(revOtherW.Body.Bytes(), &revOther)
			if revOther.Revoked < 1 {
				t.Fatalf("expected other web sessions revoked, got %d", revOther.Revoked)
			}

			// Current session remains valid after revoking others!
			webStatus(t, userCall("GET", "/api/auth/me", nil), 200)
		})
	}
}
