package pqsign_test

import (
	"crypto"
	"crypto/tls"
	"slices"
	"strings"
	"testing"

	pqsign "github.com/asahasrabuddhe/go-1-27-bench/05-mldsa"
)

// TestHandshakeNegotiatesMLDSA is the central test of this directory. It runs a
// real TLS 1.3 handshake over a loopback socket and confirms, without assuming
// anything, that the server authenticated itself with the ML-DSA signature
// scheme the certificate implies.
//
// crypto/tls in go1.27rc1 does not expose the negotiated signature scheme on
// tls.ConnectionState, so the confirmation is built from three observations
// that together pin it down:
//
//  1. the client offered the scheme, read off the ClientHelloInfo the server's
//     GetCertificate callback receives;
//  2. the server was allowed exactly one scheme, via
//     tls.Certificate.SupportedSignatureAlgorithms, so a successful handshake
//     could not have selected anything else;
//  3. the server's private key was actually asked to sign once during the
//     handshake, recorded by a crypto.Signer wrapper around it.
func TestHandshakeNegotiatesMLDSA(t *testing.T) {
	tests := []struct {
		name       string
		kind       pqsign.KeyKind
		wantScheme tls.SignatureScheme
	}{
		{"ML-DSA-44", pqsign.MLDSA44, tls.MLDSA44},
		{"ML-DSA-65", pqsign.MLDSA65, tls.MLDSA65},
		{"ML-DSA-87", pqsign.MLDSA87, tls.MLDSA87},
		{"ECDSA-P256", pqsign.ECDSAP256, tls.ECDSAWithP256AndSHA256},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain, err := pqsign.NewChain(tc.kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}

			hs, err := pqsign.RunHandshake(chain)
			if err != nil {
				t.Fatalf("RunHandshake: %v", err)
			}

			if hs.Version != tls.VersionTLS13 {
				t.Errorf("negotiated version = %#04x, want TLS 1.3 (%#04x)", hs.Version, tls.VersionTLS13)
			}
			if !slices.Contains(hs.ClientOffered, tc.wantScheme) {
				t.Errorf("client did not offer %v; offered %v", tc.wantScheme, hs.ClientOffered)
			}
			if len(hs.ServerAllowed) != 1 || hs.ServerAllowed[0] != tc.wantScheme {
				t.Fatalf("server was allowed %v, want exactly [%v]", hs.ServerAllowed, tc.wantScheme)
			}
			if hs.NegotiatedSignatureScheme != tc.wantScheme {
				t.Errorf("negotiated signature scheme = %v, want %v",
					hs.NegotiatedSignatureScheme, tc.wantScheme)
			}
			if hs.SignerCalls != 1 {
				t.Errorf("server key was asked to sign %d times, want 1", hs.SignerCalls)
			}
			if hs.PeerCertificates != 2 {
				t.Errorf("client received %d certificates, want 2 (leaf and intermediate)", hs.PeerCertificates)
			}

			t.Logf("HANDSHAKE %s scheme=%v curve=%v suite=%#04x leaf=%d chain=%d written=%d read=%d total=%d app=%d",
				tc.kind, hs.NegotiatedSignatureScheme, hs.CurveID, hs.CipherSuite,
				hs.LeafDERBytes, hs.ServedChainBytes,
				hs.BytesWritten, hs.BytesRead, hs.BytesTotal, hs.AppBytesTotal)
		})
	}
}

// TestHandshakeSignerOptsAreDirectSigning records how crypto/tls asks an
// ML-DSA key to sign. ML-DSA has no pre-hash step in TLS, so crypto.SignMessage
// must reach the key with a zero hash and the full transcript as the message.
func TestHandshakeSignerOptsAreDirectSigning(t *testing.T) {
	tests := []struct {
		name     string
		kind     pqsign.KeyKind
		wantHash crypto.Hash
		wantSize int
	}{
		// Zero means "no pre-hashing": the key receives the message itself.
		{"ML-DSA-44", pqsign.MLDSA44, 0, 0},
		{"ML-DSA-65", pqsign.MLDSA65, 0, 0},
		{"ML-DSA-87", pqsign.MLDSA87, 0, 0},
		// ECDSA P-256 is pre-hashed with SHA-256, so the key sees 32 bytes.
		{"ECDSA-P256", pqsign.ECDSAP256, crypto.SHA256, 32},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain, err := pqsign.NewChain(tc.kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}
			hs, err := pqsign.RunHandshake(chain)
			if err != nil {
				t.Fatalf("RunHandshake: %v", err)
			}

			if hs.SignerHashFunc != tc.wantHash {
				t.Errorf("SignerOpts.HashFunc() = %v, want %v", hs.SignerHashFunc, tc.wantHash)
			}
			if tc.wantSize > 0 && hs.SignerMessageLen != tc.wantSize {
				t.Errorf("message handed to the key = %d bytes, want %d", hs.SignerMessageLen, tc.wantSize)
			}
			if tc.wantHash == 0 && hs.SignerMessageLen <= 64 {
				t.Errorf("message handed to the key = %d bytes; direct signing should hand over the whole transcript context, not a digest",
					hs.SignerMessageLen)
			}
			if got, want := hs.SignatureBytes, chain.Kind.SignatureSize(); want > 0 && got != want {
				t.Errorf("CertificateVerify signature = %d bytes, want %d", got, want)
			}
		})
	}
}

