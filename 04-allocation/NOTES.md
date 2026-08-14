# NOTES: 04-allocation

Phase A notes. No `ns/op` timing is recorded anywhere in this directory or
its results files; six agents run concurrently on this machine right now
and any timing captured under that load is worthless. `allocs/op`, `B/op`
and binary sizes are deterministic and are recorded freely.

## What was built

1. `compare/` — nested module, `go 1.26`, module path
   `github.com/asahasrabuddhe/go-1-27-bench/04-allocation/compare`. Same
   source compiles under go1.26.5 and go1.27rc1 (verified both ways, see
   "Verification" below).
   - `frame.go` / `frame_test.go`: `newFrame(size int) []byte`, a single
     `make([]byte, size)` allocation. Tested for length, capacity, and
     non-aliasing between successive allocations.
   - `message.go` / `message_test.go`: `decodeMessage(seq, kind,
     payloadSize) *message`, a two-allocation shape (struct + payload
     slice) representing a decoded RPC/pub-sub message.
   - `alloc_test.go`: the two sweep benchmarks, `BenchmarkAllocSweep` and
     `BenchmarkDecodeMessageSweep`, each with subtests named `8B` through
     `256B` for all twelve sweep sizes (8, 16, 24, 32, 48, 64, 80, 96, 128,
     160, 192, 256).
   - `cmd/sizeprog/`: the realistic Part Two program (a logfmt-style log
     aggregator). `parse.go`/`parse_test.go` tokenizes and validates log
     lines; `aggregate.go`/`aggregate_test.go` folds them into per-service
     stats; `report.go` renders a tabwriter table; `main.go` wires stdin to
     stdout via `run()`, which is what the tests exercise directly (no
     process spawning needed for the correctness tests, only for the
     three-way build in Part Two).
2. `binary-sizes.txt` — Part Two's three measured binary sizes, exact
   commands, and the deltas between them.
3. `godebug/asynctimerchan/` — `main.go` (`//go:build ignore`, standalone,
   run directly) plus `asynctimerchan_test.go`, which drives it as a
   subprocess under go1.27rc1 with three different `GODEBUG` settings and
   asserts on the captured output. Skips (does not fail) if `go1.27rc1` is
   not on `PATH`.
4. `godebug/tracebacklabels/` — same pattern: `main.go` (ignore-tagged,
   panics with goroutine labels set via `pprof.SetGoroutineLabels`) plus
   `tracebacklabels_test.go` asserting on the labelled and
   `GODEBUG=tracebacklabels=0`-suppressed traceback output.
5. `godebug/tracebacklabels/viapprofdo/` — a second ignore-tagged program
   plus test, contrasting the more common `pprof.Do` idiom against
   `SetGoroutineLabels`. This exists because of a real finding; see below.

## Exact benchmark names to look for in results/

Root Makefile's `bench-alloc` target writes:

- `results/04-allocation-126.txt`
- `results/04-allocation-127.txt`
- `results/04-allocation-127-nossm.txt`
- `results/04-allocation-benchstat.txt` (the `benchstat` comparison of the
  three above)

Inside those files, the benchmark names are:

- `BenchmarkAllocSweep/8B` through `BenchmarkAllocSweep/256B` (12 sizes)
- `BenchmarkDecodeMessageSweep/8B` through `BenchmarkDecodeMessageSweep/256B`
  (12 sizes)

`results/04-allocation.txt` (from `go1.27rc1 test -v ./04-allocation/...`
at the repo root) carries the correctness test output for
`compare`, `godebug/asynctimerchan`, `godebug/tracebacklabels`, and
`godebug/tracebacklabels/viapprofdo` — not benchmark numbers.

## What allocs/op should read, and did read in a Phase-A smoke run

Ran with `-benchtime=1x -count=1` (proving execution only, per phase
discipline) under all three variants. `allocs/op` was exactly:

- `BenchmarkAllocSweep/*`: 1 allocs/op, every size, all three variants.
- `BenchmarkDecodeMessageSweep/*`: 2 allocs/op, every size, all three
  variants.

This is expected and is not itself a finding: `SizeSpecializedMalloc`
changes what the allocator does internally to service a request of a given
size (which size class, which fast path), not how many times user code
calls into the allocator. A post drawing on `results/04-allocation-*.txt`
should look for a possible **B/op** difference at specific sizes and, once
Phase B is complete, an **ns/op** difference at specific sizes, not an
allocs/op difference; allocs/op is not expected to move between the three
variants at any size.

One observation, not a discrepancy: `BenchmarkAllocSweep/8B` reports 16
B/op, not 8. Go's allocator rounds a 8-byte request up to the 16-byte size
class; this is long-standing size-class rounding, unrelated to go1.27rc1,
and holds identically on all three variants tested. Do not write this up as
a Go 1.27 change.

## Part Two: binary sizes (measured, exact)

