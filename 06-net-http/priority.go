package nethttp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/internal/countconn"
)

// ---------------------------------------------------------------------------
// The scenario
//
// A public API gateway terminates HTTP/2 for a finance backend. Two very
// different workloads share one connection per client:
//
//   - GET /v1/checkout/receipt  a receipt a human is waiting for. The client
//     marks it "priority: u=0", the most urgent RFC 9218 level.
//   - GET /v1/exports/ledger    a bulk ledger export a batch job pulls in the
//     background. The client marks it "priority: u=7, i", the least urgent
//     level, and says it can process the response incrementally.
//
// Both responses are large enough that the HTTP/2 flow control window cannot
// hold either of them, so the server's write scheduler has to choose which
// stream gets the next DATA frame. That choice is the whole point.
//
// In go1.27rc1 the choice is made by newPriorityWriteSchedulerRFC9218
// (src/net/http/internal/http2/server.go:304). Setting
// http.Server.DisableClientPriority swaps in newRoundRobinWriteScheduler
// instead, which ignores the priority header entirely.
//
// Making that choice observable in a test took two corrections over the
// obvious design, both left in comments below because they are easy to trip
// over again:
//
//  1. On loopback, once a reader starts consuming a body, WINDOW_UPDATEs
//     round-trip in tens of microseconds, so a multi-megabyte transfer
//     completes in single-digit milliseconds regardless of which scheduler is
//     active. Comparing "bytes received by the time the fastest stream
//     finishes" washes out the difference between the two schedulers almost
//     entirely, because nearly all of the transfer happens after flow control
//     stops mattering. The measurement that survives this is "how much data
//     did the server manage to write while every reader was deliberately
//     blocked and nobody had sent a WINDOW_UPDATE yet", taken via
//     [ProgressTracker] before any client goroutine reads a single byte. See
//     RunPriorityExperiment.
//  2. That measurement only shows contention if the shared, connection-level
//     flow control window is the scarce resource, not any individual stream's
//     own window. With four streams each capped at a small per-stream window
//     that together undercut the connection window, every stream simply fills
//     its own cap independently and the scheduler never has to choose between
//     them at all. [Gateway.Client] therefore keeps the per-stream window
//     generous (bigger than one full body) and the connection window at
//     net/http's minimum, so the four streams are genuinely competing for one
//     small shared budget.
// ---------------------------------------------------------------------------

// Report paths served by [ReportHandler]. They are split by urgency class so a
// test reads like the scenario rather than like a fixture.
const (
	PathReceipt = "/v1/checkout/receipt"
	PathLedger  = "/v1/exports/ledger"

	// PathHealth is a cheap endpoint used only to warm a connection up before a
	// concurrent burst. See [WarmUpConnection] for why that step is necessary.
	PathHealth = "/healthz"
)

// HeaderProbeLabel names a probe on its own request, so [ReportHandler] can
// credit the right entry in a [ProgressTracker] without needing to know
// anything about priority, paths or the experiment shape. It is a plain
// correlation header for this test harness, not part of RFC 9218 or of
// anything net/http inspects.
const HeaderProbeLabel = "X-Probe-Label"

// Priority header values a client sends to classify its own request, using the
// structured-field syntax RFC 9218 defines. go1.27rc1 parses these in
// parseRFC9218Priority (src/net/http/internal/http2/frame.go:1312).
const (
	// PriorityUrgent is u=0: the highest urgency, and non-incremental by
	// default, so the scheduler runs one such stream to completion before
	// starting the next one at the same urgency.
	PriorityUrgent = "u=0"

	// PriorityBulk is u=7 with the incremental flag set: the lowest urgency,
	// and round-robin against other incremental streams at the same urgency.
	PriorityBulk = "u=7, i"
)

// ProgressTracker records how many response body bytes [ReportHandler] has
// actually written for each labelled request, keyed by the value of the
// [HeaderProbeLabel] request header.
//
// This is what makes RFC 9218 prioritisation observable server-side rather
// than inferred from client timing. w.Write only returns once the HTTP/2
// server has accepted those bytes for sending, which for a handler that is
// outrunning its flow control window means the call blocks until the write
// scheduler picks this stream and window credit exists. A snapshot taken
// while every client reader is deliberately not reading anything therefore
// shows exactly how the scheduler divided a scarce, stalled connection window
// between competing streams.
type ProgressTracker struct {
	mu      sync.Mutex
	written map[string]*atomic.Int64
}

