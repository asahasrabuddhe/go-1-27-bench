# Notes for `06-net-http`

Phase A notes. No timings recorded anywhere in this directory; every number
below is a connection count or a byte count, both deterministic.

## What was built

Three files, tests before implementation, table-driven, against realistic
handler shapes rather than `foo`/`bar`:

- `priority.go` / `priority_test.go`: RFC 9218 client-priority handling on an
  HTTP/2 server (an API gateway multiplexing a latency-critical receipt fetch
  against a background ledger export on one connection), the same server with
  `DisableClientPriority` set, and a documented interaction with intermediary
  headers.
- `drain.go` / `drain_test.go`: HTTP/1 automatic body draining on `Close`, and
  the connection-reuse consequence, proven server-side with
  `internal/countconn.Listener`.
- `headerlimits.go` / `headerlimits_test.go`: what actually rejects an
  oversized request header set in `go1.27rc1`, since the field this
  directory's brief pointed at does not exist. See the discrepancy section.

`doc.go` carries the package-level summary.

## Test names to look for in `results/06-net-http.txt`

- `TestClientPriorityChangesServeOrder/rfc9218_scheduler_honours_client_priority`
- `TestClientPriorityChangesServeOrder/DisableClientPriority_falls_back_to_round_robin`
- `TestIntermediaryHeaderDisablesClientPriority`
- `TestDisableClientPriorityFieldExists`
- `TestAutomaticBodyDrainingControlsConnectionReuse/small_status_body_drains_and_the_connection_is_reused`
- `TestAutomaticBodyDrainingControlsConnectionReuse/oversized_status_body_is_not_drained_and_every_poll_pays_for_a_new_connection`
- `TestDrainedConnectionCarriesFreshRequestsCorrectly`
- `TestMaxHeaderBytesRejectsOversizedRequest/a_single_hop's_trace_context_fits_easily`
- `TestMaxHeaderBytesRejectsOversizedRequest/a_handful_of_hops_still_fits_under_8KiB`
- `TestMaxHeaderBytesRejectsOversizedRequest/a_proxy_chain_that_kept_appending_instead_of_replacing_blows_the_budget`
- `TestMaxHeaderValueCountDoesNotExist`

All twelve (counting subtests) pass under `go1.27rc1`. `go vet ./06-net-http/...`
is clean. `go test -race ./06-net-http/...` is clean.

## Connection counts and byte counts measured

These are from a representative local run (`go1.27rc1`, this machine, idle).
They are not committed as Phase B numbers; Phase B reruns everything serially
and those committed results are the ones a post may cite. They are here so a
reviewer of this directory does not have to re-derive what "the numbers look
like" from scratch.

**RFC 9218 priority (`TestClientPriorityChangesServeOrder`)**, four streams
(two `u=0` "receipt-urgent", two `u=7,i` "ledger-bulk") sharing a
65535-byte connection-level flow control window (`http.HTTP2Config.MaxReceiveBufferPerConnection`,
the minimum `net/http` accepts) against a per-stream window of 4MiB (kept
deliberately larger than any single 1MiB response body, so no stream's own
window is ever the binding constraint: see priority.go's package comment for
why that split matters). `RunPriorityExperiment` snapshots how many bytes the
server had actually written per stream, server-side, at the moment every
reader was known to be stalled and had not yet read a single body byte:

- Prioritisation active (`DisableClientPriority: false`): the two urgent
  streams held 66.7% to 80% of the bytes written during the stall across
  sampled runs; the two bulk streams held 20% to 33.3%.
- `DisableClientPriority: true` (round robin): the split moved close to the
  even 50/50 a priority-blind four-stream connection should produce, sampled
  between 40% and 60% either way.
- `X-Forwarded-For` present without `DisableClientPriority`
  (`TestIntermediaryHeaderDisablesClientPriority`): same round-robin range as
  above, confirming the header disables prioritisation even though the
  server's `DisableClientPriority` field is `false`.
- Connections accepted: 1, every run, for every subtest, proven via
  `countconn.Listener.AcceptedCount()`, not inferred from client-side
  `httptrace.GotConnInfo.Reused`. See the discrepancy below on why that
  distinction turned out to matter.

**HTTP/1 automatic body draining (`TestAutomaticBodyDrainingControlsConnectionReuse`)**,
five sequential polls of a status endpoint, body never read, only `Close`d:

- 32KiB body (under the 256KiB `maxPostCloseReadBytes` budget): 1 connection
  accepted across 5 polls.
- 320KiB body (over the budget): 5 connections accepted across 5 polls, one
  per poll, exactly.

Both numbers were 100% reproducible across the sampling done while writing
this directory (10/10 and more), because the 320KiB case does not depend on
timing at all (`resp.ContentLength` alone decides `tryDrain` before any read
is attempted) and the 32KiB case, once the timing finding below was
accounted for, did not depend on timing either in practice: the 256KiB/50ms
budget is enormously larger than what a 32KiB body needs on loopback.

