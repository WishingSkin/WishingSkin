package webauthn

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
)

func encodeCBORBytes(b []byte) []byte {
	return append(encodeCBORHead(2, uint64(len(b))), b...)
}

func encodeCBORText(s string) []byte {
	return append(encodeCBORHead(3, uint64(len(s))), s...)
}

func encodeCBORInt(n int64) []byte {
	if n >= 0 {
		return encodeCBORHead(0, uint64(n))
	}
	return encodeCBORHead(1, uint64(-1-n))
}

func encodeCBORHead(major byte, val uint64) []byte {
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
	case val <= 0xffffffff:
		out := []byte{m | 26, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(out[1:], uint32(val))
		return out
	default:
		out := make([]byte, 9)
		out[0] = m | 27
		binary.BigEndian.PutUint64(out[1:], val)
		return out
	}
}

func encodeCOSEEC2(pub *ecdsa.PublicKey) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)
	var out bytes.Buffer
	out.Write(encodeCBORHead(5, 5))
	out.Write(encodeCBORInt(1))
	out.Write(encodeCBORInt(2))
	out.Write(encodeCBORInt(3))
	out.Write(encodeCBORInt(AlgES256))
	out.Write(encodeCBORInt(-1))
	out.Write(encodeCBORInt(1))
	out.Write(encodeCBORInt(-2))
	out.Write(encodeCBORBytes(x))
	out.Write(encodeCBORInt(-3))
	out.Write(encodeCBORBytes(y))
	return out.Bytes()
}

func encodeCOSERSA(pub *rsa.PublicKey) []byte {
	var out bytes.Buffer
	out.Write(encodeCBORHead(5, 4))
	out.Write(encodeCBORInt(1))
	out.Write(encodeCBORInt(3))
	out.Write(encodeCBORInt(3))
	out.Write(encodeCBORInt(AlgRS256))
	out.Write(encodeCBORInt(-1))
	out.Write(encodeCBORBytes(pub.N.Bytes()))
	out.Write(encodeCBORInt(-2))
	out.Write(encodeCBORBytes(big.NewInt(int64(pub.E)).Bytes()))
	return out.Bytes()
}

func encodeCOSEEd25519(pub ed25519.PublicKey) []byte {
	var out bytes.Buffer
	out.Write(encodeCBORHead(5, 4))
	out.Write(encodeCBORInt(1))
	out.Write(encodeCBORInt(1))
	out.Write(encodeCBORInt(3))
	out.Write(encodeCBORInt(AlgEdDSA))
	out.Write(encodeCBORInt(-1))
	out.Write(encodeCBORInt(6))
	out.Write(encodeCBORInt(-2))
	out.Write(encodeCBORBytes(pub))
	return out.Bytes()
}

func buildAttestationObject(rpID string, flags byte, signCount uint32, credID, coseKey []byte) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(flags)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], signCount)
	auth.Write(sc[:])
	auth.Write(make([]byte, 16)) // AAGUID
	var cl [2]byte
	binary.BigEndian.PutUint16(cl[:], uint16(len(credID)))
	auth.Write(cl[:])
	auth.Write(credID)
	auth.Write(coseKey)

	var att bytes.Buffer
	att.Write(encodeCBORHead(5, 2))
	att.Write(encodeCBORText("fmt"))
	att.Write(encodeCBORText("none"))
	att.Write(encodeCBORText("authData"))
	att.Write(encodeCBORBytes(auth.Bytes()))
	return att.Bytes()
}

func buildAssertionAuthData(rpID string, flags byte, signCount uint32) []byte {
	rpHash := sha256.Sum256([]byte(rpID))
	out := make([]byte, 37)
	copy(out[:32], rpHash[:])
	out[32] = flags
	binary.BigEndian.PutUint32(out[33:37], signCount)
	return out
}