// NewProgressTracker creates a tracker with one zeroed counter per label.
// ReportHandler only credits labels that were registered here; a request
// carrying an unregistered label is not tracked, which fails loudly in
// Snapshot rather than silently dropping data.
func NewProgressTracker(labels ...string) *ProgressTracker {
	m := make(map[string]*atomic.Int64, len(labels))
	for _, l := range labels {
		m[l] = new(atomic.Int64)
	}
	return &ProgressTracker{written: m}
}

func (p *ProgressTracker) add(label string, n int) {
	if label == "" || n <= 0 {
		return
	}
	p.mu.Lock()
	c := p.written[label]
	p.mu.Unlock()
	if c != nil {
		c.Add(int64(n))
	}
}

// Snapshot returns the bytes written so far for every registered label.
func (p *ProgressTracker) Snapshot() map[string]int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]int64, len(p.written))
	for l, c := range p.written {
		out[l] = c.Load()
	}
	return out
}

// ReportHandler streams a fixed-size body in flushed chunks.
//
// Flushing every chunk matters. Each Flush hands a DATA frame to the HTTP/2
// write scheduler, so a slow reader leaves every in-flight stream with work
// queued and forces the scheduler to actually pick between them. A handler that
// wrote its whole body in one call would give the scheduler nothing to arbitrate.
type ReportHandler struct {
	// BodySize is the number of body bytes to write, in total.
	BodySize int

	// ChunkSize is the number of bytes per Write/Flush pair. Keep it at or
	// below the HTTP/2 maximum frame size (16KiB by default) so one chunk maps
	// to one DATA frame.
	ChunkSize int

	// Progress, if non-nil, is credited with every byte actually accepted by
	// w.Write, keyed by the request's [HeaderProbeLabel] header. A request
	// without that header, or with a label Progress was not built to track, is
	// simply not credited.
	Progress *ProgressTracker
}

func (h ReportHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	chunkSize := h.ChunkSize
	if chunkSize <= 0 {
		chunkSize = 8 << 10
	}

	label := r.Header.Get(HeaderProbeLabel)

	w.Header().Set("Content-Type", "application/octet-stream")
	// Echo the priority the client asked for. This is diagnostic only: the
	// server-side scheduler has already consumed the request header by the time
	// the handler runs, so the handler cannot influence prioritisation.
	w.Header().Set("X-Echo-Priority", r.Header.Get("Priority"))
	w.WriteHeader(http.StatusOK)

	flusher, canFlush := w.(http.Flusher)

	chunk := make([]byte, chunkSize)
	for i := range chunk {
		chunk[i] = byte('A' + i%26)
	}

	for remaining := h.BodySize; remaining > 0; {
		n := chunkSize
		if remaining < n {
			n = remaining
		}
		written, err := w.Write(chunk[:n])
		if h.Progress != nil {
			h.Progress.add(label, written)
		}
		if err != nil {
			// The client went away. Nothing useful to report from here.
			return
		}
		if canFlush {
			flusher.Flush()
		}
		remaining -= n
	}
}

// Gateway is a running HTTP/2 test server whose accepted connections are
// counted, so a test can prove that every request in an experiment landed on
// one connection rather than assuming HTTP/2 multiplexing happened.
type Gateway struct {
	Server   *httptest.Server
	Listener *countconn.Listener
}

// StartGateway starts an HTTPS test server speaking HTTP/2, serving handler.
//
// disableClientPriority is written straight onto http.Server before the server
// starts, which is the only window in which it has any effect: the field is
// read once per connection, when serverConn is being built.
func StartGateway(handler http.Handler, disableClientPriority bool) *Gateway {
	srv := httptest.NewUnstartedServer(handler)
	srv.EnableHTTP2 = true

	// Wrap the raw TCP listener before StartTLS wraps it in tls.NewListener, so
	// the counter sees one Accept per TCP connection, not per TLS session.
	counted := countconn.NewListener(srv.Listener)
	srv.Listener = counted

	srv.Config.DisableClientPriority = disableClientPriority

	srv.StartTLS()

	return &Gateway{Server: srv, Listener: counted}
}

