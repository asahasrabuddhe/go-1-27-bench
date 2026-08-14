# 05-mldsa

`crypto/mldsa`, the post-quantum ML-DSA signature scheme (FIPS 204), and its
integration into `crypto/x509` and `crypto/tls`, all new in `go1.27rc1`.

Backs post 6 in the Go 1.27 series:
[Post-quantum signatures with crypto/mldsa](https://ajitem.com/blog/go-1-27-post-quantum-mldsa).

## What this shows

- Signing and verifying two realistic documents with `crypto/mldsa` directly:
  a release manifest (`manifest.go`) and a short-lived bearer token
  (`token.go`), both using ML-DSA context strings to keep the two signature
  purposes from being interchangeable.
- An ML-DSA certificate chain (root, intermediate, leaf) issued and parsed
  through `crypto/x509` (`certs.go`), including a PKCS#8 private key
  round trip.
- A real TLS 1.3 handshake over loopback TCP that negotiates `MLDSA44`,
  `MLDSA65` or `MLDSA87`, with the negotiated scheme confirmed
  programmatically rather than assumed (`handshake.go`; see NOTES.md for how,
  since `tls.ConnectionState` does not expose the signature scheme directly).
- Certificate DER size, served-chain size, and TLS 1.3 handshake bytes on the
  wire, each measured for all three ML-DSA parameter sets against an ECDSA
  P-256 equivalent, so every figure has a baseline to be a multiple of.

Handshake and application byte counts are measured with this repository's
shared `internal/countconn` helper, not a reimplementation.

## Run it

From the repository root, with the toolchain pinned:

```
GOTOOLCHAIN=local go1.27rc1 test -v ./05-mldsa/...
```

Vet:

```
GOTOOLCHAIN=local go1.27rc1 vet ./05-mldsa/...
```

To see every measured size as it is produced:

```
GOTOOLCHAIN=local go1.27rc1 test -v ./05-mldsa/... 2>&1 \
  | grep -E "CERTSIZE|PKCS8SIZE|HANDSHAKE |HANDSHAKESPREAD|TOKENSIZE|HEADERSIZE"
```

No timing benchmarks are defined in this directory. Every claim it supports
is a deterministic size or byte count, all of which are recorded directly in
test output; see [SIZES.md](./SIZES.md).

## Measured sizes

Full detail, including how each figure was produced and why the ECDSA
figures are given as a range, is in [SIZES.md](./SIZES.md). Summary:

### Certificate DER sizes (bytes)

| Kind       | Leaf | Served chain (leaf+intermediate) | vs ECDSA P-256 |
|------------|-----:|-----------------------------------:|----------------:|
| ML-DSA-44  | 4079 | 8169  | 8.3x  |
| ML-DSA-65  | 5608 | 11227 | 11.5x |
| ML-DSA-87  | 7566 | 15143 | 15.5x |
| ECDSA-P256 | 483–485 | 979–981 | 1x (baseline) |

### TLS 1.3 handshake bytes (client-side, ClientHello through Finished)

| Kind       | Negotiated scheme | Handshake total | vs ECDSA P-256 |
|------------|---------------------|------------------:|----------------:|
| ML-DSA-44  | MLDSA44 | 13519 | 3.4x |
| ML-DSA-65  | MLDSA65 | 17466 | 4.4x |
| ML-DSA-87  | MLDSA87 | 22700 | 5.7x |
| ECDSA-P256 | ECDSAWithP256AndSHA256 | 3980–3983 | 1x (baseline) |

### Bearer token size (base64url, ML-DSA context-bound)

| Kind      | Signature (raw) | Total token | Authorization header |
|-----------|-------------------:|-------------:|------------------------:|
| ML-DSA-44 | 2420 | 3411 | 3435 |
| ML-DSA-65 | 3309 | 4596 | 4620 |
| ML-DSA-87 | 4627 | 6354 | 6378 |

All three fit under nginx's default 8 KiB header buffer and net/http's 1 MiB
`DefaultMaxHeaderBytes`. See NOTES.md for why this contradicts an initial
assumption in this directory's own test.

## Companion directory

[github.com/asahasrabuddhe/go-1-27-bench/tree/main/05-mldsa](https://github.com/asahasrabuddhe/go-1-27-bench/tree/main/05-mldsa)

See [NOTES.md](./NOTES.md) for what was built, every release-note discrepancy
hit while building it, and what the blog post must not claim.
