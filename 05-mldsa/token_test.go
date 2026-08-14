package pqsign_test

import (
	"crypto/mldsa"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	pqsign "github.com/asahasrabuddhe/go-1-27-bench/05-mldsa"
)

// issuedAt is fixed so token sizes are reproducible run to run.
var issuedAt = time.Date(2026, 8, 23, 11, 0, 0, 0, time.UTC)

func tokenClaims() pqsign.Claims {
	return pqsign.Claims{
		Issuer:    "auth.ledger.example",
		Subject:   "user:41f0c2a7",
		Scopes:    []string{"ledger:read", "ledger:write", "reports:read"},
		IssuedAt:  issuedAt.Unix(),
		ExpiresAt: issuedAt.Add(15 * time.Minute).Unix(),
	}
}

// TestIssueAndVerifyToken issues a bearer token under each parameter set and
// verifies it while it is still inside its validity window.
func TestIssueAndVerifyToken(t *testing.T) {
	tests := []struct {
		name   string
		params mldsa.Parameters
	}{
		{"ML-DSA-44", mldsa.MLDSA44()},
		{"ML-DSA-65", mldsa.MLDSA65()},
		{"ML-DSA-87", mldsa.MLDSA87()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sk, err := mldsa.GenerateKey(tc.params)
			if err != nil {
				t.Fatalf("GenerateKey: %v", err)
			}

			token, err := pqsign.IssueToken(sk, tokenClaims())
			if err != nil {
				t.Fatalf("IssueToken: %v", err)
			}
			if strings.Count(token, ".") != 1 {
				t.Fatalf("token %q does not have exactly one separator", token[:min(len(token), 40)])
			}

			got, err := pqsign.VerifyToken(sk.PublicKey(), token, issuedAt.Add(time.Minute))
			if err != nil {
				t.Fatalf("VerifyToken: %v", err)
			}
			if got.Subject != tokenClaims().Subject {
				t.Errorf("subject = %q, want %q", got.Subject, tokenClaims().Subject)
			}
			if len(got.Scopes) != len(tokenClaims().Scopes) {
				t.Errorf("scopes = %v, want %v", got.Scopes, tokenClaims().Scopes)
			}

			// The signature dominates the token. Record the split so the size
			// table in SIZES.md can be traced back to a test that ran.
			sigPart := token[strings.Index(token, ".")+1:]
			t.Logf("TOKENSIZE %s total=%d payload=%d signature-b64=%d signature-raw=%d",
				tc.params, len(token), strings.Index(token, "."), len(sigPart), tc.params.SignatureSize())
		})
	}
}

// TestVerifyTokenRejects walks the ways a token presented by a client can be
// invalid. Expiry is checked as well as the signature, because a valid
// signature over expired claims is still a rejected token.
func TestVerifyTokenRejects(t *testing.T) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	other, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("GenerateKey (other): %v", err)
	}

	valid, err := pqsign.IssueToken(sk, tokenClaims())
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	dot := strings.Index(valid, ".")
	payload, signature := valid[:dot], valid[dot+1:]

	// Re-sign an escalated claim set with an unrelated key, the shape of a
	// forgery attempt from somebody who never had the issuer's key.
	escalated := tokenClaims()
	escalated.Scopes = append(escalated.Scopes, "admin:all")
	forged, err := pqsign.IssueToken(other, escalated)
	if err != nil {
		t.Fatalf("IssueToken (forged): %v", err)
	}

	tests := []struct {
		name    string
		token   string
		now     time.Time
		wantErr error
	}{
		{
			name:    "empty string",
			token:   "",
			now:     issuedAt,
			wantErr: pqsign.ErrTokenMalformed,
		},
		{
			name:    "no separator",
			token:   payload + signature,
			now:     issuedAt,
			wantErr: pqsign.ErrTokenMalformed,
		},
		{
			name:    "payload is not base64url",
			token:   "not base64!." + signature,
			now:     issuedAt,
			wantErr: pqsign.ErrTokenMalformed,
		},
		{
			name:    "payload is not JSON",
			token:   base64.RawURLEncoding.EncodeToString([]byte("{oh dear")) + "." + signature,
			now:     issuedAt,
			wantErr: pqsign.ErrTokenMalformed,
		},
		{
			name:    "signature belongs to a different key",
			token:   forged,
			now:     issuedAt,
			wantErr: pqsign.ErrTokenSignature,
		},
		{
			name:    "claims edited, signature left alone",
			token:   base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"auth.ledger.example","sub":"user:root","scp":["admin:all"],"iat":1787914800,"exp":1787915700}`)) + "." + signature,
			now:     issuedAt,
			wantErr: pqsign.ErrTokenSignature,
		},
		{
			name:    "presented one second after expiry",
			token:   valid,
			now:     issuedAt.Add(15*time.Minute + time.Second),
			wantErr: pqsign.ErrTokenExpired,
		},
		{
			name:    "presented before it was issued",
			token:   valid,
			now:     issuedAt.Add(-time.Minute),
			wantErr: pqsign.ErrTokenNotYetValid,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pqsign.VerifyToken(sk.PublicKey(), tc.token, tc.now)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("VerifyToken error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestTokenSizeAgainstHeaderLimits records how big an ML-DSA bearer token is
// against the header budgets real servers enforce. This is the number that
// decides whether ML-DSA is usable as a token signature at all, so it is
// asserted rather than left as a remark.
//
// The result is smaller than it looks at first glance: even ML-DSA-87, the
// largest parameter set, produces an Authorization header under nginx's
// default 8 KiB large_client_header_buffers limit. Base64 overhead brings a
// 4627 byte raw signature to roughly 6.2 KB of header text, which still fits.
// This contradicts an intuition that ML-DSA tokens are unusable behind a
// default nginx config; they are not, though they leave far less headroom
// than an ECDSA or Ed25519 token would.
func TestTokenSizeAgainstHeaderLimits(t *testing.T) {
	// Common server defaults for the whole request header block.
	const (
		nginxLargeClientHeaderBuffer = 8 * 1024
		goMaxHeaderBytes             = 1 << 20
	)

	tests := []struct {
		name   string
		params mldsa.Parameters
	}{
		{"ML-DSA-44", mldsa.MLDSA44()},
		{"ML-DSA-65", mldsa.MLDSA65()},
		{"ML-DSA-87", mldsa.MLDSA87()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sk, err := mldsa.GenerateKey(tc.params)
			if err != nil {
				t.Fatalf("GenerateKey: %v", err)
			}
			token, err := pqsign.IssueToken(sk, tokenClaims())
			if err != nil {
				t.Fatalf("IssueToken: %v", err)
			}

			header := len("Authorization: Bearer ") + len(token) + len("\r\n")
			t.Logf("HEADERSIZE %s authorization-header=%d bytes (nginx default buffer %d, net/http default %d)",
				tc.params, header, nginxLargeClientHeaderBuffer, goMaxHeaderBytes)

			if header >= goMaxHeaderBytes {
				t.Errorf("header of %d bytes exceeds net/http DefaultMaxHeaderBytes %d",
					header, goMaxHeaderBytes)
			}
			// All three parameter sets fit under the 8 KiB nginx default.
			// If a future toolchain grows signatures enough for that to stop
			// being true, this test should be revisited rather than silently
			// keep passing on a now-false assumption.
			if header >= nginxLargeClientHeaderBuffer {
				t.Errorf("header of %d bytes no longer fits the %d byte nginx default; the size claim in README.md needs updating",
					header, nginxLargeClientHeaderBuffer)
			}
		})
	}
}
