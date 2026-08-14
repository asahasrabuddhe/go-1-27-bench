package pqsign_test

import (
	"crypto/mldsa"
	"errors"
	"strings"
	"testing"
	"time"

	pqsign "github.com/asahasrabuddhe/go-1-27-bench/05-mldsa"
)

// releaseFixture is the manifest used across the manifest tests. It is a
// plausible shape for a real release: a product name, a semantic version, a
// release timestamp, and one artefact per platform with its digest and size.
func releaseFixture() pqsign.Manifest {
	return pqsign.Manifest{
		Product:  "ledger-api",
		Version:  "v2.11.0",
		Released: time.Date(2026, 7, 4, 9, 30, 0, 0, time.UTC),
		Artifacts: []pqsign.Artifact{
			{
				Name:   "ledger-api_2.11.0_linux_amd64.tar.gz",
				SHA256: "6b1f5a0c3d9e4f2a8c7b0d1e5f3a9c2b4d6e8f0a1c3e5b7d9f1a3c5e7b9d1f3a",
				Size:   18_442_112,
			},
			{
				Name:   "ledger-api_2.11.0_darwin_arm64.tar.gz",
				SHA256: "0f2e4d6c8b0a9e7d5c3b1a9f7e5d3c1b0a8f6e4d2c0b8a6f4e2d0c8b6a4f2e0d",
				Size:   17_998_336,
			},
			{
				Name:   "ledger-api_2.11.0_linux_arm64.tar.gz",
				SHA256: "3c5e7a9b1d3f5a7c9e1b3d5f7a9c1e3b5d7f9a1c3e5b7d9f1a3c5e7b9d1f3a5c",
				Size:   17_612_800,
			},
		},
	}
}

// TestSignAndVerifyManifest signs a release manifest with each ML-DSA
// parameter set and verifies it against the pinned public key.
func TestSignAndVerifyManifest(t *testing.T) {
	tests := []struct {
		name          string
		params        mldsa.Parameters
		wantSignature int
	}{
		{"ML-DSA-44", mldsa.MLDSA44(), mldsa.MLDSA44SignatureSize},
		{"ML-DSA-65", mldsa.MLDSA65(), mldsa.MLDSA65SignatureSize},
		{"ML-DSA-87", mldsa.MLDSA87(), mldsa.MLDSA87SignatureSize},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sk, err := mldsa.GenerateKey(tc.params)
			if err != nil {
				t.Fatalf("GenerateKey(%s): %v", tc.params, err)
			}

			signed, err := pqsign.SignManifest(sk, releaseFixture())
			if err != nil {
				t.Fatalf("SignManifest: %v", err)
			}

			if got := len(signed.Signature); got != tc.wantSignature {
				t.Errorf("signature size = %d, want %d", got, tc.wantSignature)
			}
			if got, want := len(signed.PublicKey), tc.params.PublicKeySize(); got != want {
				t.Errorf("public key size = %d, want %d", got, want)
			}
			if signed.Algorithm != tc.params.String() {
				t.Errorf("algorithm = %q, want %q", signed.Algorithm, tc.params.String())
			}

			if err := pqsign.VerifyManifest(sk.PublicKey(), signed); err != nil {
				t.Errorf("VerifyManifest on an untouched manifest: %v", err)
			}
		})
	}
}

