# 07-testing-toolchain

Six runnable pieces of go1.27rc1's testing and toolchain surface: the
`testing/synctest` package's `Sleep`, `net/http/httptest`'s `NewTestServer`,
the `stdversion` vet check, `go test -json`'s `OutputType` field, the `go fix`
modernisers, `go doc -ex` and `go doc pkg@version`, and `go mod tidy`
consolidating scattered `require` blocks.

Backs
[post 7](https://ajitem.com/blog/go-1-27-net-http-testing-toolchain), a
survey covering both this directory and
[06-net-http](../06-net-http). This directory is the testing and toolchain
half.

See [`../ENVIRONMENT.md`](../ENVIRONMENT.md) for the machine and toolchain
versions. Every command below assumes:

```sh
export GOTOOLCHAIN=local
export PATH="$PATH:$(go env GOPATH)/bin"
```

and is run from the repository root unless a `cd` is shown.

## 1. Retry client with an exact backoff schedule (`retry/`)

The centrepiece. `retry.Client` retries a POST against a flaky upstream on an
exponential backoff schedule, honouring `Retry-After` when the policy asks for
it. `retry/retry_test.go` drives it against `httptest.NewTestServer` inside a
`testing/synctest` bubble and asserts the exact microsecond offset of every
request the fake upstream receives, for ten different upstream behaviours
(clean success, a run of 503s, a non-retryable 400, three `Retry-After`
variants, a constant-backoff policy, a context deadline that expires mid-wait,
and a pure transport failure with no HTTP response at all).

Nothing in these tests sleeps for real. The bubble's clock is fake and
`synctest.Sleep` (`time.Sleep` followed by `synctest.Wait`) drives it forward
deterministically, so the assertions are exact numbers, not tolerance bands,
and they take the same few milliseconds to run whether the schedule under test
is 300ms or 3.75s.

```sh
GOTOOLCHAIN=local go1.27rc1 test ./07-testing-toolchain/retry/... -v
```

Test names to check in `results/`: `TestClientBackoffSchedule` (and its ten
subtests), `TestClientTotalElapsed`, `TestClientContextDeadline`,
`TestClientOnRetryCallback`, `TestClientRetriesTransportErrors`,
`TestPolicyDelay`, `TestPolicyDelayJitter`, `TestParseRetryAfter`,
`TestIsRetryableStatus`.

## 2. `stdversion` vet check (`stdversion/toonew/`)

A nested module (`go 1.21`) that calls `slices.Concat`, added in Go 1.22.
`stdversion` catches this at vet time; the compiler alone does not, because
`slices.Concat` compiles fine under a go1.27rc1 toolchain regardless of what
the `go.mod` declares.

```sh
cd 07-testing-toolchain/stdversion/toonew
GOTOOLCHAIN=local go1.27rc1 vet ./...
```

Real output captured in
[`captured/stdversion-vet.txt`](captured/stdversion-vet.txt), along with a
finding: `stdversion` skips modules declaring `go 1.20` or lower entirely (see
NOTES.md).

## 3. `go test -json`'s `OutputType` field (`jsonevents/demo/`)

A nested module with one table-driven test, `TestClamp`, that includes a
deliberately wrong expectation so the JSON event stream contains at least one
`"OutputType":"error"` event alongside the plain `"OutputType":"frame"` events
every `-json` run produces.

```sh
cd 07-testing-toolchain/jsonevents/demo
GOTOOLCHAIN=local go1.27rc1 test -json ./...
```

This exits 1 by design; the failing subtest is the point. Real output
captured in
[`captured/go-test-json.txt`](captured/go-test-json.txt).

## 4. `go fix` modernisers (`modernize/sample/`)

A nested module written in pre-modernisation idiom: `interface{}` instead of
`any`, an if/else assignment instead of the `max` builtin, `sort.Slice`
instead of `slices.Sort`, and a three-clause counting loop instead of
range-over-int.

```sh
cd 07-testing-toolchain/modernize/sample
GOTOOLCHAIN=local go1.27rc1 fix -diff ./...   # preview, does not write
GOTOOLCHAIN=local go1.27rc1 fix ./...         # apply
```

`sample.go` as checked in is already the fixed (after) state; the real
before/after and the diff between them are captured verbatim in
[`captured/testdata/modernize-before.go`](captured/testdata/modernize-before.go),
[`captured/testdata/modernize-after.go`](captured/testdata/modernize-after.go)
and [`captured/modernize-diff.txt`](captured/modernize-diff.txt).

## 5. `go doc -ex` and `go doc pkg@version`

No dedicated source; these run directly against the standard library and a
cached module.

```sh
GOTOOLCHAIN=local go1.27rc1 doc strings.Builder            # without -ex
GOTOOLCHAIN=local go1.27rc1 doc -ex strings.Builder         # with -ex
GOTOOLCHAIN=local go1.27rc1 doc strings.ExampleBuilder       # the example itself, full body
GOTOOLCHAIN=local go1.27rc1 doc golang.org/x/sync/errgroup@v0.20.0
```

Real output captured in
[`captured/go-doc-ex.txt`](captured/go-doc-ex.txt) and
[`captured/go-doc-pkg-version.txt`](captured/go-doc-pkg-version.txt), each
with a finding about what `-ex` actually does and what `pkg@version` actually
requires. See NOTES.md.

## 6. `go mod tidy` on scattered require blocks (`modtidy/sample/`)

A nested module whose `go.mod` starts with three separate `require`
statements, out of order, plus a stale indirect requirement
(`golang.org/x/crypto`) that nothing imports any more.

```sh
cd 07-testing-toolchain/modtidy/sample
GOTOOLCHAIN=local go1.27rc1 mod tidy -diff   # preview
GOTOOLCHAIN=local go1.27rc1 mod tidy         # apply
GOTOOLCHAIN=local go1.27rc1 test ./...       # FetchAll: fan-out over errgroup and language, table-driven
```

`go.mod` as checked in is the tidied (after) state. The scattered before
state, the tidied after state, and the real diff (`go.mod` and `go.sum` both)
are captured in
[`captured/modtidy-before-go.mod`](captured/modtidy-before-go.mod),
[`captured/modtidy-after-go.mod`](captured/modtidy-after-go.mod) and
[`captured/modtidy-diff.txt`](captured/modtidy-diff.txt).

## Running everything in this directory

```sh
GOTOOLCHAIN=local go1.27rc1 test ./07-testing-toolchain/...
GOTOOLCHAIN=local go1.27rc1 vet ./07-testing-toolchain/...
```

Both are clean. The four nested modules
(`stdversion/toonew`, `jsonevents/demo`, `modernize/sample`,
`modtidy/sample`) are excluded from this automatically, since each has its
own `go.mod`; they are built, vetted and (where relevant) tested
individually with the commands above, and each is deliberately left in a
state (a vet failure, a failing test) that would break the parent module's
`go test ./...` were it not isolated this way.

See [`NOTES.md`](NOTES.md) for every discrepancy against the release notes
and what post 7 must not claim.