// TestHandshakeFailsWhenTheSchemeIsNotAllowed is the negative control for the
// singleton constraint used above. Pinning the server to a scheme its key
// cannot produce must break the handshake. If this passed, the positive test
// would prove nothing.
func TestHandshakeFailsWhenTheSchemeIsNotAllowed(t *testing.T) {
	tests := []struct {
		name         string
		kind         pqsign.KeyKind
		allow        []tls.SignatureScheme
		wantErrParts []string
	}{
		{
			name:         "ML-DSA-65 key pinned to ML-DSA-44",
			kind:         pqsign.MLDSA65,
			allow:        []tls.SignatureScheme{tls.MLDSA44},
			wantErrParts: []string{"handshake failure"},
		},
		{
			name:         "ML-DSA-65 key pinned to ECDSA",
			kind:         pqsign.MLDSA65,
			allow:        []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256},
			wantErrParts: []string{"handshake failure"},
		},
		{
			name:         "ECDSA key pinned to ML-DSA-65",
			kind:         pqsign.ECDSAP256,
			allow:        []tls.SignatureScheme{tls.MLDSA65},
			wantErrParts: []string{"handshake failure"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain, err := pqsign.NewChain(tc.kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}

			_, err = pqsign.RunHandshakeWith(chain, tc.allow)
			if err == nil {
				t.Fatal("handshake succeeded with a scheme the key cannot produce, want failure")
			}
			for _, part := range tc.wantErrParts {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not contain %q", err, part)
				}
			}
			t.Logf("EXPECTEDERROR %s: %v", tc.name, err)
		})
	}
}

// TestMLDSARequiresTLS13 records the version floor. ML-DSA has no TLS 1.2
// codepoint, so a TLS 1.2 server holding an ML-DSA certificate cannot
// authenticate at all. The exact error is captured because it is what an
// operator will see if they pin MaxVersion to 1.2 during a migration.
func TestMLDSARequiresTLS13(t *testing.T) {
	chain, err := pqsign.NewChain(pqsign.MLDSA65, "localhost")
	if err != nil {
		t.Fatalf("NewChain: %v", err)
	}

	_, err = pqsign.RunHandshakeAtVersion(chain, tls.VersionTLS12)
	if err == nil {
		t.Fatal("TLS 1.2 handshake with an ML-DSA certificate succeeded, want failure")
	}
	t.Logf("EXPECTEDERROR ML-DSA over TLS 1.2: %v", err)
}

// TestHandshakeBytesAreStable checks that repeated ML-DSA handshakes move the
// same number of bytes, which is what lets SIZES.md quote a single figure. The
// ECDSA arm is measured too but only its spread is reported, because DER
// encodes r and s with a variable number of bytes.
func TestHandshakeBytesAreStable(t *testing.T) {
	const samples = 5

	tests := []struct {
		name   string
		kind   pqsign.KeyKind
		stable bool
	}{
		{"ML-DSA-44", pqsign.MLDSA44, true},
		{"ML-DSA-65", pqsign.MLDSA65, true},
		{"ML-DSA-87", pqsign.MLDSA87, true},
		{"ECDSA-P256", pqsign.ECDSAP256, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain, err := pqsign.NewChain(tc.kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}

			var lo, hi int64
			for i := range samples {
				hs, err := pqsign.RunHandshake(chain)
				if err != nil {
					t.Fatalf("RunHandshake (sample %d): %v", i, err)
				}
				if i == 0 || hs.BytesTotal < lo {
					lo = hs.BytesTotal
				}
				if hs.BytesTotal > hi {
					hi = hs.BytesTotal
				}
			}

			t.Logf("HANDSHAKESPREAD %s samples=%d min=%d max=%d", tc.kind, samples, lo, hi)
			if tc.stable && lo != hi {
				t.Errorf("ML-DSA handshake bytes varied between %d and %d across %d runs; the fixed signature size should make this constant",
					lo, hi, samples)
			}
		})
	}
}
