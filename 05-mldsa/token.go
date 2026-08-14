package pqsign

import (
	"crypto/mldsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TokenContext is the ML-DSA context string used for bearer tokens. It is
// distinct from ManifestContext so a token signature and a manifest signature
// from the same key can never be swapped for one another; see
// TestManifestContextIsBound.
const TokenContext = "ajitem.com/go-1-27-bench/05-mldsa/token/v1"

// Claims is the payload of a bearer token: who it identifies, what it
// authorises, and when it is valid. This mirrors what a JWT access token
// carries, without pulling in a JWT library, since the point here is ML-DSA
// signing cost, not JOSE compliance.
type Claims struct {
	Issuer    string   `json:"iss"`
	Subject   string   `json:"sub"`
	Scopes    []string `json:"scp"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
}

// Sentinel errors returned by VerifyToken.
var (
	ErrTokenMalformed   = errors.New("pqsign: token is malformed")
	ErrTokenSignature   = errors.New("pqsign: token signature does not verify")
	ErrTokenExpired     = errors.New("pqsign: token has expired")
	ErrTokenNotYetValid = errors.New("pqsign: token is not yet valid")
)

// IssueToken signs claims with sk and returns a token in the form
// "<base64url payload>.<base64url signature>", the same two-part shape as a
// JWT with its header dropped, since the algorithm is implied by which key
// verifies it rather than declared inside the token.
func IssueToken(sk *mldsa.PrivateKey, claims Claims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("pqsign: marshal claims: %w", err)
	}
	sig, err := sk.Sign(nil, payload, &mldsa.Options{Context: TokenContext})
	if err != nil {
		return "", fmt.Errorf("pqsign: sign token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyToken checks token against pk and returns the claims it carries if the
// signature verifies and now falls inside the token's validity window.
func VerifyToken(pk *mldsa.PublicKey, token string, now time.Time) (*Claims, error) {
	dot := strings.IndexByte(token, '.')
	if dot < 0 {
		return nil, ErrTokenMalformed
	}
	payloadB64, sigB64 := token[:dot], token[dot+1:]

	payload, err := base64.RawURLEncoding.DecodeString(payloadB64)
	if err != nil {
		return nil, fmt.Errorf("%w: payload is not base64url: %v", ErrTokenMalformed, err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil {
		return nil, fmt.Errorf("%w: signature is not base64url: %v", ErrTokenMalformed, err)
	}

	var claims Claims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("%w: payload is not valid claims JSON: %v", ErrTokenMalformed, err)
	}

	if err := mldsa.Verify(pk, payload, sig, &mldsa.Options{Context: TokenContext}); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTokenSignature, err)
	}

	if now.Unix() < claims.IssuedAt {
		return nil, ErrTokenNotYetValid
	}
	if now.Unix() > claims.ExpiresAt {
		return nil, ErrTokenExpired
	}
	return &claims, nil
}