func encodeClientDataJSON(typ, challenge, origin string) string {
	raw, _ := json.Marshal(clientData{
		Type:      typ,
		Challenge: challenge,
		Origin:    origin,
	})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func TestVerifyRegistrationAndAssertionAlgorithms(t *testing.T) {
	rpID := "skin.example.test"
	origin := "https://skin.example.test"
	originCheck := func(got string) bool { return got == origin }
	challenge := "test-challenge-abc123"
	credID := []byte("credential-id-001")

	t.Run("ES256", func(t *testing.T) {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		att := buildAttestationObject(rpID, flagUserPresent|flagUserVerified|flagAttestedData|flagBackupEligible, 1, credID, encodeCOSEEC2(&priv.PublicKey))
		reg, err := VerifyRegistration(rpID, originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, origin), base64.RawURLEncoding.EncodeToString(att))
		if err != nil {
			t.Fatalf("VerifyRegistration failed: %v", err)
		}
		if reg.Alg != AlgES256 || !reg.BackupEligible || !reg.UserVerified {
			t.Fatalf("unexpected registration metadata: %+v", reg)
		}

		clientB64 := encodeClientDataJSON("webauthn.get", challenge, origin)
		clientRaw, _ := decodeBase64URL(clientB64)
		clientHash := sha256.Sum256(clientRaw)
		authData := buildAssertionAuthData(rpID, flagUserPresent|flagUserVerified, 2)
		signed := append(append([]byte{}, authData...), clientHash[:]...)
		digest := sha256.Sum256(signed)
		sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		res, err := VerifyAssertion(rpID, originCheck, challenge, reg.PublicKeyCOSE, reg.Alg, reg.SignCount, clientB64, base64.RawURLEncoding.EncodeToString(authData), base64.RawURLEncoding.EncodeToString(sig))
		if err != nil || res.SignCount != 2 || !res.UserVerified {
			t.Fatalf("VerifyAssertion failed: %+v (%v)", res, err)
		}

		// Sign count regression detection
		authReplay := buildAssertionAuthData(rpID, flagUserPresent, 2)
		signedReplay := append(append([]byte{}, authReplay...), clientHash[:]...)
		digestReplay := sha256.Sum256(signedReplay)
		sigReplay, _ := ecdsa.SignASN1(rand.Reader, priv, digestReplay[:])
		if _, err := VerifyAssertion(rpID, originCheck, challenge, reg.PublicKeyCOSE, reg.Alg, 2, clientB64, base64.RawURLEncoding.EncodeToString(authReplay), base64.RawURLEncoding.EncodeToString(sigReplay)); !errors.Is(err, ErrClonedCredential) {
			t.Fatalf("expected ErrClonedCredential, got %v", err)
		}
	})

	t.Run("RS256", func(t *testing.T) {
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		att := buildAttestationObject(rpID, flagUserPresent|flagAttestedData, 0, credID, encodeCOSERSA(&priv.PublicKey))
		reg, err := VerifyRegistration(rpID, originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, origin), base64.RawURLEncoding.EncodeToString(att))
		if err != nil {
			t.Fatalf("VerifyRegistration failed: %v", err)
		}
		if reg.Alg != AlgRS256 {
			t.Fatalf("expected RS256, got %d", reg.Alg)
		}
		clientB64 := encodeClientDataJSON("webauthn.get", challenge, origin)
		clientRaw, _ := decodeBase64URL(clientB64)
		clientHash := sha256.Sum256(clientRaw)
		authData := buildAssertionAuthData(rpID, flagUserPresent, 0)
		signed := append(append([]byte{}, authData...), clientHash[:]...)
		digest := sha256.Sum256(signed)
		sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := VerifyAssertion(rpID, originCheck, challenge, reg.PublicKeyCOSE, reg.Alg, 0, clientB64, base64.RawURLEncoding.EncodeToString(authData), base64.RawURLEncoding.EncodeToString(sig)); err != nil {
			t.Fatalf("VerifyAssertion RS256 failed: %v", err)
		}
	})

	t.Run("EdDSA", func(t *testing.T) {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		att := buildAttestationObject(rpID, flagUserPresent|flagAttestedData, 0, credID, encodeCOSEEd25519(pub))
		reg, err := VerifyRegistration(rpID, originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, origin), base64.RawURLEncoding.EncodeToString(att))
		if err != nil {
			t.Fatalf("VerifyRegistration failed: %v", err)
		}
		clientB64 := encodeClientDataJSON("webauthn.get", challenge, origin)
		clientRaw, _ := decodeBase64URL(clientB64)
		clientHash := sha256.Sum256(clientRaw)
		authData := buildAssertionAuthData(rpID, flagUserPresent, 0)
		signed := append(append([]byte{}, authData...), clientHash[:]...)
		sig := ed25519.Sign(priv, signed)
		if _, err := VerifyAssertion(rpID, originCheck, challenge, reg.PublicKeyCOSE, reg.Alg, 0, clientB64, base64.RawURLEncoding.EncodeToString(authData), base64.RawURLEncoding.EncodeToString(sig)); err != nil {
			t.Fatalf("VerifyAssertion EdDSA failed: %v", err)
		}
	})

	t.Run("SecurityRejections", func(t *testing.T) {
		priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		att := buildAttestationObject(rpID, flagUserPresent|flagAttestedData, 0, credID, encodeCOSEEC2(&priv.PublicKey))
		attB64 := base64.RawURLEncoding.EncodeToString(att)

		if _, err := VerifyRegistration(rpID, originCheck, "wrong", encodeClientDataJSON("webauthn.create", challenge, origin), attB64); !errors.Is(err, ErrInvalidClientData) {
			t.Fatalf("expected ErrInvalidClientData, got %v", err)
		}
		if _, err := VerifyRegistration(rpID, originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, "https://evil.test"), attB64); !errors.Is(err, ErrOriginMismatch) {
			t.Fatalf("expected ErrOriginMismatch, got %v", err)
		}
		if _, err := VerifyRegistration("other.example", originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, origin), attB64); !errors.Is(err, ErrRPIDMismatch) {
			t.Fatalf("expected ErrRPIDMismatch, got %v", err)
		}
		reg, _ := VerifyRegistration(rpID, originCheck, challenge, encodeClientDataJSON("webauthn.create", challenge, origin), attB64)
		clientB64 := encodeClientDataJSON("webauthn.get", challenge, origin)
		authData := buildAssertionAuthData(rpID, flagUserPresent, 0)
		if _, err := VerifyAssertion(rpID, originCheck, challenge, reg.PublicKeyCOSE, reg.Alg, 0, clientB64, base64.RawURLEncoding.EncodeToString(authData), base64.RawURLEncoding.EncodeToString([]byte{1, 2, 3})); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
	})
}
