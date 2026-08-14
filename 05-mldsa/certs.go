package pqsign

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"time"
)

// KeyKind names the key algorithm a certificate chain is built from.
//
// The three ML-DSA parameter sets are the post-quantum options that go1.27rc1
// added to crypto/x509 and crypto/tls. ECDSA P-256 is here as the comparison
// arm: it is what the same chain costs today, so every size in SIZES.md has
// something to be a multiple of.
type KeyKind string

const (
	MLDSA44   KeyKind = "ML-DSA-44"
	MLDSA65   KeyKind = "ML-DSA-65"
	MLDSA87   KeyKind = "ML-DSA-87"
	ECDSAP256 KeyKind = "ECDSA-P256"
)

// AllKeyKinds is the set measured everywhere in this directory, ordered so
// tables read from smallest to largest and finish on the classical baseline.
var AllKeyKinds = []KeyKind{MLDSA44, MLDSA65, MLDSA87, ECDSAP256}

// Parameters returns the ML-DSA parameter set behind this kind. The second
// result is false for ECDSAP256, which has none.
func (k KeyKind) Parameters() (mldsa.Parameters, bool) {
	switch k {
	case MLDSA44:
		return mldsa.MLDSA44(), true
	case MLDSA65:
		return mldsa.MLDSA65(), true
	case MLDSA87:
		return mldsa.MLDSA87(), true
	default:
		return mldsa.Parameters{}, false
	}
}

// SignatureScheme returns the single TLS signature scheme a key of this kind
// can produce under TLS 1.3.
//
// crypto/tls derives exactly one scheme from an ML-DSA public key, because the
// parameter set fixes the codepoint. ECDSA P-256 maps to
// ECDSAWithP256AndSHA256; the SHA-1 variant crypto/tls also lists for ECDSA
// keys is disabled by default in go1.27rc1 and is not offered here.
func (k KeyKind) SignatureScheme() tls.SignatureScheme {
	switch k {
	case MLDSA44:
		return tls.MLDSA44
	case MLDSA65:
		return tls.MLDSA65
	case MLDSA87:
		return tls.MLDSA87
	default:
		return tls.ECDSAWithP256AndSHA256
	}
}

// SignatureSize returns the fixed signature length in bytes, or zero if the
// algorithm produces variable length signatures. ECDSA is variable because DER
// encodes r and s as minimal-length integers.
func (k KeyKind) SignatureSize() int {
	if params, ok := k.Parameters(); ok {
		return params.SignatureSize()
	}
	return 0
}

// PublicKeySize returns the fixed public key length in bytes, or zero if the
// algorithm has no single answer.
func (k KeyKind) PublicKeySize() int {
	if params, ok := k.Parameters(); ok {
		return params.PublicKeySize()
	}
	// Uncompressed P-256 point: 0x04 followed by two 32 byte coordinates.
	return 65
}

// generateKey returns a fresh private key of this kind as a crypto.Signer.
func (k KeyKind) generateKey() (crypto.Signer, error) {
	if params, ok := k.Parameters(); ok {
		sk, err := mldsa.GenerateKey(params)
		if err != nil {
			return nil, fmt.Errorf("generate %s key: %w", k, err)
		}
		return sk, nil
	}
	sk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate %s key: %w", k, err)
	}
	return sk, nil
}

// Certificate validity is pinned rather than derived from time.Now so that the
// DER encoding of an ML-DSA certificate is byte for byte reproducible. UTCTime
// and GeneralizedTime encode to different lengths either side of the year 2050,
// and a validity window that drifts with the clock would put noise into every
// size in SIZES.md.
var (
	// CertNotBefore is the start of the validity window on every generated
	// certificate.
	CertNotBefore = time.Date(2026, 8, 23, 0, 0, 0, 0, time.UTC)
	// CertNotAfter is the end of that window, one year later.
	CertNotAfter = CertNotBefore.AddDate(1, 0, 0)
)

// Serial numbers are pinned for the same reason: a random serial encodes to a
// variable number of DER bytes.
var (
	rootSerial         = big.NewInt(0x5041_5141_0000_0001)
	intermediateSerial = big.NewInt(0x5041_5141_0000_0002)
	leafSerial         = big.NewInt(0x5041_5141_0000_0003)
)

