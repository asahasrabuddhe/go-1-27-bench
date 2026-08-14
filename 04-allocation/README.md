# 04-allocation

Backs [Runtime and compiler](https://ajitem.com/blog/go-1-27-runtime-and-compiler).

> Written and benchmarked against `go1.27rc1`, cut from
> `release-branch.go1.27` on 18 June 2026. The release notes carried a draft
> warning at the time of writing. Final release is 25 August 2026.

Four things live here:

1. An allocation size sweep (8 to 256 bytes) comparing go1.26.5, go1.27rc1,
   and go1.27rc1 with `GOEXPERIMENT=nosizespecializedmalloc`.
2. Binary sizes for a realistic program built the same three ways.
3. The removal of the `asynctimerchan` GODEBUG setting in go1.27rc1.
4. `runtime/pprof` goroutine labels appearing in traceback header lines,
   controlled by the `tracebacklabels` GODEBUG.

See [`NOTES.md`](./NOTES.md) for exact benchmark names to look for in
`results/`, every discrepancy found while building this, and what the post
must not claim. This directory is contention-immune where it records numbers
at all: allocs/op and binary sizes are deterministic. No `ns/op` timing is
recorded here; see `NOTES.md`.

## 1. Allocation size sweep

[`compare/`](./compare) is a nested module (`go 1.26`) so the identical
source compiles under both toolchains. It benchmarks two allocation shapes
across the sweep sizes 8, 16, 24, 32, 48, 64, 80, 96, 128, 160, 192, 256
bytes:

- `BenchmarkAllocSweep` allocates a single `[]byte` per iteration
  (`newFrame`, [`compare/frame.go`](./compare/frame.go)), the shape of
  allocation a connection handler makes once per inbound wire frame.
- `BenchmarkDecodeMessageSweep` allocates a small struct plus its payload
  slice per iteration (`decodeMessage`,
  [`compare/message.go`](./compare/message.go)), closer to what a real
  RPC or pub/sub decode loop allocates.

Run all three variants:

```bash
cd 04-allocation/compare
GOTOOLCHAIN=local go1.26.5 test -run='^$' -bench=. -benchmem ./...
GOTOOLCHAIN=local go1.27rc1 test -run='^$' -bench=. -benchmem ./...
GOTOOLCHAIN=local GOEXPERIMENT=nosizespecializedmalloc go1.27rc1 test -run='^$' -bench=. -benchmem ./...
```

Or, for the full cross-version comparison with `benchstat`, from the repo
root:

```bash
make bench-alloc
```

Correctness tests: `go1.27rc1 test ./compare/...` (also runs cleanly under
`go1.26.5`).

## 2. Binary size

[`compare/cmd/sizeprog`](./compare/cmd/sizeprog) is a logfmt-style log
aggregator (not hello-world: it uses `bufio`, `text/tabwriter`, `time`,
`strconv`, `sort`, `fmt`). Built unmodified three ways:

```bash
cd 04-allocation/compare
GOTOOLCHAIN=local go1.26.5 build -o sizeprog-126.5 ./cmd/sizeprog
GOTOOLCHAIN=local go1.27rc1 build -o sizeprog-127rc1 ./cmd/sizeprog
GOTOOLCHAIN=local GOEXPERIMENT=nosizespecializedmalloc go1.27rc1 build -o sizeprog-127rc1-nossm ./cmd/sizeprog
```

Measured sizes are in [`binary-sizes.txt`](./binary-sizes.txt) and repeated
in `NOTES.md`. Binary size is deterministic (rebuilt twice, byte-identical
both times), unlike `ns/op`, so these figures are recorded even during Phase
A.

## 3. `asynctimerchan` removal

[`godebug/asynctimerchan/main.go`](./godebug/asynctimerchan/main.go) carries
a `//go:build ignore` tag, because it is meant to be run directly, and one of
its three invocations is deliberately fatal. Run it:

```bash
cd 04-allocation/godebug/asynctimerchan
GOTOOLCHAIN=local go1.27rc1 run main.go
GOTOOLCHAIN=local GODEBUG=asynctimerchan=1 go1.27rc1 run main.go
GOTOOLCHAIN=local GODEBUG=asynctimerchan=2 go1.27rc1 run main.go
```

`asynctimerchan_test.go` runs exactly these three invocations as
subprocesses (skipping if `go1.27rc1` is not on `PATH`) and asserts on their
output, so `go1.27rc1 test ./...` exercises this behaviour without ever
compiling a fatal program into the test binary.

Captured output, verbatim:

```
$ GOTOOLCHAIN=local go1.27rc1 run main.go
cap(t.C) = 0
received tick

$ GOTOOLCHAIN=local GODEBUG=asynctimerchan=1 go1.27rc1 run main.go
fatal error: removed GODEBUG "asynctimerchan" set to old value "1" in environment (https://go.dev/doc/godebug#go-127)

goroutine 1 [running, locked to thread]:
runtime.fatal({0x1499bc692000, 0x68})
	runtime/panic.go:1267 +0x58
runtime.main()
	runtime/proc.go:224 +0x214
runtime.goexit({})
	runtime/asm_arm64.s:1039 +0x4
exit status 2

$ GOTOOLCHAIN=local GODEBUG=asynctimerchan=2 go1.27rc1 run main.go
fatal error: removed GODEBUG "asynctimerchan" set to old value "2" in environment (https://go.dev/doc/godebug#go-127)

goroutine 1 [running, locked to thread]:
runtime.fatal({0x2f8479392000, 0x68})
	runtime/panic.go:1267 +0x58
runtime.main()
	runtime/proc.go:224 +0x214
runtime.goexit({})
	runtime/asm_arm64.s:1039 +0x4
exit status 2
```

`cap(t.C) = 0` is not new in go1.27rc1. `runtime.chancap` has special-cased
timer channels to report a capacity of 0 since Go 1.23, even though
`time.NewTimer` still constructs the channel as `make(chan Time, 1)`
internally
([`$GOROOT/src/runtime/chan.go`](https://go.dev/src/runtime/chan.go): "timer
channels have a buffered implementation but present to users as unbuffered,
so that we can undo sends without users noticing"). What go1.27rc1 removes
is the escape hatch back to the pre-1.23 behaviour: `GODEBUG=asynctimerchan=1`
used to restore the old buffered semantics (verified under go1.26.5,
`cap(t.C)` genuinely reads `1` there). In go1.27rc1 setting it to `1` or `2`
is fatal before `main` runs at all.

## 4. `runtime/pprof` labels in traceback headers

[`godebug/tracebacklabels/main.go`](./godebug/tracebacklabels/main.go) sets
goroutine labels with `pprof.SetGoroutineLabels` and panics. Run it:

```bash
cd 04-allocation/godebug/tracebacklabels
GOTOOLCHAIN=local go1.27rc1 run main.go
GOTOOLCHAIN=local GODEBUG=tracebacklabels=0 go1.27rc1 run main.go
```

Captured output, verbatim:

```
$ GOTOOLCHAIN=local go1.27rc1 run main.go
panic: simulated failure inside a labelled goroutine

goroutine 1 [running] {handler: checkout, request_id: "abc-123"}:
main.main()
	/path/to/04-allocation/godebug/tracebacklabels/main.go:44 +0x9c
exit status 2

$ GOTOOLCHAIN=local GODEBUG=tracebacklabels=0 go1.27rc1 run main.go
panic: simulated failure inside a labelled goroutine

goroutine 1 [running]:
main.main()
	/path/to/04-allocation/godebug/tracebacklabels/main.go:44 +0x9c
exit status 2
```

The default shown above only holds because this directory sits inside the
root module, whose `go.mod` declares `go 1.27`. `tracebacklabels` is
`Changed: 27` in the godebug table, which means its *default* value is
gated on the module's `go` directive, not just on the toolchain: the same
binary built from a `go 1.26` module gets the pre-1.27 default (labels
hidden) unless `GODEBUG=tracebacklabels=1` is set explicitly. Verified by
hand with a throwaway module; see `NOTES.md`.

### A discrepancy worth knowing: `pprof.Do` erases the labels it just set

[`godebug/tracebacklabels/viapprofdo/main.go`](./godebug/tracebacklabels/viapprofdo/main.go)
sets the exact same labels through the more common `runtime/pprof.Do`
helper instead of `SetGoroutineLabels` directly, and panics inside it:

```go
pprof.Do(context.Background(), pprof.Labels("request_id", "abc-123", "handler", "checkout"),
	func(context.Context) {
		panic("simulated failure inside pprof.Do, labels already restored by defer")
	})
```

```
$ GOTOOLCHAIN=local go1.27rc1 run main.go
panic: simulated failure inside pprof.Do, labels already restored by defer

goroutine 1 [running]:
main.main.func1({0x100ef9fe0?, 0x7e4c8199e1e0?})
	/path/to/04-allocation/godebug/tracebacklabels/viapprofdo/main.go:51 +0x2c
runtime/pprof.Do({0x100ef9fa8?, 0x100f2c260?}, {{0x7e4c81990080?, 0x100dc3cac?, 0x7e4c81940601?}}, 0x100efa380)
	/Users/ajitem/sdk/go1.27rc1/src/runtime/pprof/runtime.go:57 +0x78
main.main()
	/path/to/04-allocation/godebug/tracebacklabels/viapprofdo/main.go:47 +0x8c
exit status 2
```

No labels, even under the same `go 1.27` default that shows them above.
`runtime/pprof.Do` is implemented as:

```go
func Do(ctx context.Context, labels LabelSet, f func(context.Context)) {
	defer SetGoroutineLabels(ctx)
	ctx = WithLabels(ctx, labels)
	SetGoroutineLabels(ctx)
	f(ctx)
}
```

The deferred call captures `ctx` as it was when `defer` ran, i.e. the
unlabelled parent, and restores the goroutine to that. Go runs deferred
functions during an unrecovered panic before the runtime prints anything, so
by the time the crash traceback is generated the labels are already gone.
Anyone reaching for `pprof.Do` (the idiom most documentation shows) and
expecting labels in a crash dump will not get them. Neither the release
notes nor the godebug table entry mentions this; it fell out of writing this
probe. See `NOTES.md`.

## Companion links

Directory: <https://github.com/asahasrabuddhe/go-1-27-bench/tree/main/04-allocation>