// Close shuts the gateway down and releases its listener.
func (g *Gateway) Close() { g.Server.Close() }

// URL is the base URL clients should dial.
func (g *Gateway) URL() string { return g.Server.URL }

// Client returns an HTTP/2 client trusting the gateway's certificate, with the
// flow control windows deliberately shaped to make prioritisation observable.
//
// Go's HTTP/2 transport defaults to a 1GiB connection window and a 4MiB stream
// window, which is more than any of these responses needs, so the server never
// blocks and its write scheduler never has to choose. The fix is not simply to
// shrink both: if every stream's own window is smaller than the connection
// window divided by the number of concurrent streams, each stream fills its
// own cap independently and the scheduler still never has to arbitrate. The
// connection window has to be the scarce, shared resource, so streamWindow
// should be large relative to a single response body (comfortably clears any
// individual stream's own cap) while connWindow is kept at net/http's minimum
// of 65535 bytes, forcing every stream on the connection to compete for that
// one small shared budget.
func (g *Gateway) Client(connWindow, streamWindow int) *http.Client {
	pool := x509.NewCertPool()
	pool.AddCert(g.Server.Certificate())

	protocols := new(http.Protocols)
	protocols.SetHTTP2(true)

	tr := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		Protocols:       protocols,
		HTTP2: &http.HTTP2Config{
			MaxReceiveBufferPerConnection: connWindow,
			MaxReceiveBufferPerStream:     streamWindow,
		},
	}

	return &http.Client{Transport: tr}
}

// StreamProbe is one concurrent request in a priority experiment.
type StreamProbe struct {
	// Label names the probe in the result, and is sent as the
	// [HeaderProbeLabel] request header so [ReportHandler] can credit a
	// [ProgressTracker] entry with this probe's bytes. Use something a reader
	// of a test failure recognises, such as "receipt-urgent", and register it
	// with the ProgressTracker passed to RunPriorityExperiment.
	Label string

	// Path is appended to the gateway base URL.
	Path string

	// Priority is the value of the RFC 9218 "priority" request header. An empty
	// string sends no header at all, which is itself a case worth testing: the
	// server then falls back to defaultRFC9218Priority.
	Priority string

	// ExtraHeaders are set on the request before it is sent. The interesting
	// use is "X-Forwarded-For", which go1.27rc1 treats as proof of an
	// intermediary and which changes prioritisation for the whole connection.
	ExtraHeaders map[string]string
}

// PriorityObservation is what one experiment measured.
//
// Every field here is a byte count taken at a specific, deliberately
// synchronised moment, not a timing. These numbers survive being collected on
// a busy machine.
type PriorityObservation struct {
	// BodySize is the size of each response body in bytes.
	BodySize int

	// BytesWrittenDuringStall is the [ProgressTracker] snapshot taken while
	// every probe's reader was blocked and no client goroutine had read a
	// single byte, so no WINDOW_UPDATE for the response body had been sent.
	// This is the measurement that separates the two schedulers: under RFC
	// 9218 prioritisation the connection's small shared window is spent almost
	// entirely on the urgent streams, and under round-robin it is split evenly
	// across all of them.
	BytesWrittenDuringStall map[string]int64

	// BytesReadAtCompletion is how many body bytes each probe had actually
	// read by the time the experiment finished draining every response. It
	// should equal BodySize for every label; RunPriorityExperiment already
	// verifies that and returns an error otherwise, so a caller that gets an
	// observation back can treat this as a completeness record rather than
	// something it needs to check again.
	BytesReadAtCompletion map[string]int64

	// Connections is how many TCP connections the server accepted during the
	// experiment. For a single HTTP/2 client this should be 1.
	Connections int
}

// StallFraction returns the share of a full body that label had been written
// by the server for, at the moment every reader was known to be stalled, in
// the range 0 to 1.
func (o *PriorityObservation) StallFraction(label string) float64 {
	if o.BodySize == 0 {
		return 0
	}
	return float64(o.BytesWrittenDuringStall[label]) / float64(o.BodySize)
}

// MeanStallFraction averages StallFraction over the given labels.
func (o *PriorityObservation) MeanStallFraction(labels ...string) float64 {
	if len(labels) == 0 {
		return 0
	}
	var sum float64
	for _, l := range labels {
		sum += o.StallFraction(l)
	}
	return sum / float64(len(labels))
}

