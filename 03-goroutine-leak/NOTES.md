# NOTES: 03-goroutine-leak

Phase A notes for post 4, [Goroutine leak
profile](https://ajitem.com/blog/go-1-27-goroutine-leak-profile). Everything
below was run against `go1.27rc1` on darwin/arm64.

No timings were recorded here. Nothing in this directory produces one. Every
number in it is a goroutine count or a registry size, both deterministic.

## What I built

- `leaks/pipeline.go`: a fan-out worker pool whose consumer returns on the
  first bad record, stranding the workers mid-send on the results channel.
  Detected, 7 goroutines.
- `leaks/sessionstore.go`: a session store whose `Drain` takes an early return
  without unlocking, so the background reaper parks on the mutex forever.
  Detected, 1 goroutine, and it exercises the `sync` side of the detector
  rather than the channel side.
- `leaks/dispatcher.go`: a correlation-ID dispatcher. The transport failure
  path returns without ever sending on the reply channel, so `Do` blocks on
  `<-reply` for the life of the process. **Not detected.** Runs in two variants
  differing only by `Dispatcher.ForgetOnFailure`, which controls whether the
  failure path also drops the correlation ID from the package-level `inflight`
  map.
- `cmd/leakfixture`: runs one scenario as a subprocess, writes the profile,
  exits. Flags `-scenario`, `-debug`, `-inflight`, `-countprobe`.
- `cmd/leakservice` and `service/`: an HTTP server exposing
  `/debug/pprof/goroutineleak`, with a `/demo/leak` endpoint that strands
  exactly two goroutines (guarded by `sync.Once`, so a refresh loop cannot
  grow it).
- `captured/`: verbatim profile output for every scenario at both debug levels,
  plus the service captures. Not hand-edited.

The suite terminates. No fixture leaks inside the test binary except the two
fixed, deliberate goroutines in `service_test.go`, and blocked goroutines do not
prevent a test binary from exiting. Every subprocess is bounded at 90 seconds.

## Test names to look for in `results/03-goroutine-leak.txt`

The Makefile writes `go1.27rc1 test -v ./03-goroutine-leak/...` into that file.
These are the names:

```
TestGoroutineLeakProfileDetects/pipeline
TestGoroutineLeakProfileDetects/sessionstore
TestGoroutineLeakProfileDetects/dispatcher-deregistered
TestGoroutineLeakProfileBlindSpot
TestDispatcherReachabilityIsTheOnlyDifference/dispatcher
TestDispatcherReachabilityIsTheOnlyDifference/dispatcher-deregistered
TestGoroutineLeakProfileCounts/pipeline
TestGoroutineLeakProfileCounts/sessionstore
TestGoroutineLeakProfileCounts/dispatcher
TestGoroutineLeakProfileCounts/dispatcher-deregistered
TestProfileCountIsStaleUntilTheProfileIsWritten
TestPprofRoutes/index_lists_the_new_profile
TestPprofRoutes/text_rendering_carries_the_profile_header
TestPprofRoutes/stack_rendering_looks_like_a_panic_dump
TestPprofRoutes/application_route_still_works
TestPprofReportsSeededLeak
```

The numbers the post may quote, all asserted by
`TestGoroutineLeakProfileCounts` as exact values:

| Scenario | `goroutineleak profile: total` |
|---|---|
| `pipeline` | 7 |
| `sessionstore` | 1 |
| `dispatcher` | 0 |
| `dispatcher-deregistered` | 1 |

I checked each of those over 20 runs with `GOMAXPROCS=1
GODEBUG=asyncpreemptoff=1` and 20 more with neither. All 40 agreed, which is why
the tests assert exact totals rather than lower bounds.

## Why the third fixture is invisible, precisely

`runtime/pprof.writeGoroutineLeak` calls `runtime_goroutineLeakGC`, which runs a
GC cycle with `work.goroutineLeak.pending` set. That cycle does the following
(`src/runtime/mgc.go`):

1. `setSyncObjectsUntraceable` makes every `sudog`'s `elem` and `c` fields
   untraceable, so marking cannot reach a primitive *through* a blocked
   goroutine's wait record.
2. Marking proceeds from the ordinary roots: globals, plus the stacks of
   goroutines already established as maybe-runnable. The stacks of blocked
   goroutines are **not** in the initial root set.
3. `findMaybeRunnableGoroutines` (`mgc.go:1204`) repeatedly sweeps the blocked
   goroutines calling `(*g).isMaybeRunnable` (`mgc.go:1162`). For a channel
   wait that predicate is `isMarkedOrNotInHeap(sg.c)`; for a mutex, wait group
   or cond it is `isMarkedOrNotInHeap(sg.waiting.elem)`. If the primitive got
   marked, somebody reachable could still signal it, so the goroutine is
   promoted to maybe-runnable and **its stack is added to the root set**, which
   can promote further goroutines. This iterates to a fixed point.
4. `findGoroutineLeaks` (`mgc.go:1278`) takes whatever never got promoted and
   `casgstatus(gp, _Gwaiting, _Gleaked)`.

Now apply that to `Dispatcher.Do`:

```go
reply := make(chan Response)

inflight.mu.Lock()
inflight.m[req.CorrelationID] = reply   // package-level map
inflight.mu.Unlock()

go d.call(req, reply)

return <-reply, nil                     // blocks forever
```

The only references to `reply` after `call` returns are:

- `Do`'s own stack frame. `Do` is blocked, so its stack is not a root at step 2,
  and it only becomes one if `Do` is promoted, which is the thing being decided.
  It cannot bootstrap itself.
- The `sudog` in the channel's receive queue. Step 1 deliberately hides that.
- `inflight.m`, a package-level variable, which **is** a root at step 2.

So `reply` is marked, `isMaybeRunnable` returns true at step 3, and the
goroutine never reaches step 4. `-inflight` prints `inflight=1` for this
variant and `inflight=0` for the other, and the totals are 0 and 1. That is the
whole difference.

The general statement: **the detector reports a blocked goroutine only if the
primitive it is parked on is unreachable from globals and from the stacks of
goroutines that are, transitively, still potentially runnable.** A permanently
stuck goroutine whose channel is still in a registry, a `sync.Map` of
subscribers, a cache, a metrics table keyed by request, or a live local variable
of some runnable goroutine, is a true leak that this tool will not show you.

I demonstrated the global-root case because it is the crisper of the two and
because the runtime's own `NoLeakGlobal` fixture
(`src/runtime/testdata/testgoroutineleakprofile/simple.go:265`) confirms it is
intended behaviour rather than an rc1 defect. The runtime's test asserts *no*
leak for that case. This is a documented design property, not a bug.

## Discrepancies and traps

Four, in descending order of how likely a reader is to be caught by them.

**1. `?debug=2` is not filtered to leaked goroutines.** Both the
`runtime/pprof` package doc (`pprof.go:109`, "goroutineleak - stack traces of
all leaked goroutines") and the `net/http/pprof` index description
(`pprof.go:374`, "Stack traces of all leaked goroutines. Use debug=2 as a query
parameter to export in the same format as an unrecovered panic.") read as
though the profile contains leaked goroutines only. At `debug >= 2`,
`writeGoroutineLeak` returns `writeGoroutineStacks(w)`
(`src/runtime/pprof/pprof.go:803`), which dumps **every** goroutine in the
process. Leaked ones are distinguished by ` (leaked)` appended to the wait
reason in the header, for example `goroutine 8 [sync.Mutex.Lock (leaked)]:`. My
service capture has 8 goroutines in the `debug=2` body and 2 leaked. Only
`debug=0` and `debug=1` are filtered. Anything grepping the stack dump has to
match on the tag.

**2. `Profile.Count()` does not measure anything until you write the profile.**
`pprof.Lookup("goroutineleak").Count()` returns `work.goroutineLeak.count`
(`src/runtime/proc.go:5771`), described in the source as "the number of leaked
goroutines last reported by the runtime". Only a leak-detection GC updates it,
and only `WriteTo` schedules one. So `Count()` reads 0 on a process leaking
seven goroutines until something writes the profile, after which it reads 7 and
then stays at 7 until the next write. It is a record of the last profile, not a
gauge. A `/metrics` handler that exports `Count()` on a timer will report 0
forever. Covered by `TestProfileCountIsStaleUntilTheProfileIsWritten`. This
also means the count shown against `goroutineleak` on the `/debug/pprof/` index
page is the previous profile's number, not a current one.

**3. Taking the profile forces a full GC cycle, possibly several.**
`goroutineLeakGC` spins `for work.goroutineLeak.pending.Load() { GC() }`
(`src/runtime/mgc.go:638`) until a cycle actually picks up the pending flag, so
concurrent requests can each cost more than one cycle. `writeGoroutineLeak`
holds `goroutineLeakProfileLock` across the whole thing, so concurrent scrapes
serialise. This is not a profile to poll on a tight interval, and it is not free
on a large heap. I have not measured the cost; Phase B does not measure it
either, so the post must not put a figure on it.

**4. It is not a substitute for `goleak` in tests.** The detector needs the
primitive to be unreachable, and inside a test binary the testing package,
subtest closures and captured locals keep a great deal reachable. This is why
every fixture here runs in a subprocess, and it is why the leaking helper has to
run on a goroutine that *returns*: calling `LeakPipeline`'s body inline from the
profiling goroutine would leave the channels live on a runnable stack and report
nothing.

Nothing here contradicts the shared brief's verified findings. None of them
touch goroutine leak detection.

## Bug found in the earlier draft of this directory, worth a paragraph in the post

The first version of `Dispatcher.Do` tried to deregister with a `defer` in `Do`
itself:

```go
if d.Deregister {
    defer func() {
        inflight.mu.Lock()
        delete(inflight.m, req.CorrelationID)
        inflight.mu.Unlock()
    }()
}
go func() { ... }()
return <-reply, nil
```

That defer can never run, because `Do` never returns. The `-inflight` probe
printed `inflight=1` for both variants and both reported `total 0`, which looked
like the profiler failing to detect a real leak. It was not: the cleanup had not
happened. Deferred cleanup belongs to a goroutine that finishes, and the leaking
goroutine is the one that does not. Cleanup moved into the `call` goroutine and
the A/B behaves as described.

This is a good cautionary note for the post, and it is the reason
`TestDispatcherReachabilityIsTheOnlyDifference` asserts the registry size and
not just the profile total. Without the registry assertion the test would have
passed for the wrong reason.

## What the post must NOT claim

- Do not say the profile finds goroutine leaks. It finds goroutines blocked on
  **unreachable** primitives. Say that, then show the dispatcher.
- Do not say `?debug=2` returns leaked goroutines. It returns all of them,
  tagged. See discrepancy 1.
- Do not present `Profile.Count()` as a metric to scrape. See discrepancy 2.
- Do not put a number on what the profile costs. Nothing measured it.
- Do not claim the profile replaces `go.uber.org/goleak` or
  `-race`. Different question, different scope.
- Do not describe the blind spot as a bug or an rc1 regression. The runtime
  ships a fixture asserting exactly that behaviour. It is a deliberate trade
  against false positives, and the post should say so plainly rather than
  implying a defect.
- Do not quote a total from this directory other than 7, 1, 0 and 1, and do not
  quote them without saying which scenario they belong to.
- Do not claim `GOMAXPROCS=1` or `asyncpreemptoff=1` are required. They are what
  the runtime's own tests use, and I kept them for parity, but the counts here
  were identical without them over 20 runs.
- Do not describe the pipeline leak as 8 goroutines. It is 7, and the reason the
  eighth exits is worth one sentence: it delivered its result before the
  consumer bailed out, then found the jobs channel closed.

## Shared files

I touched none of `README.md`, `Makefile`, `go.mod`, `ENVIRONMENT.md` or
`internal/` at the repo root. I need nothing added to `internal/`; the shared
`countconn` helper is not relevant to this directory.
