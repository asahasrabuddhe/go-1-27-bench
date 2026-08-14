# NOTES: 05-mldsa

Phase A notes for post 6, `go-1-27-post-quantum-mldsa`. Everything below is
either read from `go1.27rc1` source under
`$(go1.27rc1 env GOROOT)/src/crypto/{mldsa,x509,tls}` or observed from a test
run in this directory. No number here is invented; every one is traceable to
a named test and a log line, per SIZES.md.

## What is built here

Four things, in four files:

- `manifest.go` / `manifest_test.go`: signs and verifies a release manifest
  (product, version, a list of build artefacts with digests and sizes), the
  shape of document a package manager or auto-updater checks before trusting
  a download. Uses ML-DSA context strings (`mldsa.Options.Context`) to keep a
  manifest signature from verifying as a token signature or vice versa; see
  `TestManifestContextIsBound`.
- `token.go` / `token_test.go`: issues and verifies a short-lived bearer
  token (issuer, subject, scopes, iat/exp), the shape of document an API
  gateway checks on every request. Two-part `<payload>.<signature>`
  structure, both base64url, no JOSE header, since the point is measuring
  ML-DSA signature cost, not JOSE compliance.
- `certs.go` / `certs_test.go`: builds a three-level x509 certificate chain
  (self-signed root, issuing intermediate, server leaf) for each of
  ML-DSA-44, ML-DSA-65, ML-DSA-87 and, as the comparison arm, ECDSA P-256.
  Validity window and serial numbers are pinned constants so the DER
  encoding of the ML-DSA certificates is byte-for-byte reproducible across
  runs (`TestCertificateSizeIsStableForMLDSA` asserts this).
- `handshake.go` / `handshake_test.go`: runs a real TLS 1.3 handshake over
  loopback TCP with each chain, confirms the signature scheme actually
  negotiated (see below for how, since `tls.ConnectionState` does not expose
  it directly), and measures handshake bytes with the shared
  `internal/countconn` helper.

All measured sizes are in `SIZES.md` in this directory, with the exact test
each figure came from.

## Test names to look for in `results/05-mldsa.txt`

Everything below is a `t.Logf` line inside a passing test, so it survives
into `results/05-mldsa.txt` when Phase B runs `go test -v ./05-mldsa/...`.

| Log tag | Test | What it records |
|---|---|---|
| `CERTSIZE` | `TestNewChainProducesAnMLDSACertificate` | root/intermediate/leaf/served-chain DER sizes |
| `PKCS8SIZE` | `TestMLDSACertificateRoundTripsThroughPKCS8` | PKCS#8 private key and public key sizes |
| `HANDSHAKE` | `TestHandshakeNegotiatesMLDSA` | negotiated scheme, curve, cipher suite, handshake and app-data byte counts |
| `HANDSHAKESPREAD` | `TestHandshakeBytesAreStable` | min/max handshake bytes across 5 samples, ML-DSA vs ECDSA stability |
| `TOKENSIZE` | `TestIssueAndVerifyToken` | token total size and its split between payload and signature |
| `HEADERSIZE` | `TestTokenSizeAgainstHeaderLimits` | Authorization header size against nginx/net-http defaults |
| `EXPECTEDERROR` | `TestHandshakeFailsWhenTheSchemeIsNotAllowed`, `TestMLDSARequiresTLS13` | exact error text for the two negative-control scenarios, see below |

No `Benchmark*` functions are defined in this directory. Every claim this
directory needs to support is a deterministic size or byte count, which
`t.Logf` inside an ordinary test captures adequately and without the
six-agents-on-14-cores contention problem that timing benchmarks have in
Phase A.

## How `TestHandshakeNegotiatesMLDSA` confirms the negotiated scheme

This needed more care than expected. `tls.ConnectionState` in go1.27rc1 has
no field naming the signature scheme used for `CertificateVerify` (I checked
the full struct in `common.go`; there is `CipherSuite`, `CurveID`,
`Version`, but nothing for the certificate signature algorithm). So
"confirm programmatically, do not assume" required building the proof from
three independent observations rather than reading one field:

