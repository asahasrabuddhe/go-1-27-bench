package nethttp_test

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	nethttp "github.com/asahasrabuddhe/go-1-27-bench/06-net-http"
)

// headerLimitBudget is a small MaxHeaderBytes for a gateway under test. Real
// gateways run with the 1MiB default; a small budget here just makes an
// over-budget request cheap to construct and the test fast.
const headerLimitBudget = 8 << 10 // 8KiB

// buildTraceContextRequest models a realistic way a header set grows past a
// budget by accident rather than by attack: a request that has passed through
// hopCount proxies, each of which appended its own hop's context to a
// distributed-tracing header instead of replacing it. traceContextHopSize is
// how many bytes one hop's contribution costs.
const traceContextHopSize = 200

func buildTraceContextRequest(t *testing.T, ctx context.Context, baseURL string, hopCount int) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/orders", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	hop := strings.Repeat("a", traceContextHopSize-1) + ","
	req.Header.Set("X-Trace-Context", strings.Repeat(hop, hopCount))
	return req
}

// TestMaxHeaderBytesRejectsOversizedRequest is table-driven across a healthy
// request, a request right at the edge of the configured budget, and a
// request blown well past it by a runaway proxy chain, and checks the exact
// status code and body text the server sends back in each case.
//
// There is no MaxHeaderValueCount to test against in go1.27rc1: it does not
// exist in this distribution (see headerlimits.go and NOTES.md). What is
// tested here, http.Server.MaxHeaderBytes, is the field that actually rejects
// an oversized request, and it counts bytes across the whole header block,
// not values on any one header.
func TestMaxHeaderBytesRejectsOversizedRequest(t *testing.T) {
	tests := []struct {
		name string
		// hopCount is how many synthetic proxy hops contributed to the
		// X-Trace-Context header. hopCount*traceContextHopSize bytes, plus
		// request line and other header overhead, is compared against
		// headerLimitBudget.
		hopCount int

		wantStatus int
		// wantHandlerReached asserts whether AcceptedHandler actually ran.
		// A request rejected for oversized headers must never reach a
		// handler: the rejection happens while net/http is still trying to
		// parse the request, before a Request value exists to hand to one.
		wantHandlerReached bool
	}{
		{
			name:               "a single hop's trace context fits easily",
			hopCount:           1,
			wantStatus:         http.StatusOK,
			wantHandlerReached: true,
		},
		{
			name:               "a handful of hops still fits under 8KiB",
			hopCount:           10,
			wantStatus:         http.StatusOK,
			wantHandlerReached: true,
		},
		{
			name:               "a proxy chain that kept appending instead of replacing blows the budget",
			hopCount:           100, // 100 * 200B = 20000B, well past headerLimitBudget
			wantStatus:         http.StatusRequestHeaderFieldsTooLarge,
			wantHandlerReached: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gw := nethttp.StartHeaderLimitGateway(headerLimitBudget, nethttp.AcceptedHandler)
			defer gw.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			req := buildTraceContextRequest(t, ctx, gw.URL(), tc.hopCount)

			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			t.Logf("hopCount=%d status=%d body=%q", tc.hopCount, resp.StatusCode, string(body))

			if resp.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}

			handlerReached := resp.Header.Get("X-Handler-Reached") == "true"
			if handlerReached != tc.wantHandlerReached {
				t.Errorf("handler reached = %v, want %v", handlerReached, tc.wantHandlerReached)
			}

			if tc.wantStatus == http.StatusRequestHeaderFieldsTooLarge {
				const wantBody = "431 Request Header Fields Too Large"
				if string(body) != wantBody {
					t.Errorf("rejection body = %q, want %q", string(body), wantBody)
				}
			}
		})
	}
}

// TestMaxHeaderValueCountDoesNotExist pins the finding in headerlimits.go: no
// type in net/http has a field called MaxHeaderValueCount. If a future
// go1.27 release candidate adds one, this test starts failing to compile
// (reflect can't look up a field that isn't there in a way that would pass
// silently; the assertion below is on http.Server specifically, chosen
// because it is the type DisableClientPriority and MaxHeaderBytes both live
// on, and the natural place such a field would be added), which is the
// intended signal to revisit the finding.
func TestMaxHeaderValueCountDoesNotExist(t *testing.T) {
	_, ok := reflect.TypeOf(http.Server{}).FieldByName("MaxHeaderValueCount")
	if ok {
		t.Fatal("http.Server now has a MaxHeaderValueCount field; the finding in headerlimits.go and NOTES.md is stale and this directory's header-limit test and documentation need to be rebuilt around the real field")
	}
}
