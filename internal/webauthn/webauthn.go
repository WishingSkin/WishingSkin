package webauthn

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
)

const (
	AlgES256 = -7
	AlgEdDSA = -8
	AlgRS256 = -257
)

const (
	flagUserPresent    = 0x01
	flagUserVerified   = 0x04
	flagBackupEligible = 0x08
	flagBackupState    = 0x10
	flagAttestedData   = 0x40
)

var (
	ErrInvalidClientData = errors.New("invalid webauthn client data")
	ErrOriginMismatch    = errors.New("webauthn origin mismatch")
	ErrRPIDMismatch      = errors.New("webauthn rpIdHash mismatch")
	ErrInvalidAuthData   = errors.New("invalid webauthn authenticator data")
	ErrUnsupportedAlg    = errors.New("unsupported cose algorithm")
	ErrInvalidPublicKey  = errors.New("invalid cose public key")
	ErrInvalidSignature  = errors.New("invalid webauthn signature")
	ErrClonedCredential  = errors.New("webauthn sign counter regression")
)

type RegistrationResult struct {
	CredentialID   string
	PublicKeyCOSE  []byte
	Alg            int
	SignCount      uint32
	BackupEligible bool
	BackupState    bool
	UserVerified   bool
}

type AssertionResult struct {
	SignCount    uint32
	BackupState  bool
	UserVerified bool
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

func decodeBase64URL(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func verifyClientData(rawB64, expectedType, expectedChallenge string, originCheck func(string) bool) ([]byte, error) {
	raw, err := decodeBase64URL(rawB64)
	if err != nil || len(raw) == 0 || len(raw) > maxCBORBytes {
		return nil, ErrInvalidClientData
	}
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return nil, ErrInvalidClientData
	}
	if cd.Type != expectedType || cd.CrossOrigin {
		return nil, ErrInvalidClientData
	}
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(expectedChallenge)) != 1 {
		return nil, ErrInvalidClientData
	}
	if originCheck == nil || !originCheck(cd.Origin) {
		return nil, ErrOriginMismatch
	}
	return raw, nil
}