1. What the client offered: captured from `tls.ClientHelloInfo.SignatureSchemes`
   inside the server's `GetCertificate` callback.
2. What the server was allowed to answer with: `tls.Certificate.SupportedSignatureAlgorithms`
   is set to a single-element slice, the one scheme `chain.Kind` implies.
   `crypto/tls`'s `selectSignatureScheme` (`auth.go`) intersects the client's
   offer with this list; with one element allowed, a successful handshake
   could not have picked anything else.
3. That the server's private key was actually invoked: a `recordingSigner`
   wraps `chain.LeafKey` and counts `Sign` calls. `TestHandshakeNegotiatesMLDSA`
   asserts exactly one call, which rules out the certificate being presented
   but never cryptographically used (which would happen if the connection
   fell back to session resumption or a cached state, neither of which
   applies here, but the check costs nothing and closes the gap).

Given (2) and a successful handshake, `HandshakeResult.NegotiatedSignatureScheme`
is `ServerAllowed[0]`. This is a sound derivation, not a guess: it only holds
because the constraint in (2) is real (crypto/tls enforces it) and the
handshake completed rather than falling back or failing.

## Discrepancies and things the post must not claim

1. **The BRIEF's assumption that ML-DSA tokens would blow an 8 KiB nginx
   header buffer is wrong, and I want to flag it loudly rather than quietly
   adjust the test.** I initially wrote `TestTokenSizeAgainstHeaderLimits` to
   assert the header *exceeds* 8192 bytes, expecting the "more interesting
   than the happy path" case. It failed: even ML-DSA-87, the largest
   parameter set, produces an Authorization header of 6378 bytes, comfortably
   under nginx's default `large_client_header_buffers 4 8k` limit. I fixed
   the test to assert what is actually true (fits, with headroom shrinking as
   the parameter set grows) rather than force the original expectation. The
   post should say ML-DSA bearer tokens fit under common reverse-proxy
   defaults, not that they don't. This is more interesting than either
   pre-formed expectation would have been: post-quantum signatures are usable
   as bearer tokens today, just with far less header budget left over than an
   ECDSA or Ed25519 token would leave (an ECDSA P-256 token's signature is
   roughly 70-72 bytes raw versus ML-DSA-87's 4627).

2. **TLS 1.2 with an ML-DSA certificate fails with `remote error: tls:
   internal error`, not the more specific message the source suggests.**
   `crypto/tls/handshake_client.go` (~line 1169) has an explicit check that
   returns `"tls: server's certificate uses ML-DSA, which requires TLS 1.3"`
   when the client parses a server certificate with an ML-DSA public key
   under TLS < 1.3. I expected `TestMLDSARequiresTLS13` to surface exactly
   that string. It did not: the server fails first. `isDisabledSignatureAlgorithm`
   in `common.go` (~line 1794) excludes `MLDSA44`/`65`/`87` for any version
   below TLS 1.3, so when both sides are pinned to TLS 1.2,
   `selectSignatureScheme` on the server finds no allowed signature scheme
   for the ServerKeyExchange before it ever gets to send its Certificate
   message, and the connection fails with an `internal_error` alert instead
   of the `illegal_parameter` alert the client-side check would have sent.
   The client-side message quoted above is real code and is reachable (it
   would fire if a client somehow received an ML-DSA certificate at TLS 1.2,
   e.g. via a version downgrade after the client already accepted the
   certificate), but it is not what actually happens in the straightforward
   "pin both sides to TLS 1.2" case this test uses. **The post must quote the
   error actually observed (`remote error: tls: internal error`), not the
   more specific string that exists in the source but was not what fired.**

3. **`tls.Certificate.SupportedSignatureAlgorithms` is doing real enforcement
   work in this directory's tests, not just documentation.** Constraining it
   to a single scheme is what makes `TestHandshakeFailsWhenTheSchemeIsNotAllowed`
   possible: pinning an ML-DSA-65 key to `[]tls.SignatureScheme{tls.MLDSA44}`
   (a scheme the key cannot produce, since ML-DSA parameter sets are not
   interchangeable) reliably fails the handshake with
   `remote error: tls: handshake failure`. Confirmed for three mismatched
   combinations (ML-DSA-65 pinned to ML-DSA-44, ML-DSA-65 pinned to ECDSA,
   ECDSA pinned to ML-DSA-65). This is the negative control for the "singleton
   constraint" trick used to confirm the positive case above; if a mismatched
   scheme quietly succeeded, the ServerAllowed[0] derivation in the positive
   test would prove nothing.

4. **The negotiated key-exchange curve is X25519MLKEM768 on every row of the
   handshake table, ML-DSA or not.** This is go1.27rc1's default TLS 1.3 key
   exchange preference (a hybrid classical/post-quantum group) and has
   nothing to do with which certificate signature algorithm is in play. Do
   not write a sentence that implies choosing an ML-DSA certificate is what
   brought post-quantum key exchange into the handshake; both the ECDSA and
   the ML-DSA rows in SIZES.md already used the ML-KEM hybrid before the
   certificate signature algorithm was ever considered. The interesting
   number is the delta this directory actually measured: the certificate
   signature scheme's contribution to handshake size, isolated by holding the
   key exchange constant across all four rows.

5. **ECDSA P-256 sizes are not a single number and the post must not quote
   one as if they were.** DER encodes the ECDSA `r` and `s` signature
   integers at minimal length; whichever integer's top bit happens to be set
   costs a padding byte. Across repeated runs the leaf certificate varied
   between 483 and 485 bytes, the served chain between 979 and 981, and the
   TLS 1.3 handshake total between 3980 and 3983. `TestHandshakeBytesAreStable`
   asserts the ML-DSA rows are exactly stable across five samples and does
   not make that assertion for ECDSA. Quote the ECDSA figures in SIZES.md as
   a range, or as the specific value from a specific test run, not as a fixed
   constant the way the ML-DSA figures can be.

6. **No release-note contradiction found for the happy path.** Everything in
   `crypto/mldsa`, `crypto/x509`'s ML-DSA support (OIDs
   `2.16.840.1.101.3.4.3.{17,18,19}` for 44/65/87, PKCS#8 seed-only private
   key encoding, `x509.MLDSA` public key algorithm), and `crypto/tls`'s
   `MLDSA44`/`MLDSA65`/`MLDSA87` signature scheme codepoints (`0x0904`,
   `0x0905`, `0x0906`) behaved exactly as the source comments describe. The
   two discrepancies above are both about which of several correctly
   documented code paths fires first under a specific negative scenario, not
   about the documented behaviour being wrong.

