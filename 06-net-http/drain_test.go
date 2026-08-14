package nethttp_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	nethttp "github.com/asahasrabuddhe/go-1-27-bench/06-net-http"
)

// TestAutomaticBodyDrainingControlsConnectionReuse is table-driven across a
// status body small enough for net/http's automatic drain-on-close to
// consume, and one deliberately larger than the 256KiB budget it will drain.
// Both cases poll the same number of times without ever reading a response
// body; only the body size differs. The server-side accepted-connection count
// is the proof, not anything read back from the client.
func TestAutomaticBodyDrainingControlsConnectionReuse(t *testing.T) {
	const pollCount = 5

	// pollInterval is the gap PollWithoutDraining waits between polls. Its doc
	// comment has the full story: Close returning does not mean a needed
	// drain has finished, so firing the next request immediately (interval=0)
	// races the still-running drain and defeats reuse even for a body well
	// under the 256KiB budget. Measured directly: interval=0 opened more than
	// one connection in ten out of ten trials; every interval from 1ms to 5ms
	// tried opened exactly one connection in ten out of ten. 5ms is used here
	// for margin, not because 1ms was seen to fail.
	const pollInterval = 5 * time.Millisecond

	tests := []struct {
		name                string
		bodySize            int
		wantAcceptedByPoll5 int
	}{
		{
			// Comfortably under nethttp.MaxPostCloseReadBytes (256KiB), so
			// transport.go's tryDrain check passes and every close drains
			// the body within the 50ms budget on loopback. One connection
			// should carry all 5 polls.
			name:                "small status body drains and the connection is reused",
			bodySize:            32 << 10, // 32KiB
			wantAcceptedByPoll5: 1,
		},
		{
			// Over nethttp.MaxPostCloseReadBytes, so tryDrain is false before any
			// attempt is made (resp.ContentLength alone decides it; nothing
			// here depends on the 50ms timer). Every poll must open its own
			// connection.
			name:                "oversized status body is not drained and every poll pays for a new connection",
			bodySize:            nethttp.MaxPostCloseReadBytes + (64 << 10), // 320KiB
			wantAcceptedByPoll5: pollCount,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gw := nethttp.StartStreamGateway(nethttp.StreamHandler{BodySize: tc.bodySize})
			defer gw.Close()

			client := &http.Client{}
			defer client.CloseIdleConnections()

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			if err := nethttp.PollWithoutDraining(ctx, client, gw.URL(), pollCount, pollInterval); err != nil {
				t.Fatalf("polling: %v", err)
			}

			got := gw.Listener.AcceptedCount()
			t.Logf("body size: %d bytes, polls: %d, connections accepted: %d", tc.bodySize, pollCount, got)

			if got != tc.wantAcceptedByPoll5 {
				t.Errorf("server accepted %d connections across %d polls, want %d", got, pollCount, tc.wantAcceptedByPoll5)
			}
		})
	}
}

// TestDrainedConnectionCarriesFreshRequestsCorrectly is the sanity check
// behind the reuse proof above: a connection that automatic draining kept
// alive has to still behave like a normal HTTP/1 connection for the next
// request, not just report a low accept count. Each poll's status and
// Latest-Event header were already checked inside PollWithoutDraining; this
// test adds a request that DOES read its body, sent immediately after a run
// of undrained polls on what should be the same reused connection, to prove
// the connection is still functionally correct, not merely still open.
func TestDrainedConnectionCarriesFreshRequestsCorrectly(t *testing.T) {
	const bodySize = 16 << 10 // comfortably under nethttp.MaxPostCloseReadBytes

	gw := nethttp.StartStreamGateway(nethttp.StreamHandler{BodySize: bodySize})
	defer gw.Close()

	client := &http.Client{}
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := nethttp.PollWithoutDraining(ctx, client, gw.URL(), 3, 5*time.Millisecond); err != nil {
		t.Fatalf("polling: %v", err)
	}

	// The same race PollWithoutDraining's doc comment describes applies to
	// its own last poll: that call returns as soon as its final Close does,
	// which is not necessarily after that close's drain has finished and the
	// connection is back in the idle pool. Without this gap, the follow-up
	// request below would sometimes race that drain and open a second
	// connection, which is a real finding but not the one this test is
	// checking for.
	time.Sleep(5 * time.Millisecond)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gw.URL(), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	body := make([]byte, bodySize)
	n, err := io.ReadFull(resp.Body, body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if n != bodySize {
		t.Errorf("read %d bytes, want %d", n, bodySize)
	}
	for i, b := range body {
		if b != '.' {
			t.Fatalf("body[%d] = %q, want '.'", i, b)
		}
	}

	if got := gw.Listener.AcceptedCount(); got != 1 {
		t.Errorf("server accepted %d connections, want 1; the follow-up request should have reused the same connection as the three undrained polls", got)
	}
}