See `binary-sizes.txt` for the full record. Summary:

| Build | Bytes |
|---|---|
| go1.26.5 | 2,633,874 |
| go1.27rc1 | 2,586,866 |
| go1.27rc1 + `GOEXPERIMENT=nosizespecializedmalloc` | 2,535,506 |

Rebuilt twice; both runs were byte-identical per variant, so these are
exact figures, not samples. go1.27rc1 produces a smaller binary than
go1.26.5 for the same source (-1.78%), and disabling
`SizeSpecializedMalloc` shrinks it further (-1.99% relative to rc1
default, -3.74% relative to 1.26.5). This is a link-time artefact of the
runtime and compiler differing between versions and of
`SizeSpecializedMalloc` adding extra allocator code paths; it says nothing
about allocation *performance*. Do not let the post imply a smaller binary
means a faster program.

## Release-note / godebug-table discrepancies found while building this

### 1. `tracebacklabels`'s default depends on the module's go.mod, not just the toolchain

This is not contradicted by anything in the verified findings list, but it
is easy to get wrong and worth spelling out precisely, because a naive
first probe (a bare `go run` in a directory with no `go.mod`, or a `go.mod`
declaring `go 1.26`) shows NO labels by default under go1.27rc1, which
looks like the feature does not work. The godebug table's `Changed: 27`
means: modules that declare `go 1.27` (or later) in `go.mod` get the new
default (labels shown); modules declaring an older `go` directive keep the
pre-1.27 default (labels hidden), identical to how `tlsmlkem`
(`Changed: 24`) and other `Changed:`-tagged godebugs already behave. This
directory's `godebug/tracebacklabels/` sits inside the root module
(`go 1.27`), so its default run shows labels; a throwaway module declaring
`go 1.26` and built with the same go1.27rc1 toolchain does not, unless
`GODEBUG=tracebacklabels=1` is set explicitly. Verified by hand with a
scratch module; not committed here since it is not part of the deliverable,
but reproducible from the godebug table entry alone
(`{Name: "tracebacklabels", Package: "runtime", Changed: 27, Old: "0",
Opaque: true}` in `internal/godebugs/table.go`) plus the `dbgvars` default
(`{name: "tracebacklabels", atomic: &debug.tracebacklabels, def: 1}` in
`runtime/runtime1.go`).

**What the post must say**: "in a `go 1.27` module" when describing the new
default, not "in go1.27rc1" unqualified. A reader on a `go 1.26` module
built with the rc1 toolchain will not see labels without the explicit
GODEBUG.

### 2. `pprof.Do` erases goroutine labels before an unrecovered panic's traceback prints

Real, verified, and directly relevant to how anyone would actually use this
feature. `runtime/pprof.Do` is:

```go
func Do(ctx context.Context, labels LabelSet, f func(context.Context)) {
	defer SetGoroutineLabels(ctx)
	ctx = WithLabels(ctx, labels)
	SetGoroutineLabels(ctx)
	f(ctx)
}
```

The deferred call captures `ctx` as the *parameter value at the point the
`defer` statement runs*, i.e. the parent context, before `WithLabels` is
applied to the local variable. Go runs a goroutine's pending deferred
functions during an unrecovered panic before the runtime prints the crash
traceback (confirmed directly: a `println` in the deferred function prints
before the `panic:` line does). So a panic raised inside
`pprof.Do(parentCtx, labels, f)` restores the parent's (unlabelled) context
before the traceback is generated, and the crash traceback shows no labels
at all, in every configuration tested, including the `go 1.27`-module
default that shows labels for the same values set via
`SetGoroutineLabels` directly. See
`godebug/tracebacklabels/viapprofdo/main.go` for the reproduction and
`README.md` for the captured output.

This took two attempts to pin down correctly. The first attempt
constructed the comparison wrong (labels were pre-attached to the parent
context passed into `Do`, with an empty `LabelSet` as the second argument,
so `Do`'s defer restored the *same* labelled context it started with, and
labels appeared, which looked like `Do` was fine). The corrected version
puts the labels where `Do` expects them, in its `labels` argument, against
an unlabelled parent, matching how `pprof.Do` is actually documented and
used. Recorded here so nobody re-derives the wrong conclusion from the
wrong construction. Neither the go1.27rc1 release notes nor the godebug
table entry for `tracebacklabels` mentions this interaction; it is purely a
consequence of how `pprof.Do` and Go's panic/defer ordering compose.

**What the post must say**: readers who want labels in a crash dump need
either `pprof.SetGoroutineLabels` with no deferred restore in the crashing
frame, or to accept that `pprof.Do`'s own defer will erase them first. Do
not present `pprof.Do` plus `tracebacklabels` as a working combination for
crash-dump labelling without this caveat.

### 3. `cap(t.C)` reads 0, not the 1 you would expect from reading `time.NewTimer`'s source