// VerifyRegistration validates an attestation response and extracts the credential ID and COSE public key.
func VerifyRegistration(rpID string, originCheck func(string) bool, expectedChallenge, clientDataJSONB64, attestationObjB64 string) (RegistrationResult, error) {
	if rpID == "" || expectedChallenge == "" {
		return RegistrationResult{}, ErrInvalidClientData
	}
	if _, err := verifyClientData(clientDataJSONB64, "webauthn.create", expectedChallenge, originCheck); err != nil {
		return RegistrationResult{}, err
	}
	attBytes, err := decodeBase64URL(attestationObjB64)
	if err != nil || len(attBytes) == 0 || len(attBytes) > maxCBORBytes {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	attVal, err := DecodeCBOR(attBytes)
	if err != nil {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	attMap, ok := attVal.(CBORMap)
	if !ok {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	authDataVal, ok := attMap.getStringKey("authData")
	if !ok {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	authData, ok := authDataVal.([]byte)
	if !ok || len(authData) < 55 {
		return RegistrationResult{}, ErrInvalidAuthData
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return RegistrationResult{}, ErrRPIDMismatch
	}
	flags := authData[32]
	if flags&flagUserPresent == 0 || flags&flagAttestedData == 0 {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	signCount := binary.BigEndian.Uint32(authData[33:37])

	// authData[37:53] is 16-byte AAGUID; authData[53:55] is credentialIdLength.
	credLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if credLen == 0 || credLen > 1024 || 55+credLen >= len(authData) {
		return RegistrationResult{}, ErrInvalidAuthData
	}
	credID := authData[55 : 55+credLen]
	coseSection := authData[55+credLen:]

	coseVal, rest, err := DecodeCBORPrefix(coseSection)
	if err != nil {
		return RegistrationResult{}, ErrInvalidPublicKey
	}
	coseLen := len(coseSection) - len(rest)
	coseBytes := make([]byte, coseLen)
	copy(coseBytes, coseSection[:coseLen])

	alg, _, err := parseCOSEPublicKey(coseVal)
	if err != nil {
		return RegistrationResult{}, err
	}

	return RegistrationResult{
		CredentialID:   base64.RawURLEncoding.EncodeToString(credID),
		PublicKeyCOSE:  coseBytes,
		Alg:            alg,
		SignCount:      signCount,
		BackupEligible: flags&flagBackupEligible != 0,
		BackupState:    flags&flagBackupState != 0,
		UserVerified:   flags&flagUserVerified != 0,
	}, nil
}

// VerifyAssertion validates an assertion signature against a stored COSE public key.
func VerifyAssertion(rpID string, originCheck func(string) bool, expectedChallenge string, storedKeyCOSE []byte, storedAlg int, storedSignCount uint32, clientDataJSONB64, authDataB64, signatureB64 string) (AssertionResult, error) {
	if rpID == "" || expectedChallenge == "" {
		return AssertionResult{}, ErrInvalidClientData
	}
	clientRaw, err := verifyClientData(clientDataJSONB64, "webauthn.get", expectedChallenge, originCheck)
	if err != nil {
		return AssertionResult{}, err
	}
	authData, err := decodeBase64URL(authDataB64)
	if err != nil || len(authData) < 37 || len(authData) > maxCBORBytes {
		return AssertionResult{}, ErrInvalidAuthData
	}
	sig, err := decodeBase64URL(signatureB64)
	if err != nil || len(sig) == 0 || len(sig) > 2048 {
		return AssertionResult{}, ErrInvalidSignature
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return AssertionResult{}, ErrRPIDMismatch
	}
	flags := authData[32]
	if flags&flagUserPresent == 0 {
		return AssertionResult{}, ErrInvalidAuthData
	}
	signCount := binary.BigEndian.Uint32(authData[33:37])

	coseVal, err := DecodeCBOR(storedKeyCOSE)
	if err != nil {
		return AssertionResult{}, ErrInvalidPublicKey
	}
	alg, pub, err := parseCOSEPublicKey(coseVal)
	if err != nil {
		return AssertionResult{}, err
	}
	if storedAlg != 0 && alg != storedAlg {
		return AssertionResult{}, ErrInvalidPublicKey
	}

	clientHash := sha256.Sum256(clientRaw)
	signed := make([]byte, len(authData)+len(clientHash))
	copy(signed, authData)
	copy(signed[len(authData):], clientHash[:])

	switch alg {
	case AlgES256:
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return AssertionResult{}, ErrInvalidPublicKey
		}
		digest := sha256.Sum256(signed)
		if !ecdsa.VerifyASN1(ecPub, digest[:], sig) {
			return AssertionResult{}, ErrInvalidSignature
		}
	case AlgRS256:
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return AssertionResult{}, ErrInvalidPublicKey
		}
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], sig); err != nil {
			return AssertionResult{}, ErrInvalidSignature
		}
	case AlgEdDSA:
		edPub, ok := pub.(ed25519.PublicKey)
		if !ok {
			return AssertionResult{}, ErrInvalidPublicKey
		}
		if !ed25519.Verify(edPub, signed, sig) {
			return AssertionResult{}, ErrInvalidSignature
		}
	default:
		return AssertionResult{}, ErrUnsupportedAlg
	}

	if (signCount != 0 || storedSignCount != 0) && signCount <= storedSignCount {
		return AssertionResult{}, ErrClonedCredential
	}

	return AssertionResult{
		SignCount:    signCount,
		BackupState:  flags&flagBackupState != 0,
		UserVerified: flags&flagUserVerified != 0,
	}, nil
}

func parseCOSEPublicKey(val any) (int, any, error) {
	m, ok := val.(CBORMap)
	if !ok {
		return 0, nil, ErrInvalidPublicKey
	}
	ktyV, ok := m.getIntKey(1)
	if !ok {
		return 0, nil, ErrInvalidPublicKey
	}
	kty, ok := asInt64(ktyV)
	if !ok {
		return 0, nil, ErrInvalidPublicKey
	}
	algV, ok := m.getIntKey(3)
	if !ok {
		return 0, nil, ErrInvalidPublicKey
	}
	alg64, ok := asInt64(algV)
	if !ok {
		return 0, nil, ErrInvalidPublicKey
	}
	alg := int(alg64)

	switch alg {
	case AlgES256:
		if kty != 2 {
			return 0, nil, ErrInvalidPublicKey
		}
		crvV, ok := m.getIntKey(-1)
		crv, okCrv := asInt64(crvV)
		if !ok || !okCrv || crv != 1 {
			return 0, nil, ErrInvalidPublicKey
		}
		xV, okX := m.getIntKey(-2)
		yV, okY := m.getIntKey(-3)
		xBytes, okXB := xV.([]byte)
		yBytes, okYB := yV.([]byte)
		if !okX || !okY || !okXB || !okYB || len(xBytes) != 32 || len(yBytes) != 32 {
			return 0, nil, ErrInvalidPublicKey
		}
		uncompressed := make([]byte, 65)
		uncompressed[0] = 0x04
		copy(uncompressed[1:33], xBytes)
		copy(uncompressed[33:65], yBytes)
		if _, err := ecdh.P256().NewPublicKey(uncompressed); err != nil {
			return 0, nil, ErrInvalidPublicKey
		}
		return alg, &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}, nil

	case AlgRS256:
		if kty != 3 {
			return 0, nil, ErrInvalidPublicKey
		}
		nV, okN := m.getIntKey(-1)
		eV, okE := m.getIntKey(-2)
		nBytes, okNB := nV.([]byte)
		eBytes, okEB := eV.([]byte)
		if !okN || !okE || !okNB || !okEB || len(nBytes) < 256 || len(eBytes) == 0 || len(eBytes) > 8 {
			return 0, nil, ErrInvalidPublicKey
		}
		n := new(big.Int).SetBytes(nBytes)
		eInt := new(big.Int).SetBytes(eBytes)
		if !eInt.IsInt64() || eInt.Int64() < 3 {
			return 0, nil, ErrInvalidPublicKey
		}
		e := int(eInt.Int64())
		if e%2 == 0 {
			return 0, nil, ErrInvalidPublicKey
		}
		return alg, &rsa.PublicKey{N: n, E: e}, nil

	case AlgEdDSA:
		if kty != 1 {
			return 0, nil, ErrInvalidPublicKey
		}
		crvV, ok := m.getIntKey(-1)
		crv, okCrv := asInt64(crvV)
		if !ok || !okCrv || crv != 6 {
			return 0, nil, ErrInvalidPublicKey
		}
		xV, okX := m.getIntKey(-2)
		xBytes, okXB := xV.([]byte)
		if !okX || !okXB || len(xBytes) != ed25519.PublicKeySize {
			return 0, nil, ErrInvalidPublicKey
		}
		return alg, ed25519.PublicKey(xBytes), nil

	default:
		return 0, nil, ErrUnsupportedAlg
	}
}
