# Measured sizes: ML-DSA vs ECDSA P-256

All figures below are read directly from `t.Logf` output in this directory's
tests, run under `GOTOOLCHAIN=local go1.27rc1 test -v ./05-mldsa/...`. Nothing
here is estimated. Re-derive any of it with the grep command at the bottom of
this file.

ML-DSA figures are byte-exact and reproducible: `TestCertificateSizeIsStableForMLDSA`
and the ML-DSA arms of `TestHandshakeBytesAreStable` assert this directly. ECDSA
P-256 figures vary by a few bytes run to run, because DER encodes the `r` and
`s` signature integers at minimal length, and their leading bit occasionally
forces a padding byte. Where ECDSA varies, both a representative value and the
observed range are given.

## Certificate DER sizes (bytes)

Three-level chain (self-signed root, issuing intermediate, server leaf), one
year validity, pinned serials and timestamps so the DER encoding does not
drift with wall-clock time.

| Kind       | Root | Intermediate | Leaf | Served chain (leaf+intermediate) | Total (incl. root) |
|------------|-----:|-------------:|-----:|----------------------------------:|--------------------:|
| ML-DSA-44  | 4051 | 4090 | 4079 | 8169  | 12220 |
| ML-DSA-65  | 5580 | 5619 | 5608 | 11227 | 16807 |
| ML-DSA-87  | 7538 | 7577 | 7566 | 15143 | 22681 |
| ECDSA-P256 | 457  | 496  | 483–485 | 979–981 | 1436–1438 |

Delta against ECDSA P-256 (served chain, using the ECDSA midpoint of 980):

| Kind      | Served chain | vs ECDSA P-256 |
|-----------|-------------:|---------------:|
| ML-DSA-44 | 8169  | 8.3x  |
| ML-DSA-65 | 11227 | 11.5x |
| ML-DSA-87 | 15143 | 15.5x |

Source: `TestNewChainProducesAnMLDSACertificate` in `certs_test.go` (`CERTSIZE`
log lines).

## PKCS#8 private key size (bytes)

| Kind      | PKCS#8 private key | Public key |
|-----------|--------------------:|-----------:|
| ML-DSA-44 | 54 | 1312 |
| ML-DSA-65 | 54 | 1952 |
| ML-DSA-87 | 54 | 2592 |

The private key encoding is the 32 byte seed plus a small amount of ASN.1
framing, not the expanded key. It is the same size across all three parameter
sets. The public key, by contrast, scales with the parameter set and is
already larger than an entire ECDSA P-256 certificate for ML-DSA-44.

Source: `TestMLDSACertificateRoundTripsThroughPKCS8` in `certs_test.go`
(`PKCS8SIZE` log lines).

## TLS 1.3 handshake bytes on the wire

Measured client-side with `internal/countconn`, covering ClientHello through
the client's Finished message, before any application data. `written` and
`read` are from the client's perspective; `app` is one 24 byte ping/pong
round trip measured after `countconn.Conn.Reset()`, included to show that the
handshake, not steady-state traffic, carries ML-DSA's cost.

| Kind       | Scheme negotiated       | Curve | Client wrote | Client read | Handshake total | App round trip |
|------------|--------------------------|-------|--------------:|-------------:|------------------:|-----------------:|
| ML-DSA-44  | MLDSA44                  | X25519MLKEM768 | 1549 | 11970 | 13519 | 90 |
| ML-DSA-65  | MLDSA65                  | X25519MLKEM768 | 1549 | 15917 | 17466 | 90 |
| ML-DSA-87  | MLDSA87                  | X25519MLKEM768 | 1549 | 21151 | 22700 | 90 |
| ECDSA-P256 | ECDSAWithP256AndSHA256   | X25519MLKEM768 | 1549 | 2431–2433 | 3980–3983 | 90 |

The curve is X25519MLKEM768 (the hybrid post-quantum key exchange) on every
row, ML-DSA or not: it is go1.27rc1's default key-exchange preference and is
orthogonal to the certificate's signature algorithm. See NOTES.md for why this
matters.

Delta against ECDSA P-256 (using the ECDSA midpoint of 3981):

| Kind      | Handshake total | vs ECDSA P-256 |
|-----------|-----------------:|---------------:|
| ML-DSA-44 | 13519 | 3.4x |
| ML-DSA-65 | 17466 | 4.4x |
| ML-DSA-87 | 22700 | 5.7x |

The client write side (1549 bytes) does not change with the server's key
kind: it is the ClientHello, key share and Finished, none of which depend on
the certificate the server presents. All of the growth is in what the server
sends back, which is the certificate chain plus the CertificateVerify
signature.

Source: `TestHandshakeNegotiatesMLDSA` and `TestHandshakeBytesAreStable` in
`handshake_test.go` (`HANDSHAKE` and `HANDSHAKESPREAD` log lines).

## Bearer token sizes (base64url, two-part token)

Claims payload is fixed at 183 bytes (issuer, subject, three scopes, iat,
exp) across every parameter set, since it does not depend on the signing key.

| Kind      | Signature (raw) | Signature (base64url) | Total token | Authorization header |
|-----------|------------------:|------------------------:|-------------:|------------------------:|
| ML-DSA-44 | 2420 | 3227 | 3411 | 3435 |
| ML-DSA-65 | 3309 | 4412 | 4596 | 4620 |
| ML-DSA-87 | 4627 | 6170 | 6354 | 6378 |

All three fit inside nginx's default 8 KiB `large_client_header_buffers` and
well inside net/http's 1 MiB `DefaultMaxHeaderBytes`. See NOTES.md: this
contradicts an intuition that ML-DSA tokens are unusable as bearer tokens
behind stock reverse-proxy defaults. They are usable, with materially less
headroom than an ECDSA or Ed25519 token would leave.

Source: `TestIssueAndVerifyToken` and `TestTokenSizeAgainstHeaderLimits` in
`token_test.go` (`TOKENSIZE` and `HEADERSIZE` log lines).

## Reproducing these numbers

```
cd /Users/ajitem/go-1-27-bench-wt/05-mldsa
GOTOOLCHAIN=local go1.27rc1 test -v ./05-mldsa/... 2>&1 \
  | grep -E "CERTSIZE|PKCS8SIZE|HANDSHAKE |HANDSHAKESPREAD|TOKENSIZE|HEADERSIZE"
```
