# 06-net-http

`net/http` behaviour in `go1.27rc1`: RFC 9218 client-priority handling on an
HTTP/2 server, automatic HTTP/1 response body draining and the connection
reuse it enables, and what actually limits request header size.

Written and benchmarked against `go1.27rc1`, cut from `release-branch.go1.27`
on 18 June 2026. The release notes carried a draft warning at the time of
writing. Final release is 25 August 2026.

Backs part of
[Post 7: net/http and the testing toolchain](https://ajitem.com/blog/go-1-27-net-http-testing-toolchain),
alongside [`07-testing-toolchain`](../07-testing-toolchain), built separately.
Post 7 is a survey across both directories, not a single-thesis piece.

## What this shows

1. **RFC 9218 client priority on an HTTP/2 server** (`priority.go`,
   `priority_test.go`). An API gateway multiplexes a latency-critical
   `GET /v1/checkout/receipt` (client-marked `priority: u=0`) against a
   background `GET /v1/exports/ledger` (`priority: u=7, i`) on one HTTP/2
   connection with a deliberately scarce, shared flow-control window. The
   server's write scheduler, `priorityWriteSchedulerRFC9218`
   (`src/net/http/internal/http2/server.go:304`), has to choose which stream
   gets the connection's limited budget while every reader is stalled. The
   same server with `http.Server.DisableClientPriority` set swaps in a
   round-robin scheduler instead, and the difference is measured server-side,
   not inferred from the client. A third test shows that an `X-Forwarded-For`
   header disables prioritisation for the whole connection even when
   `DisableClientPriority` is left `false`, a behaviour that is easy to trip
   over and is not called out in the field's doc comment.

2. **Automatic HTTP/1 body draining and the connection reuse it buys**
   (`drain.go`, `drain_test.go`). A status-polling client reads only a
   response header and closes the body without ever reading it, the way a
   real "is this job still running" poller would. `net/http`'s transport
   drains an unread body on `Close` when `Content-Length` is at or under a
   256KiB budget (`maxPostCloseReadBytes`,
   `src/net/http/transport.go:2418`), which is what lets the connection go
   back into the idle pool for the next poll instead of being torn down.
   Reuse is proven with a `countconn.Listener` counting accepted TCP
   connections server-side; five polls against a drainable body accept one
   connection, five polls against a body over the budget accept five.

3. **What actually rejects an oversized request header set** (`headerlimits.go`,
   `headerlimits_test.go`). This directory's brief pointed at a field called
   `MaxHeaderValueCount`. It does not exist anywhere in `go1.27rc1` (see
   `NOTES.md` for the exact search). What does exist and does the rejecting is
   `http.Server.MaxHeaderBytes`, a total byte budget across the request line
   and every header combined, unchanged from long before this release. A
   request from a proxy chain that kept appending to a trace-context header
   instead of replacing it gets back exactly
   `431 Request Header Fields Too Large`, captured verbatim in the test.

## Run it

```bash
GOTOOLCHAIN=local go1.27rc1 test -v ./06-net-http/...
GOTOOLCHAIN=local go1.27rc1 vet ./06-net-http/...
GOTOOLCHAIN=local go1.27rc1 test -race ./06-net-http/...
```

From the companion repo root. See the root
[`README.md`](https://github.com/asahasrabuddhe/go-1-27-bench/tree/main) for
toolchain setup and [`ENVIRONMENT.md`](https://github.com/asahasrabuddhe/go-1-27-bench/blob/main/ENVIRONMENT.md)
for the hardware these were run on.

Committed Phase B results for this directory live at
[`results/06-net-http.txt`](https://github.com/asahasrabuddhe/go-1-27-bench/blob/main/results/06-net-http.txt)
once Phase B has run; nothing timing-related is claimed from this directory
before then. Connection counts and byte counts in `NOTES.md` are deterministic
and were sampled directly while building these tests.

## Captured output

A representative local run, `go1.27rc1`, this machine, otherwise idle
(individual byte counts vary run to run for the reasons `NOTES.md` documents;
the pass/fail outcome and the shape of the numbers do not):

```
=== RUN   TestAutomaticBodyDrainingControlsConnectionReuse
=== RUN   TestAutomaticBodyDrainingControlsConnectionReuse/small_status_body_drains_and_the_connection_is_reused
    drain_test.go:73: body size: 32768 bytes, polls: 5, connections accepted: 1
=== RUN   TestAutomaticBodyDrainingControlsConnectionReuse/oversized_status_body_is_not_drained_and_every_poll_pays_for_a_new_connection
    drain_test.go:73: body size: 327680 bytes, polls: 5, connections accepted: 5
--- PASS: TestAutomaticBodyDrainingControlsConnectionReuse (0.06s)
    --- PASS: TestAutomaticBodyDrainingControlsConnectionReuse/small_status_body_drains_and_the_connection_is_reused (0.03s)
    --- PASS: TestAutomaticBodyDrainingControlsConnectionReuse/oversized_status_body_is_not_drained_and_every_poll_pays_for_a_new_connection (0.03s)
=== RUN   TestDrainedConnectionCarriesFreshRequestsCorrectly
--- PASS: TestDrainedConnectionCarriesFreshRequestsCorrectly (0.02s)
=== RUN   TestMaxHeaderBytesRejectsOversizedRequest
=== RUN   TestMaxHeaderBytesRejectsOversizedRequest/a_single_hop's_trace_context_fits_easily
    headerlimits_test.go:105: hopCount=1 status=200 body=""
=== RUN   TestMaxHeaderBytesRejectsOversizedRequest/a_handful_of_hops_still_fits_under_8KiB
    headerlimits_test.go:105: hopCount=10 status=200 body=""
=== RUN   TestMaxHeaderBytesRejectsOversizedRequest/a_proxy_chain_that_kept_appending_instead_of_replacing_blows_the_budget
    headerlimits_test.go:105: hopCount=100 status=431 body="431 Request Header Fields Too Large"
--- PASS: TestMaxHeaderBytesRejectsOversizedRequest (0.50s)
    --- PASS: TestMaxHeaderBytesRejectsOversizedRequest/a_single_hop's_trace_context_fits_easily (0.00s)
    --- PASS: TestMaxHeaderBytesRejectsOversizedRequest/a_handful_of_hops_still_fits_under_8KiB (0.00s)
    --- PASS: TestMaxHeaderBytesRejectsOversizedRequest/a_proxy_chain_that_kept_appending_instead_of_replacing_blows_the_budget (0.50s)
=== RUN   TestMaxHeaderValueCountDoesNotExist
--- PASS: TestMaxHeaderValueCountDoesNotExist (0.00s)
=== RUN   TestClientPriorityChangesServeOrder
=== RUN   TestClientPriorityChangesServeOrder/rfc9218_scheduler_honours_client_priority
    priority_test.go:205: connections accepted: 1
    priority_test.go:205: body size: 1048576 bytes
    priority_test.go:205:   receipt-urgent-a      32768 bytes written during stall (3.12%),  1048576 bytes read at completion
    priority_test.go:205:   receipt-urgent-b      49152 bytes written during stall (4.69%),  1048576 bytes read at completion
    priority_test.go:205:   ledger-bulk-a         16384 bytes written during stall (1.56%),  1048576 bytes read at completion
    priority_test.go:205:   ledger-bulk-b         24576 bytes written during stall (2.34%),  1048576 bytes read at completion
    priority_test.go:221: attempt 1: urgent group stall share: 66.7%, bulk group stall share: 33.3%
=== RUN   TestClientPriorityChangesServeOrder/DisableClientPriority_falls_back_to_round_robin
    priority_test.go:205: connections accepted: 1
    priority_test.go:205: body size: 1048576 bytes
    priority_test.go:205:   receipt-urgent-a      16384 bytes written during stall (1.56%),  1048576 bytes read at completion
    priority_test.go:205:   receipt-urgent-b      32768 bytes written during stall (3.12%),  1048576 bytes read at completion
    priority_test.go:205:   ledger-bulk-a         32768 bytes written during stall (3.12%),  1048576 bytes read at completion
    priority_test.go:205:   ledger-bulk-b         40960 bytes written during stall (3.91%),  1048576 bytes read at completion
    priority_test.go:221: attempt 1: urgent group stall share: 40.0%, bulk group stall share: 60.0%
--- PASS: TestClientPriorityChangesServeOrder (0.64s)
    --- PASS: TestClientPriorityChangesServeOrder/rfc9218_scheduler_honours_client_priority (0.32s)
    --- PASS: TestClientPriorityChangesServeOrder/DisableClientPriority_falls_back_to_round_robin (0.32s)
=== RUN   TestIntermediaryHeaderDisablesClientPriority
    priority_test.go:286: connections accepted: 1
    priority_test.go:286: body size: 1048576 bytes
    priority_test.go:286:   receipt-urgent-a      16384 bytes written during stall (1.56%),  1048576 bytes read at completion
    priority_test.go:286:   receipt-urgent-b      32768 bytes written during stall (3.12%),  1048576 bytes read at completion
    priority_test.go:286:   ledger-bulk-a         32768 bytes written during stall (3.12%),  1048576 bytes read at completion
    priority_test.go:286:   ledger-bulk-b         40960 bytes written during stall (3.91%),  1048576 bytes read at completion
    priority_test.go:293: attempt 1: bulk group stall share: 60.0%
--- PASS: TestIntermediaryHeaderDisablesClientPriority (0.32s)
=== RUN   TestDisableClientPriorityFieldExists
--- PASS: TestDisableClientPriorityFieldExists (0.00s)
PASS
ok  	github.com/asahasrabuddhe/go-1-27-bench/06-net-http	1.749s
```

## Discrepancies from the brief

`MaxHeaderValueCount` does not exist in `go1.27rc1`. Full detail, including
the exact search that established that and what it means for the root
`README.md`'s description of this directory, is in `NOTES.md`.
