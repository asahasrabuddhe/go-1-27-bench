package pqsign_test

import (
	"crypto/mldsa"
	"crypto/x509"
	"testing"
	"time"

	pqsign "github.com/asahasrabuddhe/go-1-27-bench/05-mldsa"
)

// TestNewChainProducesAnMLDSACertificate builds a three level chain for every
// supported key kind and checks that crypto/x509 really signed with the
// algorithm the key implies. Nothing here is asserted from the release notes:
// the algorithm is read back off the parsed certificate.
func TestNewChainProducesAnMLDSACertificate(t *testing.T) {
	tests := []struct {
		name        string
		kind        pqsign.KeyKind
		wantPubAlgo x509.PublicKeyAlgorithm
		wantSigAlgo x509.SignatureAlgorithm
		wantPubSize int
	}{
		{"ML-DSA-44", pqsign.MLDSA44, x509.MLDSA, x509.MLDSA44, mldsa.MLDSA44PublicKeySize},
		{"ML-DSA-65", pqsign.MLDSA65, x509.MLDSA, x509.MLDSA65, mldsa.MLDSA65PublicKeySize},
		{"ML-DSA-87", pqsign.MLDSA87, x509.MLDSA, x509.MLDSA87, mldsa.MLDSA87PublicKeySize},
		{"ECDSA-P256", pqsign.ECDSAP256, x509.ECDSA, x509.ECDSAWithSHA256, 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chain, err := pqsign.NewChain(tc.kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain(%s): %v", tc.kind, err)
			}

			for _, c := range []struct {
				label string
				cert  *x509.Certificate
			}{
				{"root", chain.Root},
				{"intermediate", chain.Intermediate},
				{"leaf", chain.Leaf},
			} {
				if got := c.cert.PublicKeyAlgorithm; got != tc.wantPubAlgo {
					t.Errorf("%s public key algorithm = %v, want %v", c.label, got, tc.wantPubAlgo)
				}
				if got := c.cert.SignatureAlgorithm; got != tc.wantSigAlgo {
					t.Errorf("%s signature algorithm = %v, want %v", c.label, got, tc.wantSigAlgo)
				}
			}

			if tc.wantPubSize > 0 {
				pub, ok := chain.Leaf.PublicKey.(*mldsa.PublicKey)
				if !ok {
					t.Fatalf("leaf public key is %T, want *mldsa.PublicKey", chain.Leaf.PublicKey)
				}
				if got := len(pub.Bytes()); got != tc.wantPubSize {
					t.Errorf("leaf public key = %d bytes, want %d", got, tc.wantPubSize)
				}
			}

			t.Logf("CERTSIZE %s root=%d intermediate=%d leaf=%d served-chain=%d",
				tc.kind, len(chain.RootDER), len(chain.IntermediateDER),
				len(chain.LeafDER), chain.ServedChainSize())
		})
	}
}