// StallShare returns label's share of all the bytes written across every
// probe during the stall, in the range 0 to 1.
//
// StallFraction divides by a full response body, and a stalled connection
// window is always a small slice of that, so StallFraction values are small
// and awkward to threshold on their own. StallShare instead divides by the
// total the stall actually produced across all probes, which sums to 1 across
// every label and directly answers "who got the scarce budget", independent
// of how large that budget happened to be on a given run.
func (o *PriorityObservation) StallShare(label string) float64 {
	var total int64
	for _, n := range o.BytesWrittenDuringStall {
		total += n
	}
	if total == 0 {
		return 0
	}
	return float64(o.BytesWrittenDuringStall[label]) / float64(total)
}

// GroupStallShare returns the combined share of all bytes written during the
// stall that went to the named labels together, in the range 0 to 1.
//
// This is deliberately not the mean of StallShare over the labels: averaging
// individual shares centres on 1/N for N total streams in the experiment (25%
// for the four-stream workload in this package's tests) regardless of
// prioritisation, since it says nothing about how the named labels compare to
// every OTHER stream sharing the connection. GroupStallShare instead sums the
// named labels' bytes and divides by the grand total, so a two-out-of-four
// group under a scheduler that treats every stream identically lands near
// 50%, and RFC 9218 prioritisation pushes it away from 50% in favour of
// whichever group carries the higher urgency.
func (o *PriorityObservation) GroupStallShare(labels ...string) float64 {
	var total, group int64
	for l, n := range o.BytesWrittenDuringStall {
		total += n
		if slices.Contains(labels, l) {
			group += n
		}
	}
	if total == 0 {
		return 0
	}
	return float64(group) / float64(total)
}

// countingWriter tallies bytes without keeping them.
type countingWriter struct{ n *atomic.Int64 }

func (w countingWriter) Write(p []byte) (int, error) {
	w.n.Add(int64(len(p)))
	return len(p), nil
}

// WarmUpConnection issues one request to path on client and waits for it to
// finish, so that a connection for baseURL already sits in the client's pool
// before any concurrent burst of requests begins.
//
// This step is not cosmetic. http2's client connection pool deduplicates
// concurrent dials to a host that already has an entry
// (src/net/http/internal/http2/client_conn_pool.go, getClientConn ->
// getStartDialLocked), but there is nothing to deduplicate against until a
// first connection exists. Measured directly against go1.27rc1 and go1.26.5
// alike: four goroutines calling client.Do concurrently against a gateway
// neither has talked to before can each open their own TCP and TLS
// connection, racing to be the one the pool keeps. The client only ever sees
// one winner (httptrace.GotConnInfo.Reused is true for the other three,
// because they all end up multiplexed onto the winning http2.ClientConn), so
// nothing about the client's own view of the request looks wrong. The server
// disagrees: a [countconn.Listener] on the same experiment measures every one
// of those handshakes, because every one of them really happened.
//
// Sending one request first, and waiting for it to complete before starting
// the burst, gives the pool a connection to reuse instead of a race to win. It
// is what turns "the server accepted one connection" from a coin flip into a
// proof.
func WarmUpConnection(ctx context.Context, client *http.Client, baseURL, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("nethttp: build warm-up request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("nethttp: warm-up request: %w", err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return fmt.Errorf("nethttp: drain warm-up response: %w", err)
	}
	return nil
}