**Header limits (`TestMaxHeaderBytesRejectsOversizedRequest`)**, gateway
`MaxHeaderBytes` set to 8KiB:

- 1 hop (≈200 bytes of `X-Trace-Context`): `200 OK`, handler reached.
- 10 hops (≈2000 bytes): `200 OK`, handler reached.
- 100 hops (≈20000 bytes, comfortably past budget): `431 Request Header
  Fields Too Large`, handler not reached, response body exactly
  `"431 Request Header Fields Too Large"`.

## Every release-note / brief discrepancy found

### 1. `MaxHeaderValueCount` does not exist in `go1.27rc1`

The brief for this directory said to search `src/net/http/` for
`MaxHeaderValueCount` as background reading, and asked for a test showing a
server rejecting a request via that field. It does not exist anywhere in
`go1.27rc1`:

```
$ grep -rn "MaxHeaderValueCount" /Users/ajitem/sdk/go1.27rc1/
$ echo $?
1
```

Zero matches across the entire GOROOT, not just `net/http`. It is not in
`api/go1.27.txt` (the machine-checked public API diff for this release), not
in `net/http`, not in `net/textproto`, not in the bundled
`net/http/internal/http2`. `api/go1.27.txt`'s only two `net/http` lines are:

```
pkg net/http, type Server struct, DisableClientPriority bool #75500
pkg net/http/httptest, func NewTestServer(testing.TB, http.Handler) *Server #76608
```

Neither is a header-count limit. **This directory does not claim
`MaxHeaderValueCount` exists, and the post must not either.** What actually
rejects an oversized request header set in `go1.27rc1`, unchanged from long
before this release, is `http.Server.MaxHeaderBytes`: a total byte budget
across the request line and every header key and value combined, not a count
of values on any one header. `headerlimits.go` and
`headerlimits_test.go` build and test against that real field instead, and
`TestMaxHeaderValueCountDoesNotExist` pins the absence with a `reflect`
check so a future rc that adds the field would be caught rather than silently
leaving the post's claim stale in the other direction.

**This also means the root `README.md`'s `06-net-http` row is currently
inaccurate.** It reads (as of the commit this directory was built against):

> RFC 9218 client priority handling and `DisableClientPriority`, automatic
> request body draining proven by a counting listener rather than asserted,
> and `MaxHeaderValueCount` rejecting a request.

`README.md` is a shared file this directory's agent was told not to edit.
Whoever does the Phase A merge or writes post 7 needs to change that clause to
something like "and `MaxHeaderBytes` rejecting an oversized request (there is
no `MaxHeaderValueCount` in `go1.27rc1`)". Flagging it here rather than
quietly working around it, per the shared brief's instruction.

### 2. Proving HTTP/2 connection reuse needs a warm-up request, and the reason is a real, general finding

Not a release-note discrepancy, but a finding worth carrying into the post
because it generalises past this one experiment. Four goroutines calling
`client.Do` concurrently against an HTTP/2 host neither has talked to before
can each open their own TCP and TLS connection, racing to be the one the
connection pool keeps, on **both** `go1.27rc1` and `go1.26.5` (checked
directly against both). The client's own view of this is misleading:
`httptrace.GotConnInfo.Reused` reports `true` for the requests that lost the
race, because by the time they observe a connection it is already the winning,
shared `http2.ClientConn`. Only a server-side accept count catches the extra
handshakes. `countconn.Listener` is exactly the tool for this, which is
presumably why the shared brief built it before assigning this directory.
`WarmUpConnection` in `priority.go` (issuing and fully finishing one request
before any concurrent burst) is what turns "the server accepted one
connection" from a coin flip into a proof; its doc comment has the full
mechanism and file/line references into
`src/net/http/internal/http2/client_conn_pool.go`.

### 3. Making RFC 9218 prioritisation observable needs the connection window, specifically, to be the scarce resource

Also not a release-note discrepancy, but a design point worth the post
explaining rather than glossing: shrinking both the per-stream and the
connection-level flow control windows together does not make the write
scheduler's choice observable, because if every stream's own window is
smaller than the connection window divided across the streams, each stream
just fills its own cap independently and the scheduler never has to arbitrate
between them. It has to be the *shared* connection-level window that's scarce.
`Gateway.Client` in `priority.go` keeps the per-stream window at 4MiB
(comfortably larger than any single 1MiB response body) and only the
connection-level window at `net/http`'s minimum (65535 bytes,
`src/net/http/internal/http2/config.go`'s `setConfigDefaults`, which replaces
anything smaller with a 1GiB default).

### 4. Measuring HTTP/2 prioritisation by "who finishes first" does not work on loopback; it has to be measured mid-stall, server-side