// TestVerifyManifestRejects covers every way a published manifest can fail to
// verify. Each case mutates one field of an otherwise valid signed manifest.
func TestVerifyManifestRejects(t *testing.T) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	other, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("GenerateKey (other): %v", err)
	}

	tests := []struct {
		name    string
		mutate  func(*pqsign.SignedManifest)
		verify  *mldsa.PublicKey
		wantErr error
	}{
		{
			name: "digest of one artefact swapped",
			mutate: func(sm *pqsign.SignedManifest) {
				sm.Manifest.Artifacts[0].SHA256 = strings.Repeat("a", 64)
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrSignature,
		},
		{
			name: "version bumped after signing",
			mutate: func(sm *pqsign.SignedManifest) {
				sm.Manifest.Version = "v2.11.1"
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrSignature,
		},
		{
			name: "artefact appended after signing",
			mutate: func(sm *pqsign.SignedManifest) {
				sm.Manifest.Artifacts = append(sm.Manifest.Artifacts, pqsign.Artifact{
					Name:   "ledger-api_2.11.0_windows_amd64.zip",
					SHA256: strings.Repeat("f", 64),
					Size:   19_001_344,
				})
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrSignature,
		},
		{
			name:    "verified against an unrelated key",
			mutate:  func(*pqsign.SignedManifest) {},
			verify:  other.PublicKey(),
			wantErr: pqsign.ErrKeyMismatch,
		},
		{
			name: "attacker substitutes their own key and signature",
			mutate: func(sm *pqsign.SignedManifest) {
				forged, err := pqsign.SignManifest(other, sm.Manifest)
				if err != nil {
					t.Fatalf("SignManifest (forged): %v", err)
				}
				sm.PublicKey = forged.PublicKey
				sm.Signature = forged.Signature
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrKeyMismatch,
		},
		{
			name: "algorithm label does not match the pinned key",
			mutate: func(sm *pqsign.SignedManifest) {
				sm.Algorithm = "ML-DSA-87"
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrAlgorithmMismatch,
		},
		{
			name: "signature truncated in transit",
			mutate: func(sm *pqsign.SignedManifest) {
				sm.Signature = sm.Signature[:len(sm.Signature)-1]
			},
			verify:  sk.PublicKey(),
			wantErr: pqsign.ErrSignature,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			signed, err := pqsign.SignManifest(sk, releaseFixture())
			if err != nil {
				t.Fatalf("SignManifest: %v", err)
			}
			tc.mutate(signed)

			err = pqsign.VerifyManifest(tc.verify, signed)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("VerifyManifest error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestManifestSigningBytesAreCanonical checks that the bytes fed to ML-DSA do
// not depend on artefact ordering or on the location attached to the release
// timestamp. Without this, a manifest that round-trips through a database or a
// JSON decoder can stop verifying for reasons that have nothing to do with
// tampering.
func TestManifestSigningBytesAreCanonical(t *testing.T) {
	base := releaseFixture()

	reordered := releaseFixture()
	reordered.Artifacts[0], reordered.Artifacts[2] = reordered.Artifacts[2], reordered.Artifacts[0]

	relocated := releaseFixture()
	relocated.Released = base.Released.In(time.FixedZone("IST", 5*3600+1800))

	tests := []struct {
		name string
		m    pqsign.Manifest
	}{
		{"artefacts in a different order", reordered},
		{"release time in a different zone", relocated},
	}

	want, err := pqsign.ManifestSigningBytes(base)
	if err != nil {
		t.Fatalf("ManifestSigningBytes(base): %v", err)
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pqsign.ManifestSigningBytes(tc.m)
			if err != nil {
				t.Fatalf("ManifestSigningBytes: %v", err)
			}
			if string(got) != string(want) {
				t.Errorf("signing bytes differ from the canonical form\n got: %s\nwant: %s", got, want)
			}
		})
	}
}

// TestManifestContextIsBound proves that the ML-DSA context string is part of
// the signature. A signature produced for the release-manifest context must
// not verify when checked under any other context, which is what stops a
// manifest signature being replayed as an auth token signature.
func TestManifestContextIsBound(t *testing.T) {
	sk, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	signed, err := pqsign.SignManifest(sk, releaseFixture())
	if err != nil {
		t.Fatalf("SignManifest: %v", err)
	}
	msg, err := pqsign.ManifestSigningBytes(signed.Manifest)
	if err != nil {
		t.Fatalf("ManifestSigningBytes: %v", err)
	}

	if err := mldsa.Verify(sk.PublicKey(), msg, signed.Signature,
		&mldsa.Options{Context: pqsign.ManifestContext}); err != nil {
		t.Fatalf("verify under the manifest context: %v", err)
	}

	for _, ctx := range []string{"", pqsign.TokenContext, "ajitem.com/release-manifest/v2"} {
		t.Run("context "+ctx, func(t *testing.T) {
			err := mldsa.Verify(sk.PublicKey(), msg, signed.Signature, &mldsa.Options{Context: ctx})
			if err == nil {
				t.Errorf("signature verified under context %q, want failure", ctx)
			}
		})
	}
}
