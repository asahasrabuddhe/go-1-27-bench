package nethttp_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	nethttp "github.com/asahasrabuddhe/go-1-27-bench/06-net-http"
)

const (
	// priorityBodySize is large enough that the connection's flow control
	// window (well under 200KiB, see priorityConnWindow below) cannot come
	// close to holding it, so a stalled connection genuinely has to leave most
	// of every body unsent.
	priorityBodySize = 1 << 20 // 1 MiB

	// priorityChunkSize is one write and one Flush, so one DATA frame.
	priorityChunkSize = 8 << 10

	// priorityConnWindow is 65535, the minimum net/http accepts for
	// HTTP2Config.MaxReceiveBufferPerConnection (see setConfigDefaults in
	// src/net/http/internal/http2/config.go, which replaces anything smaller
	// with a 1GiB default). This is the scarce resource four streams compete
	// for.
	//
	// priorityStreamWindow is comfortably larger than priorityBodySize, so no
	// individual stream's own window ever becomes the binding constraint. If
	// it were smaller, each stream would simply fill its own cap independently
	// of the others and the write scheduler would never have to choose between
	// them; see the second numbered point in priority.go's package-level
	// comment.
	priorityConnWindow   = 65535
	priorityStreamWindow = 4 << 20

	// priorityStallFor is how long every probe's reader waits, after its
	// response headers arrive, before reading any body byte. It is a
	// synchronisation delay, not a measured value: nothing in this file
	// records how long anything took. On loopback the connection window above
	// fills in low tens of microseconds, so 300ms leaves three orders of
	// magnitude of margin.
	priorityStallFor = 300 * time.Millisecond

	// The connection's 65535-byte window is a small slice of a 1MiB body,
	// which is why assertions in this file compare the bulk streams' combined
	// share of the bytes the stall actually produced (see
	// PriorityObservation.GroupStallShare), rather than a fraction of the full
	// body. A scheduler that treats all four streams identically (measured:
	// both DisableClientPriority and the X-Forwarded-For case land in the
	// 46.7% to 53.3% range across repeated runs) gives the two bulk streams
	// close to half of that budget. Prioritisation measurably pulls that down
	// (measured around 33%). The thresholds below sit with margin on both
	// sides of the gap between those two clusters.
	maxBulkStallShareWhenPrioritised = 0.40
	minBulkStallShareWhenRoundRobin  = 0.35
	maxBulkStallShareWhenRoundRobin  = 0.65

	// priorityMaxAttempts bounds the retries the two functions below allow for
	// a single stall-share assertion.
	//
	// Two independent races affect a single run of this experiment, and
	// neither is under this package's control: which goroutine's HEADERS
	// frame reaches the server first (net/http's HTTP/2 transport serialises
	// concurrent client.Do calls in whatever order the Go scheduler hands
	// them off, not the order probes appear in gatewayProbes), and how
	// promptly each stream's own handler goroutine has a chunk queued for the
	// write scheduler to pick up (Pop only ever chooses among frames that are
	// already queued; a scheduler cannot prioritise a stream that has nothing
	// ready to send). Measured directly while writing this file: a single
	// attempt met the threshold on 27 of 28 sampled runs. Retrying insulates
	// the suite from that remaining sliver of scheduler noise without hiding
	// an actually broken feature: if RFC 9218 prioritisation, or the
	// round-robin fallback, genuinely stopped working, the effect would not
	// appear on any attempt, and every attempt would fail identically.
	priorityMaxAttempts = 5
)

// runWithRetries calls attempt up to priorityMaxAttempts times, stopping at
// the first one that succeeds. attempt returns ok=false and a reason instead
// of calling t.Errorf directly, so a transient scheduling race on an early
// attempt does not fail the test; only exhausting every attempt does, and in
// that case every attempt's reason is reported.
func runWithRetries(t *testing.T, attempt func(attemptNum int) (ok bool, reason string)) {
	t.Helper()
	var reasons []string
	for i := 1; i <= priorityMaxAttempts; i++ {
		ok, reason := attempt(i)
		if ok {
			if i > 1 {
				t.Logf("succeeded on attempt %d/%d after: %v", i, priorityMaxAttempts, reasons)
			}
			return
		}
		reasons = append(reasons, fmt.Sprintf("attempt %d: %s", i, reason))
	}
	t.Errorf("did not meet the threshold in any of %d attempts:\n%s", priorityMaxAttempts, joinLines(reasons))
}

func joinLines(lines []string) string {
	out := ""
	for _, l := range lines {
		out += "  " + l + "\n"
	}
	return out
}

const (
	labelUrgentA = "receipt-urgent-a"
	labelUrgentB = "receipt-urgent-b"
	labelBulkA   = "ledger-bulk-a"
	labelBulkB   = "ledger-bulk-b"
)