A third design point, not a release-note discrepancy: the first version of
`RunPriorityExperiment` compared how much of each body had arrived by the time
the fastest stream finished. On loopback, once a reader starts consuming a
body, WINDOW_UPDATEs round-trip in tens of microseconds, so once any reading
starts at all the whole multi-megabyte transfer completes in single-digit
milliseconds regardless of which scheduler is active, and the difference
between the two schedulers gets diluted almost to nothing. The measurement
that survives this is "how much data did the server actually manage to write
while every reader was deliberately blocked and had not read a single byte
yet", taken via a `ProgressTracker` the handler itself credits inside
`ReportHandler.ServeHTTP` (crediting happens the moment `w.Write` returns,
which for a handler that is outrunning its flow control window means the call
has already blocked until the scheduler picked this stream and window credit
existed). This is why `RunPriorityExperiment` takes an explicit `stallFor`
duration and a `ProgressTracker`, rather than racing readers against
`io.Copy` and comparing arrival order.

### 5. Which HEADERS frame the server sees first is a genuine, uncontrolled race, and the priority test retries because of it

Also not a release-note discrepancy: the priority tests fire four HTTP/2
requests from four goroutines. Which one's HEADERS frame the server's single
per-connection write loop serialises first is decided by Go's own goroutine
scheduler, not by anything this test controls, and a handler goroutine's own
`Write` calls are subject to the same scheduling. Sampled directly while
writing this file: a single attempt at the `TestClientPriorityChangesServeOrder`
threshold met it on 27 of 28 runs. `priority_test.go` retries up to 5 times
(`priorityMaxAttempts`) before failing, which is documented in place as a
defence against Go-scheduler noise, not against a broken scheduler: if RFC
9218 prioritisation, or the round-robin fallback, genuinely stopped working,
every attempt would fail identically and the retry would not save it.

### 6. `Close` on an undrained response body is not synchronous with the connection returning to the idle pool

A genuine, reportable timing finding: closing a response body that still
needs `maybeDrainBody` to run returns as soon as the drain has been handed off
to the transport's read loop (the `eofc` channel unblocks `earlyCloseFn`'s
receive the moment `tryDrain` is true, not once the drain has actually
finished). Firing the very next request immediately after `Close` returns,
with no gap at all, races that still-running drain: the idle pool has nothing
to hand back yet, so the transport opens a fresh connection instead of
reusing the one about to become idle. Measured directly: with a zero-length
gap between polls, 10 out of 10 trials of five polls against an easily
drainable 32KiB body opened more than one connection; with any gap from 1ms to
5ms tried, 0 out of 10 did. `PollWithoutDraining` in `drain.go` takes an
explicit `interval` parameter for exactly this reason (its doc comment has the
numbers), and the tests in `drain_test.go` use 5ms for margin. **The post
should mention this**: "close the body and the connection goes back into the
pool" is the headline behaviour, but it is not instantaneous, and a caller
that fires requests back-to-back with no gap at all can still see extra
connections even for a body well under the drain budget.

## What the post must not claim

- Must not say `MaxHeaderValueCount` exists, is checked, or rejects anything
  in `go1.27rc1`. It does not exist. Use `MaxHeaderBytes`.
- Must not claim HTTP/2 connection reuse from client-side belief
  (`httptrace.GotConnInfo.Reused`) alone; that field can read `true` for a
  request that still caused its own extra TCP/TLS handshake. Cite the
  server-side accepted count instead, as this directory's tests do.
- Must not claim closing a response body makes a connection *immediately*
  reusable; there is a real (small, sub-millisecond-to-low-millisecond) gap
  between `Close` returning and the connection actually going idle when a
  drain was needed. Finding 6 above has the numbers.
- Must not claim a fixed percentage split for RFC 9218 prioritisation (e.g.
  "urgent streams get 100% of bandwidth"); the measured split varied run to
  run (66.7%-80% urgent share in local sampling) because of the genuine
  scheduling races in finding 5. The honest claim is directional and
  comparative: prioritised runs clearly favour the `u=0` streams over an even
  four-way split, round-robin runs land close to even, and the *direction* of
  that difference is reliable even though the exact number is not.
- Must not restate any number in this file as a Phase B result. Everything
  above is from local, single-machine sampling done while writing the tests,
  explicitly to validate the test design, not to report. Phase B's serial,
  idle-machine run in `results/06-net-http.txt` is what a post may cite for
  test pass/fail and for the deterministic connection/byte counts.

## `internal/countconn` fit

Used as directed: `countconn.NewListener` wraps every `httptest.Server`'s
`net.Listener` in this directory (both the HTTP/2 gateway in `priority.go` and
the HTTP/1 gateway in `drain.go`), and `AcceptedCount()` is the entire proof
mechanism for every connection-reuse claim above. Nothing in `countconn` was
missing for this directory's needs; `NewConn`'s byte counters were not needed
here (no byte-on-the-wire measurement in this directory, unlike `05-mldsa`),
only `NewListener` and `AcceptedCount()`. Not reimplemented, not edited.