// Chain is a three level certificate hierarchy: a self-signed root, an issuing
// intermediate, and a server leaf.
//
// Three levels rather than two because that is what a real deployment looks
// like, and because chain depth is where ML-DSA's size cost compounds. A
// server presents the leaf and the intermediate on every connection; only the
// root stays in the client's trust store.
type Chain struct {
	Kind KeyKind

	Root         *x509.Certificate
	Intermediate *x509.Certificate
	Leaf         *x509.Certificate

	RootDER         []byte
	IntermediateDER []byte
	LeafDER         []byte

	// LeafKey is the server's private key. It is a crypto.Signer rather than a
	// concrete type so the handshake harness can wrap it and observe the
	// signing call.
	LeafKey crypto.Signer
}

// NewChain builds a fresh root, intermediate and leaf of the given kind. The
// leaf is issued for host, as both a DNS name and, when host resolves to a
// literal address, an IP SAN.
func NewChain(kind KeyKind, host string) (*Chain, error) {
	rootKey, err := kind.generateKey()
	if err != nil {
		return nil, err
	}
	interKey, err := kind.generateKey()
	if err != nil {
		return nil, err
	}
	leafKey, err := kind.generateKey()
	if err != nil {
		return nil, err
	}

	rootTmpl := &x509.Certificate{
		SerialNumber: rootSerial,
		Subject: pkix.Name{
			Organization: []string{"Ledger Systems"},
			CommonName:   "Ledger Systems PQ Root " + string(kind),
		},
		NotBefore:             CertNotBefore,
		NotAfter:              CertNotAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            1,
	}
	// A self-signed root: template and parent are the same certificate, and
	// the key signing it is the key it certifies.
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, rootKey.Public(), rootKey)
	if err != nil {
		return nil, fmt.Errorf("create %s root: %w", kind, err)
	}
	root, err := x509.ParseCertificate(rootDER)
	if err != nil {
		return nil, fmt.Errorf("parse %s root: %w", kind, err)
	}

	interTmpl := &x509.Certificate{
		SerialNumber: intermediateSerial,
		Subject: pkix.Name{
			Organization: []string{"Ledger Systems"},
			CommonName:   "Ledger Systems PQ Issuing CA " + string(kind),
		},
		NotBefore:             CertNotBefore,
		NotAfter:              CertNotAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, root, interKey.Public(), rootKey)
	if err != nil {
		return nil, fmt.Errorf("create %s intermediate: %w", kind, err)
	}
	inter, err := x509.ParseCertificate(interDER)
	if err != nil {
		return nil, fmt.Errorf("parse %s intermediate: %w", kind, err)
	}

	leafTmpl := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject: pkix.Name{
			Organization: []string{"Ledger Systems"},
			CommonName:   host,
		},
		NotBefore:             CertNotBefore,
		NotAfter:              CertNotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{host},
	}
	if ip := net.ParseIP(host); ip != nil {
		leafTmpl.IPAddresses = []net.IP{ip}
		leafTmpl.DNSNames = nil
	} else {
		// A loopback IP SAN as well, so the same leaf works whether a test
		// dials by name or by address.
		leafTmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, inter, leafKey.Public(), interKey)
	if err != nil {
		return nil, fmt.Errorf("create %s leaf: %w", kind, err)
	}
	leaf, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return nil, fmt.Errorf("parse %s leaf: %w", kind, err)
	}

	return &Chain{
		Kind:            kind,
		Root:            root,
		Intermediate:    inter,
		Leaf:            leaf,
		RootDER:         rootDER,
		IntermediateDER: interDER,
		LeafDER:         leafDER,
		LeafKey:         leafKey,
	}, nil
}

// RootPool returns a CertPool holding just this chain's root, for a client that
// trusts this hierarchy and nothing else.
func (c *Chain) RootPool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(c.Root)
	return pool
}

// ServedChainDER returns the DER blobs a server sends on the wire: the leaf
// first, then the intermediate. The root is not sent, because a client that
// does not already have it would gain nothing from a copy.
func (c *Chain) ServedChainDER() [][]byte {
	return [][]byte{c.LeafDER, c.IntermediateDER}
}

// ServedChainSize returns the total DER size of the certificates a server
// sends, excluding TLS framing.
func (c *Chain) ServedChainSize() int {
	return len(c.LeafDER) + len(c.IntermediateDER)
}

// TotalChainSize returns the DER size of all three certificates, including the
// root a client has to store.
func (c *Chain) TotalChainSize() int {
	return len(c.LeafDER) + len(c.IntermediateDER) + len(c.RootDER)
}