var allProbeLabels = []string{labelUrgentA, labelUrgentB, labelBulkA, labelBulkB}

// gatewayProbes is the four-stream workload every priority test runs: two
// latency-critical receipt fetches and two background ledger exports, all
// multiplexed on one HTTP/2 connection.
func gatewayProbes(extra map[string]string) []nethttp.StreamProbe {
	return []nethttp.StreamProbe{
		{Label: labelUrgentA, Path: nethttp.PathReceipt, Priority: nethttp.PriorityUrgent, ExtraHeaders: extra},
		{Label: labelUrgentB, Path: nethttp.PathReceipt, Priority: nethttp.PriorityUrgent, ExtraHeaders: extra},
		{Label: labelBulkA, Path: nethttp.PathLedger, Priority: nethttp.PriorityBulk, ExtraHeaders: extra},
		{Label: labelBulkB, Path: nethttp.PathLedger, Priority: nethttp.PriorityBulk, ExtraHeaders: extra},
	}
}

// newGatewayMux builds the handler tree, wiring every path's ReportHandler to
// the same tracker so RunPriorityExperiment's stall snapshot reflects every
// probe.
func newGatewayMux(tracker *nethttp.ProgressTracker) http.Handler {
	h := nethttp.ReportHandler{BodySize: priorityBodySize, ChunkSize: priorityChunkSize, Progress: tracker}
	mux := http.NewServeMux()
	mux.Handle(nethttp.PathReceipt, h)
	mux.Handle(nethttp.PathLedger, h)
	mux.HandleFunc(nethttp.PathHealth, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// TestClientPriorityChangesServeOrder is the headline test for this directory.
//
// It runs the identical four-stream workload twice, changing exactly one field,
// http.Server.DisableClientPriority, and measures how much of each bulk export
// the server had managed to write into the connection's stalled flow control
// window before any client goroutine read a single body byte.
func TestClientPriorityChangesServeOrder(t *testing.T) {
	tests := []struct {
		name                  string
		disableClientPriority bool

		// checkBulk validates the bulk streams' combined share of the bytes
		// the stall actually produced, returning why it failed instead of
		// calling t.Errorf directly so runWithRetries can decide whether a
		// given attempt's result is worth retrying.
		checkBulk func(share float64) (ok bool, reason string)
	}{
		{
			name:                  "rfc9218 scheduler honours client priority",
			disableClientPriority: false,
			checkBulk: func(share float64) (bool, string) {
				if share > maxBulkStallShareWhenPrioritised {
					return false, fmt.Sprintf("bulk streams held %.1f%% of the bytes written during the stall, want at most %.1f%%; a fair priority-blind split would be 50%%, so the u=0 header did not take effect",
						share*100, maxBulkStallShareWhenPrioritised*100)
				}
				return true, ""
			},
		},
		{
			name:                  "DisableClientPriority falls back to round robin",
			disableClientPriority: true,
			checkBulk: func(share float64) (bool, string) {
				if share < minBulkStallShareWhenRoundRobin || share > maxBulkStallShareWhenRoundRobin {
					return false, fmt.Sprintf("bulk streams held %.1f%% of the bytes written during the stall, want between %.1f%% and %.1f%%; round-robin should split close to the fair 50%% regardless of the u=0 header",
						share*100, minBulkStallShareWhenRoundRobin*100, maxBulkStallShareWhenRoundRobin*100)
				}
				return true, ""
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runWithRetries(t, func(attemptNum int) (bool, string) {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()

				tracker := nethttp.NewProgressTracker(allProbeLabels...)
				gw := nethttp.StartGateway(newGatewayMux(tracker), tc.disableClientPriority)
				defer gw.Close()

				client := gw.Client(priorityConnWindow, priorityStreamWindow)
				defer client.Transport.(*http.Transport).CloseIdleConnections()

				obs, err := nethttp.RunPriorityExperiment(ctx, client, gw.URL(), gatewayProbes(nil), priorityBodySize, tracker, priorityStallFor)
				if err != nil {
					t.Fatalf("priority experiment: %v", err)
				}
				obs.Connections = gw.Listener.AcceptedCount()

				logObservation(t, obs)

				// Connections and completeness are structural properties of
				// the experiment, not part of what a retry is meant to
				// smooth over: a failure here always fails the test outright.
				if obs.Connections != 1 {
					t.Fatalf("server accepted %d connections, want 1; the four streams were not multiplexed", obs.Connections)
				}
				for _, label := range allProbeLabels {
					if got := obs.BytesReadAtCompletion[label]; got != priorityBodySize {
						t.Fatalf("%s: read %d bytes by completion, want %d", label, got, priorityBodySize)
					}
				}

				urgentShare := obs.GroupStallShare(labelUrgentA, labelUrgentB)
				bulkShare := obs.GroupStallShare(labelBulkA, labelBulkB)
				t.Logf("attempt %d: urgent group stall share: %.1f%%, bulk group stall share: %.1f%%", attemptNum, urgentShare*100, bulkShare*100)

				return tc.checkBulk(bulkShare)
			})
		})
	}
}

// TestIntermediaryHeaderDisablesClientPriority records a behaviour of
// go1.27rc1 that is easy to trip over and is not in the release note text.
//
// MetaHeadersFrame.rfc9218Priority (src/net/http/internal/http2/frame.go:1653)
// treats a "via", "forwarded" or "x-forwarded-for" request header as proof that
// an intermediary is in the path. serverConn.processHeaders
// (src/net/http/internal/http2/server.go:1940) then latches that on the
// connection and stops consulting the priority header for every later request
// on it, forcing u=3 incremental, which is round-robin.
//
// Nearly every reverse proxy adds X-Forwarded-For. So a server behind one gets
// round-robin whether or not it set DisableClientPriority.
func TestIntermediaryHeaderDisablesClientPriority(t *testing.T) {
	runWithRetries(t, func(attemptNum int) (bool, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		tracker := nethttp.NewProgressTracker(allProbeLabels...)
		gw := nethttp.StartGateway(newGatewayMux(tracker), false) // priority left enabled
		defer gw.Close()

		client := gw.Client(priorityConnWindow, priorityStreamWindow)
		defer client.Transport.(*http.Transport).CloseIdleConnections()

		// One cheap request first, carrying the proxy header. It is what
		// latches serverConn.hasIntermediary, and it also warms the client's
		// connection pool the same way WarmUpConnection does inside
		// RunPriorityExperiment: see that function's doc comment for why a
		// cold concurrent burst is not a reliable way to get a single
		// accepted connection. Warming with this specific request, rather
		// than letting RunPriorityExperiment's own warm-up run first, matters
		// here for a second reason: on the very first request of a
		// connection the urgency from the priority header is still applied,
		// and only the incremental default flips. From the second request
		// onwards the header is ignored outright. So this request has to be
		// the one that opens the connection.
		warmup, err := http.NewRequestWithContext(ctx, http.MethodGet, gw.URL()+nethttp.PathHealth, nil)
		if err != nil {
			t.Fatalf("build warmup request: %v", err)
		}
		warmup.Header.Set("X-Forwarded-For", "203.0.113.7")
		resp, err := client.Do(warmup)
		if err != nil {
			t.Fatalf("warmup request: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("warmup status %d, want 204", resp.StatusCode)
		}

		probes := gatewayProbes(map[string]string{"X-Forwarded-For": "203.0.113.7"})
		obs, err := nethttp.RunPriorityExperiment(ctx, client, gw.URL(), probes, priorityBodySize, tracker, priorityStallFor)
		if err != nil {
			t.Fatalf("priority experiment: %v", err)
		}
		obs.Connections = gw.Listener.AcceptedCount()

		logObservation(t, obs)

		if obs.Connections != 1 {
			t.Fatalf("server accepted %d connections, want 1; the warmup and the four streams must share a connection for this test to mean anything", obs.Connections)
		}

		bulkShare := obs.GroupStallShare(labelBulkA, labelBulkB)
		t.Logf("attempt %d: bulk group stall share: %.1f%%", attemptNum, bulkShare*100)

		if bulkShare < minBulkStallShareWhenRoundRobin || bulkShare > maxBulkStallShareWhenRoundRobin {
			return false, fmt.Sprintf("bulk streams held %.1f%% of the bytes written during the stall, want between %.1f%% and %.1f%%; X-Forwarded-For was expected to force round-robin despite the u=0 header",
				bulkShare*100, minBulkStallShareWhenRoundRobin*100, maxBulkStallShareWhenRoundRobin*100)
		}
		return true, ""
	})
}

// TestDisableClientPriorityFieldExists pins the API shape the post quotes.
// If the field is renamed or retyped before the final release, this fails
// rather than the post quietly going stale.
func TestDisableClientPriorityFieldExists(t *testing.T) {
	f, ok := reflect.TypeOf(http.Server{}).FieldByName("DisableClientPriority")
	if !ok {
		t.Fatal("http.Server has no DisableClientPriority field")
	}
	if got, want := f.Type.Kind(), reflect.Bool; got != want {
		t.Errorf("http.Server.DisableClientPriority is %v, want %v", got, want)
	}
}

func logObservation(t *testing.T, obs *nethttp.PriorityObservation) {
	t.Helper()
	t.Logf("connections accepted: %d", obs.Connections)
	t.Logf("body size: %d bytes", obs.BodySize)
	for _, label := range allProbeLabels {
		t.Logf("  %-18s %8d bytes written during stall (%.2f%%), %8d bytes read at completion",
			label, obs.BytesWrittenDuringStall[label], obs.StallFraction(label)*100, obs.BytesReadAtCompletion[label])
	}
}
