# NOTES: 07-testing-toolchain

Phase A only. No timings recorded anywhere in this directory; every number
that appears is a wall-clock offset from a `testing/synctest` fake clock
(deterministic by construction) or a static diagnostic/diff (deterministic
because nothing about it depends on the machine it ran on).

## What was built

1. `retry/` -- `retry.Client`, an HTTP POST/GET client with exponential
   backoff, jitter (off in every test, for determinism), `Retry-After`
   handling, a context-deadline-aware wait, and an `OnRetry` observability
   hook. `retry_test.go` is the centrepiece: it asserts the exact microsecond
   offset of every request against a `httptest.NewTestServer` inside a
   `testing/synctest` bubble, for ten upstream behaviours. Test names:
   `TestClientBackoffSchedule` (ten subtests), `TestClientTotalElapsed`,
   `TestClientContextDeadline` (three subtests), `TestClientOnRetryCallback`,
   `TestClientRetriesTransportErrors`, `TestPolicyDelay`,
   `TestPolicyDelayJitter`, `TestParseRetryAfter`, `TestIsRetryableStatus`.
2. `stdversion/toonew/` -- nested module, `go 1.21`, one function calling
   `slices.Concat` (Go 1.22). Vet fixture; not built by the parent module.
3. `jsonevents/demo/` -- nested module, one table-driven test with a
   deliberate failure, run with `go test -json` to capture `OutputType`
   values in the wild.
4. `modernize/sample/` -- nested module demonstrating four `go fix`
   modernisers on one small file (`any`, `minmax`, `slices`, `rangeint`).
5. `go doc -ex` and `go doc pkg@version` -- no dedicated source, captured
   directly against `strings.Builder` and `golang.org/x/sync/errgroup`.
6. `modtidy/sample/` -- nested module, `go.mod` with three separate `require`
   statements out of order plus one stale indirect requirement, tidied.
   `sample.go`/`sample_test.go` is a small errgroup-and-language fan-out
   (`FetchAll`) so the two direct dependencies stay real rather than
   decorative.

## Every release-note discrepancy found

### `stdversion` silently skips modules below go 1.21

Not something the release notes call out, and not something I'd have
predicted from the `-stdversion` flag's one-line description in
`go help test`. Read the analyzer's own source
(`golang.org/x/tools/go/analysis/passes/stdversion/stdversion.go`, `run`):

> Don't report diagnostics for modules marked before go1.21, since at that
> time the go directive wasn't clearly specified as a toolchain requirement.

Verified directly: the exact same `slices.Concat` call, in a module declaring
`go 1.20` instead of `go 1.21`, produces **no diagnostic and a zero exit
code** from `go vet ./...`. Not a weaker check. No check. The fixture in
`stdversion/toonew/` deliberately uses `go 1.21`, the lowest version at which
`stdversion` does anything at all.

**Post must not claim** that `stdversion` catches every "too new" stdlib
reference regardless of the module's declared Go version. It has a floor.

### `go doc -ex` does not inline example bodies; it only adds a pointer

Read literally, `-ex`'s help text ("Include executable examples.") sounds
like it expands example code inline wherever a documented symbol has one.
It does not. Two independent code paths in
`cmd/go/internal/doc/pkg.go` are involved:

- `exampleSummary`, gated on the package-level `showEx` bool (set by `-ex`),
  prints only a one-line pointer: `func ExampleBuilder()`.
- `findExamples`/`emitExample`, which prints the full body and the `Output:`
  comment, fires whenever the **queried symbol itself** starts with
  `Example...`, and is not gated by `-ex` at all.

So `go doc -ex strings.Builder` shows a pointer, not code, and
`go doc strings.ExampleBuilder` shows the full body with no `-ex` flag
needed. Verified both ways; see `captured/go-doc-ex.txt`.

**Post must not claim** that adding `-ex` to a `go doc` command makes example
source appear. It doesn't, for the query form most people reach for first
(documenting the parent symbol). It only appears when you name the example
function directly.

### `go doc pkg@version` cannot be served from the module cache alone

With the requested version's zip and `go.mod` already present in
`GOMODCACHE` (verified: `golang.org/x/sync@v0.20.0` was already downloaded
before this command ran), `go doc golang.org/x/sync/errgroup@v0.20.0` still
fails under `GOPROXY=off`:

```
doc: golang.org/x/sync/errgroup@v0.20.0: loading deprecation for golang.org/x/sync: module lookup disabled by GOPROXY=off
```

The `@version` form checks the module's deprecation status, and that check
hits the proxy regardless of what's cached locally. A plain `go doc pkg` (no
version) does not have this problem. Not a release-note claim exactly, but
worth flagging since "run this offline for a quick lookup" is the obvious use
case for `pkg@version` and it silently isn't fully offline-capable.

**Post must not claim** that `go doc pkg@version` works without network
access just because the module is already in the local cache.

### `httptest.Server`'s in-memory network does not fail a dial after `Close`

Not a release-note claim I set out to test, but a genuine trap I hit while
writing `TestClientRetriesTransportErrors`. The first version of that test
called `srv.Close()` on an `httptest.NewTestServer` before sending any
request, expecting the subsequent dial to fail immediately with a transport
error. Instead the whole `synctest.Test` call panicked:

```
panic: deadlock: all goroutines in bubble are blocked
```

Cause, read from `internal/nettest/listener.go`: `Listener.NewConn` does not
check whether the listener has been closed. It happily creates a connection
pair and queues the server side for `Accept`, but the server's `Serve` loop
already exited when `Close` ran, so nothing will ever call `Accept` again.
Both ends of the pipe then block on I/O forever, with no timer anywhere in
the picture to give the bubble's clock somewhere to go, which is exactly the
condition `synctest.Test` panics on rather than hanging silently.

Worked around by not using the in-memory server for this case at all: a
one-method stub `http.RoundTripper` that returns a canned error
synchronously, no goroutines, no network, is both simpler and closer to what
the test is actually about (a transport failure, independent of any
particular network implementation).

**Post must not claim** that closing an `httptest.NewTestServer` mid-flight
is a reliable way to simulate a transport failure inside a synctest bubble.
It is not; it is a reliable way to deadlock the bubble.

## What the post must not claim (summary)

- Not "stdversion catches every too-new stdlib use": it has a `go 1.21`
  floor below which it is silently inert.
- Not "`-ex` shows example code": it shows a pointer to the example, unless
  the example itself is the thing you asked `go doc` for.
- Not "`go doc pkg@version` works offline once the module is cached": it
  still needs the proxy for a deprecation check.
- Not "closing a test server simulates a broken connection": over the
  in-memory network it does not fail the next dial, it orphans it.
- No `ns/op` or wall-clock timing numbers anywhere in this directory except
  the fake-clock assertions in `retry_test.go`, which are exact by
  construction (`testing/synctest`'s clock only advances on request) and are
  not comparable to, or evidence about, real wall-clock performance.

## Things `internal/` might need but doesn't have

Nothing. This directory does not use `internal/countconn`; it has no need to
count bytes on a real connection since every HTTP scenario here runs over
`httptest.NewTestServer`'s in-memory network or a stub `RoundTripper`.