Not a go1.27rc1 discrepancy (this has been true since Go 1.23), but worth
recording because it directly informs how "asynctimerchan removal" should
be described. `time.NewTimer` still literally calls `make(chan Time, 1)`,
but `runtime.chancap` special-cases any channel with a non-nil `timer`
field to always report capacity 0
(`$GOROOT/src/runtime/chan.go`: "timer channels have a buffered
implementation but present to users as unbuffered, so that we can undo
sends without users noticing"). Confirmed identical (`cap = 0`) under both
go1.26.5 and go1.27rc1 with default settings. Confirmed `cap = 1` under
go1.26.5 with `GODEBUG=asynctimerchan=1` (the old, pre-1.23 behaviour,
still available there). Confirmed go1.27rc1 refuses to even start with
that setting (see below).

**What the post must say**: "unbuffered" is the correct word for the
channel's observable capacity via `cap()`, which has been true since Go
1.23. What go1.27rc1 removes is not the unbuffered behaviour itself (that
did not change) but the last opt-out back to the old buffered behaviour.
Do not write that go1.27rc1 "makes timer channels unbuffered"; that
happened two years earlier.

## `asynctimerchan` removal: captured behaviour (matches verified fact #4 exactly)

- `GODEBUG=asynctimerchan=1` under go1.27rc1: fatal at startup, before
  `main` runs. Exact message:
  `fatal error: removed GODEBUG "asynctimerchan" set to old value "1" in environment (https://go.dev/doc/godebug#go-127)`
- `GODEBUG=asynctimerchan=2` under go1.27rc1: same shape, `"2"` instead of
  `"1"`.
- No third value or unset value triggers this; only the two documented old
  values (`"1"` and `"2"`) do. This matches
  `{Name: "asynctimerchan", Removed: 27, Old: func(s string) bool { return s == "1" || s == "2" }}`
  in `internal/godebugs/table.go` exactly. No contradiction found.

Full verbatim output for both is in `README.md` and was captured directly
from `godebug/asynctimerchan/main.go` running under this machine's
go1.27rc1, not retyped or reconstructed.

## Verification performed before writing this file

- `GOTOOLCHAIN=local go1.26.5 test ./04-allocation/compare/...` — pass.
- `GOTOOLCHAIN=local go1.27rc1 test ./04-allocation/compare/...` — pass.
- `GOTOOLCHAIN=local go1.27rc1 vet ./04-allocation/compare/...` — clean.
- `GOTOOLCHAIN=local go1.26.5 vet ./04-allocation/compare/...` — clean.
- `GOTOOLCHAIN=local go1.27rc1 test ./04-allocation/...` (repo root, the
  three godebug packages) — pass.
- `GOTOOLCHAIN=local go1.27rc1 vet ./04-allocation/...` (repo root) —
  clean.
- `gofmt -l` across every `.go` file in this directory — no output (all
  formatted).
- The sweep benchmarks were run with `-run='^$' -bench=. -benchmem
  -benchtime=1x -count=1` under all three variants (go1.26.5, go1.27rc1,
  go1.27rc1 + `GOEXPERIMENT=nosizespecializedmalloc`) and completed
  without error. Numbers from those runs were discarded except for
  `allocs/op`, which is deterministic and recorded above.
- Binary sizes were built twice per variant and were byte-identical both
  times.

## What the post must not claim

- Do not claim a specific `ns/op` or percentage speedup/slowdown for any
  allocation size. No timing numbers exist yet; `results/04-allocation-*.txt`
  is not populated until Phase B runs on an idle machine. If the post is
  drafted before that, every such claim must be
  `TODO(bench): allocs/op and B/op sweep is in results/04-allocation-*.txt;
  ns/op pending Phase B`.
- Do not claim `allocs/op` differs between the three variants at any size;
  it does not, by design (the sweep changes what the allocator does per
  size class, not the number of allocation calls).
- Do not claim go1.27rc1 "makes timer channels unbuffered" (true since Go
  1.23) or that `asynctimerchan` "was deprecated" (it was removed outright,
  with two specific old values that now abort the process at startup, not
  silently ignored).
- Do not claim `pprof.Do` plus the new `tracebacklabels` default is
  sufficient to see labels in a crash dump; it is not, for the reason
  documented above.
- Do not claim go1.27rc1's smaller `sizeprog` binary implies faster
  allocation; binary size and allocation throughput are unrelated
  measurements here.
- State "in a `go 1.27` module" (or "with `GODEBUG=tracebacklabels=1`")
  whenever describing the labels-shown-by-default behaviour, since it is
  gated on the module's `go` directive, not the toolchain alone.

## Anything the brief's `internal/` note might need

Nothing in this directory needed anything from `internal/countconn` or any
other shared helper; both parts here are self-contained. No request to add
to `internal/` is being made.
