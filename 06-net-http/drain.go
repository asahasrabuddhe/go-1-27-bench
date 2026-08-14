package nethttp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/internal/countconn"
)

// ---------------------------------------------------------------------------
// The scenario
//
// A monitoring client polls a streaming job-status endpoint once a second to
// check whether a batch job is still running. It only reads the status code
// and a small "Latest-Event" response header; it does not care about the
// rest of the body, and closes it immediately rather than draining it by
// hand.
//
// net/http's HTTP/1 transport does that draining automatically, on the
// caller's behalf, so the underlying TCP connection can still go back into
// the idle pool for the client's next poll. Closing a response body before
// reading it to EOF makes the transport itself try to read up to
// maxPostCloseReadBytes (256KiB) within maxPostCloseReadTime (50ms)
// (src/net/http/transport.go:2418-2440, maybeDrainBody), and it skips that
// attempt entirely, with no timing involved, when Content-Length is already
// known to exceed the 256KiB budget
// (src/net/http/transport.go:2605, tryDrain := !bodyEOF && resp.ContentLength
// <= maxPostCloseReadBytes).
//
// A response the transport can't or won't drain forces a fresh connection for
// the caller's next request. This file proves both halves of that with a
// counting listener, not by trusting what the client believes:
// [StreamHandler] serves a status body of a configurable size with an
// explicit Content-Length, so which side of the 256KiB budget a given test
// case falls on is decided up front rather than depending on timing.
//
// One more piece of timing turned out to matter, and it is a genuine finding
// rather than scenario colour: Close returning does not mean the drain has
// finished and the connection is back in the idle pool. See the doc comment
// on [PollWithoutDraining] for the mechanism and the numbers behind it.
// ---------------------------------------------------------------------------

// MaxPostCloseReadBytes mirrors the unexported maxPostCloseReadBytes constant
// in src/net/http/transport.go. It is not something this package can import,
// so it is copied here, in one place, for every test in this directory to
// size its bodies against.
const MaxPostCloseReadBytes = 256 << 10 // 256KiB

// StreamHandler serves a fixed-size status body behind a real
// Content-Length header, so a client that never reads the body still knows
// exactly how large it was.
type StreamHandler struct {
	// BodySize is the number of body bytes to write, announced up front via
	// Content-Length.
	BodySize int
}

func (h StreamHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	// The one piece of the response a caller in this scenario actually reads.
	w.Header().Set("Latest-Event", "job-running")
	w.Header().Set("Content-Length", strconv.Itoa(h.BodySize))
	w.WriteHeader(http.StatusOK)

	chunk := make([]byte, 4096)
	for i := range chunk {
		chunk[i] = '.'
	}
	for remaining := h.BodySize; remaining > 0; {
		n := len(chunk)
		if remaining < n {
			n = remaining
		}
		if _, err := w.Write(chunk[:n]); err != nil {
			// The client went away, which is exactly what this scenario
			// expects it to do without draining. Nothing more to write.
			return
		}
		remaining -= n
	}
}

// StreamGateway is a running HTTP/1 test server whose accepted connections
// are counted, so a test can prove connection reuse server-side rather than
// trusting the client's own belief about which connection it used.
type StreamGateway struct {
	Server   *httptest.Server
	Listener *countconn.Listener
}

// StartStreamGateway starts a plain HTTP test server serving handler, with
// its listener wrapped for accept counting.
func StartStreamGateway(handler http.Handler) *StreamGateway {
	srv := httptest.NewUnstartedServer(handler)

	counted := countconn.NewListener(srv.Listener)
	srv.Listener = counted

	srv.Start()

	return &StreamGateway{Server: srv, Listener: counted}
}

// Close shuts the gateway down.
func (g *StreamGateway) Close() { g.Server.Close() }

// URL is the base URL clients should dial.
func (g *StreamGateway) URL() string { return g.Server.URL }

// PollWithoutDraining issues n sequential GET requests to url on client,
// waiting interval between each one, checking the status code and the
// Latest-Event header on every response, and closing every response body
// immediately without ever reading from it. That last part is the behaviour
// under test: a caller that trusts net/http to drain the body on its behalf,
// the way a real status-polling client would, rather than one written to be a
// well-behaved io.Copy(io.Discard, ...) citizen.
//
// interval exists because of a real timing finding, not for pacing: Close on
// a response whose body still needs draining returns as soon as
// maybeDrainBody has been handed off to run (transport.go's readLoop sends on
// the eofc channel the moment tryDrain is true, unblocking earlyCloseFn's
// receive on that same channel), not once draining has actually finished and
// the connection has been returned to the idle pool. Firing the next request
// immediately after Close returns, with no gap at all, races that
// still-running drain: the pool has nothing idle to hand back yet, so the
// transport dials a fresh connection instead of waiting for one. Measured
// directly: with interval=0, ten out of ten trials of five polls against a
// drainable body opened more than one connection; with interval>=1ms, zero
// out of ten did, across every duration tried from 1ms to 5ms. A real
// status-polling client naturally has this gap (it polls once a second, not
// in a tight loop), so interval also happens to make the scenario more
// realistic, but it earns its place in this signature because of the race,
// not the realism.
func PollWithoutDraining(ctx context.Context, client *http.Client, url string, n int, interval time.Duration) error {
	for i := range n {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return fmt.Errorf("poll %d: build request: %w", i, err)
		}

		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("poll %d: request: %w", i, err)
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("poll %d: status %d, want %d", i, resp.StatusCode, http.StatusOK)
		}
		if got, want := resp.Header.Get("Latest-Event"), "job-running"; got != want {
			resp.Body.Close()
			return fmt.Errorf("poll %d: Latest-Event = %q, want %q", i, got, want)
		}

		// The point under test: close without ever calling Read. No io.Copy,
		// no io.Discard, nothing that would drain the body by hand.
		if err := resp.Body.Close(); err != nil {
			return fmt.Errorf("poll %d: close body: %w", i, err)
		}

		if i < n-1 && interval > 0 {
			time.Sleep(interval)
		}
	}
	return nil
}