// TestChainVerifies runs the full crypto/x509 path validation against the
// generated root. An ML-DSA leaf is worthless if x509.Certificate.Verify will
// not walk the chain, so this is checked rather than assumed.
func TestChainVerifies(t *testing.T) {
	tests := []pqsign.KeyKind{pqsign.MLDSA44, pqsign.MLDSA65, pqsign.MLDSA87, pqsign.ECDSAP256}

	for _, kind := range tests {
		t.Run(string(kind), func(t *testing.T) {
			chain, err := pqsign.NewChain(kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}

			intermediates := x509.NewCertPool()
			intermediates.AddCert(chain.Intermediate)

			chains, err := chain.Leaf.Verify(x509.VerifyOptions{
				DNSName:       "localhost",
				Roots:         chain.RootPool(),
				Intermediates: intermediates,
				CurrentTime:   pqsign.CertNotBefore.Add(24 * time.Hour),
				KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if len(chains) != 1 {
				t.Fatalf("Verify returned %d chains, want 1", len(chains))
			}
			if len(chains[0]) != 3 {
				t.Errorf("verified chain has %d certificates, want 3 (leaf, intermediate, root)", len(chains[0]))
			}
		})
	}
}

// TestChainRejectsATamperedLeaf confirms the intermediate's ML-DSA signature
// is actually being checked, by flipping a byte in the leaf's TBS section and
// requiring verification to fail.
func TestChainRejectsATamperedLeaf(t *testing.T) {
	for _, kind := range []pqsign.KeyKind{pqsign.MLDSA65, pqsign.ECDSAP256} {
		t.Run(string(kind), func(t *testing.T) {
			chain, err := pqsign.NewChain(kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}

			// CheckSignatureFrom is the exact check a verifier performs when
			// walking from leaf to intermediate.
			if err := chain.Leaf.CheckSignatureFrom(chain.Intermediate); err != nil {
				t.Fatalf("untouched leaf failed CheckSignatureFrom: %v", err)
			}

			tampered := *chain.Leaf
			tampered.RawTBSCertificate = append([]byte(nil), chain.Leaf.RawTBSCertificate...)
			tampered.RawTBSCertificate[len(tampered.RawTBSCertificate)/2] ^= 0x01

			if err := tampered.CheckSignatureFrom(chain.Intermediate); err == nil {
				t.Error("tampered leaf passed CheckSignatureFrom, want failure")
			}
		})
	}
}

// TestMLDSACertificateRoundTripsThroughPKCS8 checks that an ML-DSA private key
// survives x509.MarshalPKCS8PrivateKey and ParsePKCS8PrivateKey, which is what
// writing a key to disk and reading it back does.
func TestMLDSACertificateRoundTripsThroughPKCS8(t *testing.T) {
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

			der, err := x509.MarshalPKCS8PrivateKey(sk)
			if err != nil {
				t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
			}

			parsed, err := x509.ParsePKCS8PrivateKey(der)
			if err != nil {
				t.Fatalf("ParsePKCS8PrivateKey: %v", err)
			}
			got, ok := parsed.(*mldsa.PrivateKey)
			if !ok {
				t.Fatalf("parsed key is %T, want *mldsa.PrivateKey", parsed)
			}
			if !got.Equal(sk) {
				t.Error("round-tripped private key does not equal the original")
			}

			// PKCS#8 carries the 32 byte seed, not the expanded key, so the
			// encoding is far smaller than the public key it derives.
			t.Logf("PKCS8SIZE %s private-key-pkcs8=%d public-key=%d",
				tc.params, len(der), tc.params.PublicKeySize())
		})
	}
}

// TestCertificateSizeIsStableForMLDSA is the reason the chain builder pins the
// serial numbers and validity window: it makes the ML-DSA DER encodings byte
// for byte reproducible, so the sizes in SIZES.md mean something. ECDSA is
// deliberately excluded, since its DER signature length varies with the
// integer encodings of r and s.
func TestCertificateSizeIsStableForMLDSA(t *testing.T) {
	for _, kind := range []pqsign.KeyKind{pqsign.MLDSA44, pqsign.MLDSA65, pqsign.MLDSA87} {
		t.Run(string(kind), func(t *testing.T) {
			first, err := pqsign.NewChain(kind, "localhost")
			if err != nil {
				t.Fatalf("NewChain: %v", err)
			}
			for i := range 4 {
				next, err := pqsign.NewChain(kind, "localhost")
				if err != nil {
					t.Fatalf("NewChain (sample %d): %v", i, err)
				}
				if got, want := len(next.LeafDER), len(first.LeafDER); got != want {
					t.Errorf("sample %d leaf DER = %d bytes, want %d", i, got, want)
				}
				if got, want := next.ServedChainSize(), first.ServedChainSize(); got != want {
					t.Errorf("sample %d served chain = %d bytes, want %d", i, got, want)
				}
			}
		})
	}
}