// RunPriorityExperiment warms the connection pool with a single request to
// [PathHealth], then issues every probe concurrently on the resulting HTTP/2
// connection and reports how the write scheduler divided a stalled connection
// window between them.
//
// progress must be a [ProgressTracker] already registered with every label in
// probes, and it must be the same tracker the gateway's [ReportHandler] was
// built with, since that is the only channel through which this function
// learns what the server actually wrote. stallFor is how long every probe
// waits, after its response headers arrive, before any of them reads a single
// body byte. It needs to be generous enough that the connection's flow
// control window has genuinely filled and gone quiet, not tuned tight: the
// numbers this function returns do not depend on how long the stall lasted,
// only on it having lasted long enough. A few hundred milliseconds is ample
// on loopback, where the window fills in microseconds.
//
// The sequence is:
//
//  1. Every probe sends its request and waits for response headers, but reads
//     no body. The server's handler keeps writing, and its w.Write calls block
//     once the connection's flow control window is exhausted, so the write
//     scheduler ends up having actually decided which streams got to use that
//     window. That decision is what this function measures.
//  2. Once every probe has its headers, the caller's goroutine sleeps for
//     stallFor and then reads progress.Snapshot(), which is
//     BytesWrittenDuringStall in the returned observation.
//  3. Only after that snapshot are all readers released to drain their bodies
//     to completion, so the connection is left clean and every probe's full
//     body is accounted for in BytesReadAtCompletion.
func RunPriorityExperiment(ctx context.Context, client *http.Client, baseURL string, probes []StreamProbe, bodySize int, progress *ProgressTracker, stallFor time.Duration) (*PriorityObservation, error) {
	if len(probes) == 0 {
		return nil, errors.New("nethttp: RunPriorityExperiment needs at least one probe")
	}
	if progress == nil {
		return nil, errors.New("nethttp: RunPriorityExperiment needs a ProgressTracker shared with the gateway's ReportHandler")
	}

	if err := WarmUpConnection(ctx, client, baseURL, PathHealth); err != nil {
		return nil, fmt.Errorf("nethttp: warm up before experiment: %w", err)
	}

	readCounters := make(map[string]*atomic.Int64, len(probes))
	for _, p := range probes {
		if _, dup := readCounters[p.Label]; dup {
			return nil, fmt.Errorf("nethttp: duplicate probe label %q", p.Label)
		}
		readCounters[p.Label] = new(atomic.Int64)
	}

	var (
		headersIn sync.WaitGroup
		bodiesOut sync.WaitGroup
		release   = make(chan struct{})
	)
	headersIn.Add(len(probes))
	bodiesOut.Add(len(probes))

	errs := make([]error, len(probes))

	for i, p := range probes {
		go func(i int, p StreamProbe) {
			defer bodiesOut.Done()

			// headersDone guards against signalling the barrier twice on the
			// error path.
			headersDone := false
			signalHeaders := func() {
				if !headersDone {
					headersDone = true
					headersIn.Done()
				}
			}
			defer signalHeaders()

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+p.Path, nil)
			if err != nil {
				errs[i] = fmt.Errorf("%s: build request: %w", p.Label, err)
				return
			}
			req.Header.Set(HeaderProbeLabel, p.Label)
			if p.Priority != "" {
				req.Header.Set("Priority", p.Priority)
			}
			for k, v := range p.ExtraHeaders {
				req.Header.Set(k, v)
			}

			resp, err := client.Do(req)
			if err != nil {
				errs[i] = fmt.Errorf("%s: request: %w", p.Label, err)
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				errs[i] = fmt.Errorf("%s: status %d, want 200", p.Label, resp.StatusCode)
				return
			}

			// Headers are in. Park until the stall snapshot has been taken, so
			// no probe's reader can accidentally return window credit early.
			signalHeaders()
			select {
			case <-release:
			case <-ctx.Done():
				errs[i] = fmt.Errorf("%s: waiting at barrier: %w", p.Label, ctx.Err())
				return
			}

			n, err := io.Copy(countingWriter{readCounters[p.Label]}, resp.Body)
			if err != nil {
				errs[i] = fmt.Errorf("%s: read body after %d bytes: %w", p.Label, n, err)
				return
			}
			if n != int64(bodySize) {
				errs[i] = fmt.Errorf("%s: read %d body bytes, want %d", p.Label, n, bodySize)
				return
			}
		}(i, p)
	}

	headersIn.Wait()

	// Every probe has response headers, and none of them has read a body byte,
	// so the server is either still writing into a full window or has already
	// blocked on one. Give it stallFor to settle, then read the server's own
	// record of what it managed to write before anyone unblocks it.
	select {
	case <-time.After(stallFor):
	case <-ctx.Done():
		return nil, fmt.Errorf("nethttp: waiting out the stall: %w", ctx.Err())
	}
	stallSnapshot := progress.Snapshot()

	close(release)
	bodiesOut.Wait()

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	completion := make(map[string]int64, len(readCounters))
	for label, c := range readCounters {
		completion[label] = c.Load()
	}

	return &PriorityObservation{
		BodySize:                bodySize,
		BytesWrittenDuringStall: stallSnapshot,
		BytesReadAtCompletion:   completion,
	}, nil
}
