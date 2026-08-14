// Package pqsign exercises the ML-DSA post-quantum signature scheme added to
// crypto/mldsa, crypto/x509 and crypto/tls in go1.27rc1.
//
// Three realistic use cases are covered:
//
//   - manifest.go: signing a release manifest, the kind of artefact a package
//     manager or an auto-updater checks before trusting a download.
//   - token.go: issuing and verifying a short-lived bearer token, the kind of
//     artefact an API gateway checks on every request.
//   - certs.go and handshake.go: an ML-DSA certificate chain issued through
//     crypto/x509, and a TLS 1.3 handshake that negotiates it, measured
//     against an ECDSA P-256 equivalent.
//
// Every size quoted in this package's tests is measured, not assumed. See
// NOTES.md and SIZES.md in this directory for the recorded numbers.
package pqsign

import (
	"bytes"
	"crypto/mldsa"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

// ManifestContext is the ML-DSA context string used when signing and
// verifying a release manifest. Context strings are how a single ML-DSA key
// can sign for more than one purpose without a signature for one purpose
// verifying as a signature for another; see TestManifestContextIsBound.
const ManifestContext = "ajitem.com/go-1-27-bench/05-mldsa/manifest/v1"

// Artifact describes one built asset in a release: its filename, its digest,
// and its size.
type Artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is the set of artefacts published for one release. It is the kind
// of document a package manager or auto-updater fetches, checks the signature
// on, and only then trusts the checksums inside it.
type Manifest struct {
	Product   string     `json:"product"`
	Version   string     `json:"version"`
	Released  time.Time  `json:"released"`
	Artifacts []Artifact `json:"artifacts"`
}

// SignedManifest is a Manifest together with the signature over it and the
// public key needed to check that signature. This is the document that
// actually gets published and fetched.
type SignedManifest struct {
	Manifest  Manifest `json:"manifest"`
	Algorithm string   `json:"algorithm"`
	PublicKey []byte   `json:"public_key"`
	Signature []byte   `json:"signature"`
}

// Sentinel errors returned by VerifyManifest. Each names a distinct failure so
// a caller, and a test, can tell a tampered manifest from a key mismatch from
// a mislabelled algorithm.
var (
	ErrSignature         = errors.New("pqsign: signature does not verify")
	ErrKeyMismatch       = errors.New("pqsign: public key does not match the key used to verify")
	ErrAlgorithmMismatch = errors.New("pqsign: algorithm label does not match the verification key")
)

// ManifestSigningBytes returns the canonical byte representation of m that
// gets signed and verified.
//
// Canonical here means: artefacts sorted by name, and the release timestamp
// normalised to UTC before formatting. Without this, a manifest that has been
// round-tripped through a database (which may reorder rows) or deserialised
// in a different timezone would stop verifying even though nothing was
// tampered with. See TestManifestSigningBytesAreCanonical.
func ManifestSigningBytes(m Manifest) ([]byte, error) {
	sorted := make([]Artifact, len(m.Artifacts))
	copy(sorted, m.Artifacts)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	canonical := struct {
		Product   string     `json:"product"`
		Version   string     `json:"version"`
		Released  string     `json:"released"`
		Artifacts []Artifact `json:"artifacts"`
	}{
		Product:   m.Product,
		Version:   m.Version,
		Released:  m.Released.UTC().Format("2006-01-02T15:04:05Z"),
		Artifacts: sorted,
	}

	buf, err := json.Marshal(canonical)
	if err != nil {
		return nil, fmt.Errorf("pqsign: marshal manifest for signing: %w", err)
	}
	return buf, nil
}

// SignManifest signs m with sk under ManifestContext and returns the signed
// document ready to publish.
func SignManifest(sk *mldsa.PrivateKey, m Manifest) (*SignedManifest, error) {
	msg, err := ManifestSigningBytes(m)
	if err != nil {
		return nil, err
	}
	sig, err := sk.Sign(nil, msg, &mldsa.Options{Context: ManifestContext})
	if err != nil {
		return nil, fmt.Errorf("pqsign: sign manifest: %w", err)
	}
	return &SignedManifest{
		Manifest:  m,
		Algorithm: sk.PublicKey().Parameters().String(),
		PublicKey: sk.PublicKey().Bytes(),
		Signature: sig,
	}, nil
}

// VerifyManifest checks that sm was signed by the holder of pk.
//
// It checks three things, distinctly, because a real client needs to
// distinguish them: that the public key embedded in sm actually is pk (a
// client with its own pinned key must not accept some other key's
// signature), that the embedded algorithm label matches pk's own parameters,
// and finally that the ML-DSA signature verifies over the canonical manifest
// bytes.
func VerifyManifest(pk *mldsa.PublicKey, sm *SignedManifest) error {
	if !bytes.Equal(sm.PublicKey, pk.Bytes()) {
		return ErrKeyMismatch
	}
	if sm.Algorithm != pk.Parameters().String() {
		return ErrAlgorithmMismatch
	}
	msg, err := ManifestSigningBytes(sm.Manifest)
	if err != nil {
		return err
	}
	if err := mldsa.Verify(pk, msg, sm.Signature, &mldsa.Options{Context: ManifestContext}); err != nil {
		return fmt.Errorf("%w: %v", ErrSignature, err)
	}
	return nil
}
