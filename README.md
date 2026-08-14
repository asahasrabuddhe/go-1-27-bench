# go-1-27-bench

Runnable code and benchmarks for the Go 1.27 blog series on
[ajitem.com](https://ajitem.com/blog).

Everything here was built and measured against **`go1.27rc1`**, cut from
`release-branch.go1.27` on 18 June 2026. The release notes carried a draft
warning at the time of writing. Cross-version comparisons use **`go1.26.5`**
as the baseline.

The machine, toolchain versions and thermal caveats are recorded in
[`ENVIRONMENT.md`](./ENVIRONMENT.md). Posts in the series link to that file
rather than restating the hardware.

Raw benchmark output lives in [`results/`](./results). Those files are
committed exactly as the tooling emitted them and are never hand-edited. Every
number quoted in a post is traceable to a file in there. Where a benchmark
failed, the failure output is committed too.

## Requirements

```bash
go install golang.org/dl/go1.27rc1@latest && go1.27rc1 download
go install golang.org/dl/go1.26.5@latest  && go1.26.5 download
make tools   # installs benchstat
```

## Directories

| Directory | What it shows | Backs post | Run |
|---|---|---|---|
| [`01-generic-methods`](./01-generic-methods) | Generic methods on a repository type, the old package-level-function workaround beside the new form, generalised function type inference, the struct literal field selector change, and `math/rand/v2`'s generic `Rand.N`. Includes the interface method that still cannot declare type parameters, with the exact compiler error. | [Generic methods](https://ajitem.com/blog/go-1-27-generic-methods) | `go1.27rc1 test ./01-generic-methods/...` |
| [`02-json-v2`](./02-json-v2) | Marshal and unmarshal benchmarks across three payload shapes under 1.26 and rc1, plus what the v2 engine does and does not change about `encoding/json` semantics, plus a streaming `jsontext` redactor. | [json/v2](https://ajitem.com/blog/go-1-27-json-v2) | `make bench-json` |
| [`03-goroutine-leak`](./03-goroutine-leak) | Three leak fixtures, two the profiler detects and one it does not, with captured `goroutineleak` profile output and a service exposing `/debug/pprof/goroutineleak`. | [Goroutine leak profile](https://ajitem.com/blog/go-1-27-goroutine-leak-profile) | `go1.27rc1 test ./03-goroutine-leak/...` |
| [`04-allocation`](./04-allocation) | Allocation size sweep from 8 to 256 bytes under 1.26, rc1, and rc1 with `GOEXPERIMENT=nosizespecializedmalloc`, with binary sizes for each build. Also the `asynctimerchan` removal and `runtime/pprof` labels in traceback headers. | [Runtime and compiler](https://ajitem.com/blog/go-1-27-runtime-and-compiler) | `make bench-alloc` |
| [`05-mldsa`](./05-mldsa) | `crypto/mldsa` sign and verify, an ML-DSA certificate through `crypto/x509`, and a TLS 1.3 handshake negotiating `MLDSA65`, with certificate, chain and handshake byte counts against an ECDSA P-256 equivalent. | [Post-quantum ML-DSA](https://ajitem.com/blog/go-1-27-post-quantum-mldsa) | `go1.27rc1 test ./05-mldsa/...` |
| [`06-net-http`](./06-net-http) | RFC 9218 client priority handling and `DisableClientPriority`, automatic request body draining proven by a counting listener rather than asserted, and a server rejecting an oversized request via `MaxHeaderBytes`. | [net/http and testing](https://ajitem.com/blog/go-1-27-net-http-testing-toolchain) | `go1.27rc1 test ./06-net-http/...` |
| [`07-testing-toolchain`](./07-testing-toolchain) | A retry client tested with `synctest.Sleep` asserting the backoff schedule in wall clock, the `stdversion` vet check, `go test -json` `OutputType`, `go fix` moderniser diffs, `go doc -ex`, and a `go mod tidy` diff. | [net/http and testing](https://ajitem.com/blog/go-1-27-net-http-testing-toolchain) | `go1.27rc1 test ./07-testing-toolchain/...` |

The series introduction, which maps the release and orders an upgrade
checklist by risk, is at
[Introduction](https://ajitem.com/blog/go-1-27-introduction).

## Module layout

The root module declares `go 1.27`, because most directories use APIs that do
not exist in 1.26.

Two directories need the *same source* compiled by *both* toolchains, so they
carry nested modules declaring `go 1.26`:

- `02-json-v2/compare/`
- `04-allocation/compare/`

Nested modules are excluded from the parent automatically. Declaring `go 1.26`
does not opt those benchmarks out of the 1.27 changes they measure: the
`jsonv2` and `sizespecializedmalloc` experiments are compile-time
`GOEXPERIMENT` settings baked into the toolchain, not behaviour gated on the
go.mod language version. That was verified rather than assumed.

`GOTOOLCHAIN=local` is exported from the Makefile so that a version mismatch
fails rather than quietly fetching another toolchain and reporting its numbers.

## A harmless warning you will see

Any command using the `./...` pattern from the repo root (`go build ./...`,
`go list ./...`, `go test ./...`) prints this before doing anything else:

```
go: downloading go1.27.0 (darwin/arm64)
go: download go1.27.0 for darwin/arm64: toolchain not available
```

This is `go1.27rc1` comparing itself against the `go 1.27` directive in the
root `go.mod`: an rc sorts as older than the final release it precedes, so the
toolchain resolver decides it needs `go1.27.0` and tries to fetch it, before
`GOTOOLCHAIN=local` (set by the Makefile) stops it and the build proceeds with
the local rc toolchain anyway. It only appears on the whole-tree pattern,
never on a single package, and it does not affect the exit code or the
result. Confirmed by clearing the build cache and rebuilding: the message is
tied to walking the full module tree, not to anything stale.

## Running everything

```bash
make results
```

Run it with the machine otherwise idle. Concurrent work invalidates every
timing number produced.

## Layout of `results/`

One file per topic, named after the directory it came from. Cross-version
comparisons additionally write `-126.txt`, `-127.txt` and `-benchstat.txt`
variants.
