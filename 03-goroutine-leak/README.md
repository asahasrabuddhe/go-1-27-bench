# 03-goroutine-leak

Companion code for [Goroutine leak
profile](https://ajitem.com/blog/go-1-27-goroutine-leak-profile), post 4 of the
Go 1.27 series.

Built and run against **`go1.27rc1`**, cut from `release-branch.go1.27` on 18
June 2026. The release notes carried a draft warning at the time of writing.

## What this shows

`go1.27` adds a `goroutineleak` profile to `runtime/pprof`, and `net/http/pprof`
serves it at `/debug/pprof/goroutineleak` without any new code. It reports
goroutines that are blocked and cannot ever be unblocked.

The interesting part is how it decides. `runtime/pprof.writeGoroutineLeak` runs
a dedicated GC cycle with leak detection turned on. That cycle marks from the
usual roots, then repeatedly asks each blocked goroutine whether the primitive
it is parked on got marked (`(*g).isMaybeRunnable`, `src/runtime/mgc.go:1162`).
A goroutine parked on a marked channel or mutex might still be woken by whoever
holds the other end, so it counts as maybe-runnable and its stack joins the root
set. Whatever is left when that fixed point is reached is blocked on primitives
nobody can reach, and `findGoroutineLeaks` (`src/runtime/mgc.go:1278`) moves
those goroutines to `_Gleaked`.

The detector is therefore answering a reachability question, not a liveness one.
That is a sound way to avoid false positives, and it has a consequence that is
easy to state and easy to forget:

> A goroutine blocked forever on a channel that any global still references is
> not reported, no matter how permanently it is stuck.

This directory holds three leak fixtures shaped like production bugs. Two are
reported. One is not, and that one is the point.

| Fixture | File | Bug | Reported? |
|---|---|---|---|
| Ingest pipeline | [`leaks/pipeline.go`](./leaks/pipeline.go) | The consumer returns on the first bad record, stranding every worker mid-send on the results channel. | Yes, 7 goroutines |
| Session store | [`leaks/sessionstore.go`](./leaks/sessionstore.go) | `Drain` returns early without unlocking, so the background reaper blocks on the mutex forever. | Yes, 1 goroutine |
| Backend dispatcher | [`leaks/dispatcher.go`](./leaks/dispatcher.go) | The transport failure path returns without ever sending on the reply channel, so the caller waits forever. The failure path also forgets to drop the correlation ID from a package-level inflight registry, so that registry still holds the channel. | **No** |

The dispatcher ships in two variants that differ by one boolean,
`Dispatcher.ForgetOnFailure`. Both strand the same goroutine on the same channel
receive for the same reason. Only one of them is reported, and the difference is
purely whether a global map still holds a pointer to the channel.

## Running it

```bash
GOTOOLCHAIN=local go1.27rc1 test ./03-goroutine-leak/...
GOTOOLCHAIN=local go1.27rc1 test -v ./03-goroutine-leak/...
```

Every fixture leaks goroutines on purpose, so none of them runs inside the test
binary. Each scenario runs as a subprocess of `cmd/leakfixture`, which seeds one
leak, writes the profile and exits, exactly the way the runtime tests its own
profile in `src/runtime/goroutineleakprofile_test.go`. Every subprocess is
bounded by a 90 second timeout, so `go test` always terminates.

To run one scenario by hand:

```bash
GOTOOLCHAIN=local GOMAXPROCS=1 GODEBUG=asyncpreemptoff=1 \
  go1.27rc1 run ./03-goroutine-leak/cmd/leakfixture -scenario pipeline -debug 1
```

Scenario names are `pipeline`, `sessionstore`, `dispatcher` and
`dispatcher-deregistered`. `-debug 1` gives the text pprof profile, `-debug 2`
gives a stack dump. `-inflight` prints the registry size, `-countprobe` prints
`Profile.Count()` either side of the write.

The `GOMAXPROCS=1` and `GODEBUG=asyncpreemptoff=1` settings match what the
runtime's own tests use. They are not needed here: every scenario in this
directory reaches a fixed point before the profile is taken, and I got identical
counts over 20 runs pinned and 20 runs unpinned.

## The two the profiler detects

`pipeline`, at `-debug 1`. Eight workers each take a record and block sending a
result. The consumer receives exactly one, sees the error and returns. That one
worker loops back to a jobs channel the feeder has already closed, and exits.
Seven remain, permanently:

```
goroutineleak profile: total 7
7 @ 0x102ec8fc8 0x102e633c4 0x102e62fd8 0x102f23470 0x102ecf314
#	0x102f2346f	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.(*Pipeline).Run.func1+0x6f	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/pipeline.go:56
```

`sessionstore`, at `-debug 2`. Note the wait reason: leak detection covers
`sync` primitives, not only channels.

```
goroutine 8 [sync.Mutex.Lock (leaked)]:
internal/sync.runtime_SemacquireMutex(0x0?, 0x0?, 0x7343131076d8?)
	/Users/ajitem/sdk/go1.27rc1/src/runtime/sema.go:95 +0x28
internal/sync.(*Mutex).lockSlow(0x7343130fc080)
	/Users/ajitem/sdk/go1.27rc1/src/internal/sync/mutex.go:149 +0x174
internal/sync.(*Mutex).Lock(...)
	/Users/ajitem/sdk/go1.27rc1/src/internal/sync/mutex.go:70
sync.(*Mutex).Lock(...)
	/Users/ajitem/sdk/go1.27rc1/src/sync/mutex.go:46
github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.(*SessionStore).reap(0x7343130fc080)
	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/sessionstore.go:77 +0x98
created by github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.NewSessionStore in goroutine 7
	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/sessionstore.go:38 +0xc4
```

## The one it does not

Run both dispatcher variants with `-inflight`, which prints the size of the
package-level registry before the profile is written. The leak is identical. The
registry state is the only thing that differs.

Failure path leaves the correlation ID registered:

```
leakfixture: inflight=1
goroutineleak profile: total 0
```

Failure path drops it:

```
leakfixture: inflight=0
goroutineleak profile: total 1
1 @ 0x1021d8fc8 0x102174280 0x102173dd4 0x102232380 0x1022332e0 0x1021df314
#	0x10223237f	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.(*Dispatcher).Do+0x1ef		/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/dispatcher.go:96
#	0x1022332df	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.leakDispatcher.func1+0x8f	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/dispatcher.go:155
```

The undetected goroutine has not gone anywhere. At `-debug 2` the same run shows
it parked on a channel receive, simply without the `(leaked)` tag that the
detected variant carries:

```
goroutine 7 [chan receive]:
github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.(*Dispatcher).Do(0x176d81962090, {{0x176d8194e108, 0x11}, {0x100ad0223, 0x3}, {0x100ad24ce, 0x11}})
	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/dispatcher.go:96 +0x1f0
github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.leakDispatcher.func1()
	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/dispatcher.go:155 +0x90
created by github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.leakDispatcher in goroutine 1
	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/dispatcher.go:154 +0x90
```

Compare the header from `dispatcher-deregistered`, same goroutine, same frame:

```
goroutine 7 [chan receive (leaked)]:
```

`TestDispatcherReachabilityIsTheOnlyDifference` asserts both halves of this:
that the registry sizes really are 1 and 0, and that the totals really are 0 and
1. `TestGoroutineLeakProfileBlindSpot` separately proves the invisible goroutine
exists and is blocked, so the scenario cannot pass by not leaking at all.

Registries like `inflight` are not a contrived shape. A correlation-ID map, a
`sync.Map` of subscribers, a metrics registry keyed by request, a debug endpoint
holding onto in-flight work: any of them roots the primitive and takes the
blocked goroutine off the profile. That is the class of leak this tool cannot
find for you.

## Serving the profile

[`service/service.go`](./service/service.go) registers the `net/http/pprof`
handlers on an explicit `http.ServeMux` rather than importing the package for its
side effect, which keeps the profile off `http.DefaultServeMux`. No
goroutineleak-specific code is needed: `pprof.Index` dispatches any registered
`runtime/pprof` profile by name.

Start it:

```bash
GOTOOLCHAIN=local go1.27rc1 run ./03-goroutine-leak/cmd/leakservice
```

Seed two leaked goroutines, then read the profile:

```bash
curl -s 'http://localhost:6060/demo/leak'
curl -s 'http://localhost:6060/debug/pprof/goroutineleak?debug=1'
```

Real output from that pair of commands:

```
goroutineleak profile: total 2
1 @ 0x1009009d8 0x100891714 0x100891328 0x100ab08d8 0x100907d54
#	0x100ab08d7	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service.SeedLeak.func2+0x27	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/service/service.go:94

1 @ 0x1009009d8 0x1008925a0 0x100892124 0x100ab0914 0x100907d54
#	0x100ab0913	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service.SeedLeak.func1+0x23	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/service/service.go:88
```

`go tool pprof` consumes the protobuf form, and reports the profile type as
`goroutineleak`:

```bash
GOTOOLCHAIN=local go1.27rc1 tool pprof -top 'http://localhost:6060/debug/pprof/goroutineleak'
```

```
File: leakservice
Type: goroutineleak
Time: 2026-08-13 18:49:35 IST
Showing nodes accounting for 2, 100% of 2 total
Showing top 6 nodes out of 7
      flat  flat%   sum%        cum   cum%
         2   100%   100%          2   100%  runtime.gopark
         0     0%   100%          1 50.00%  github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service.SeedLeak.func1
         0     0%   100%          1 50.00%  github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service.SeedLeak.func2
         0     0%   100%          1 50.00%  runtime.chanrecv
         0     0%   100%          1 50.00%  runtime.chanrecv1
         0     0%   100%          1 50.00%  runtime.chansend
```

## Two things about the API worth knowing

**`?debug=2` is not filtered.** Both `runtime/pprof` and the `net/http/pprof`
index describe the profile as stack traces of all leaked goroutines. At
`debug >= 2`, `writeGoroutineLeak` falls through to `writeGoroutineStacks`
(`src/runtime/pprof/pprof.go:803`), which dumps every goroutine in the process.
The leaked ones are marked by ` (leaked)` appended to the wait reason in the
header. Anything parsing that output has to filter on that tag; the fixture run
above emitted 8 goroutines, of which 2 were leaked. Only `debug=0` and `debug=1`
contain leaked goroutines alone.

**`Profile.Count()` is stale, not live.** For goroutineleak it returns
`work.goroutineLeak.count` (`src/runtime/proc.go:5771`), which is only written by
a GC cycle that ran leak detection, and only `WriteTo` requests one of those. A
monitor polling `Count()` reads 0 forever on a process that is leaking:

```
leakfixture: count-before-profile=0
goroutineleak profile: total 7
7 @ 0x102358fc8 0x1022f33c4 0x1022f2fd8 0x1023b3470 0x10235f314
#	0x1023b346f	github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks.(*Pipeline).Run.func1+0x6f	/Users/ajitem/go-1-27-bench-wt/03-goroutine-leak/03-goroutine-leak/leaks/pipeline.go:56

leakfixture: count-after-profile=7
```

`TestProfileCountIsStaleUntilTheProfileIsWritten` pins that down.

## Captured output

Everything quoted above is committed verbatim in [`captured/`](./captured),
written by the binaries in `cmd/`. Absolute paths in the traces are the worktree
the captures were taken in. Nothing in those files was hand-edited.

## Files

| Path | What |
|---|---|
| `leaks/pipeline.go` | Worker pool that loses its consumer. Detected. |
| `leaks/sessionstore.go` | Reaper blocked on a mutex an early return never released. Detected. |
| `leaks/dispatcher.go` | Abandoned reply channel pinned by a global registry. Not detected. |
| `leaks/profile_test.go` | Drives every scenario as a subprocess and asserts the profile. |
| `cmd/leakfixture` | Seeds one scenario, writes the profile, exits. |
| `cmd/leakservice` | HTTP server exposing `/debug/pprof/goroutineleak`. |
| `service/` | The mux, the server timeouts and the seeded demo leak. |
| `captured/` | Verbatim profile output. |
| `NOTES.md` | Findings, discrepancies and what the post must not claim. |