## Things I did not do, and why

- **No `Benchmark*` functions.** Every number this directory's post needs is
  a deterministic size (certificate DER bytes, handshake byte counts, token
  bytes), all of which are contention-immune per the Phase A brief and are
  captured as ordinary test assertions and `t.Logf` lines. Adding
  microbenchmarks for `Sign`/`Verify`/`GenerateKey` would only produce
  ns/op figures the brief says to discard in Phase A, for no sizes gained.
- **Did not edit `internal/countconn`.** It has everything this directory
  needed: `Conn.Reset()` to separate handshake bytes from the one
  application-data round trip measured after the handshake, and
  `Listener` used on the server side of `runHandshake` even though this
  directory's recorded byte counts are all taken client-side (chosen because
  the client is the side dialling out and therefore easier to wrap cleanly
  around `net.Dial`, and because a client-side count is what an
  operator measuring "bytes this connection cost me" would actually reach
  for). If a future directory wants server-side byte counts broken out
  from `Listener.Conns()`, that is available and untouched.
- **Did not attempt FIPS 140 mode.** `crypto/mldsa`'s package doc states ML-DSA
  is unavailable under the FIPS 140-3 Go Cryptographic Module v1.0.0 and
  available under v1.26.0+. This directory does not set `GODEBUG=fips140=on`
  or exercise that boundary; it is out of scope for a companion-repo
  benchmark and would need its own directory to do properly.
