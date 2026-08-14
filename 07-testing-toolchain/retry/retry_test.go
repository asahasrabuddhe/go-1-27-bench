// Package retry_test exercises the retrying HTTP client against an in-memory
// test server inside a synctest bubble.
//
// Two go1.27rc1 features carry these tests:
//
//   - httptest.NewTestServer, which serves over an in-memory network rather
//     than a loopback socket. A goroutine blocked reading a real socket is not
//     durably blocked, so a synctest bubble containing one never becomes idle
//     and its clock never advances. The in-memory network removes that.
//
//   - synctest.Sleep, which is time.Sleep followed by synctest.Wait. Without
//     the Wait, a test that sleeps for exactly as long as the code under test
//     races it to the wakeup and the winner is unpredictable.
//
// Because the bubble clock is fake, every wall-clock assertion below is exact.
// The schedules are asserted in microseconds, not compared against a
// tolerance band, and they are reproducible on any machine at any load.
package retry_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/07-testing-toolchain/retry"
)

// ingestPolicy is the schedule a metrics agent would use when shipping a batch
// to an ingest endpoint: back off quickly at first, cap the wait so a long
// outage does not park a batch for minutes, and give up after five attempts.
//
// Jitter is nil throughout this file. Production would set it; a test that
// asserts an exact schedule cannot.
var ingestPolicy = retry.Policy{
	MaxAttempts:       5,
	Base:              250 * time.Millisecond,
	Multiplier:        2,
	Cap:               2 * time.Second,
	RespectRetryAfter: true,
}

// scriptedHandler replays a fixed sequence of responses and records the bubble
// clock offset at which each request arrived.
//
// The recorder is mutex-guarded because the handler runs on a server goroutine
// while the test goroutine reads the result. The critical sections never
// block, so they never stall the bubble: a goroutine waiting on a mutex is not
// durably blocked, and one that could not make progress would deadlock the
// bubble rather than advance its clock.
type scriptedHandler struct {
	start     time.Time
	responses []response

	mu       sync.Mutex
	arrivals []time.Duration
	bodies   []string
}

// response is one scripted reply. A zero RetryAfter means the header is
// omitted entirely.
type response struct {
	status     int
	retryAfter string // value of the Retry-After header, if any
	body       string
}

func (h *scriptedHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := new(strings.Builder)
	// Draining the body matters: an undrained request body stops the
	// connection being reused, which would change the shape of the test.
	if r.Body != nil {
		fmt.Fprint(body, readAll(r.Body))
	}

	h.mu.Lock()
	n := len(h.arrivals)
	h.arrivals = append(h.arrivals, time.Since(h.start))
	h.bodies = append(h.bodies, body.String())
	h.mu.Unlock()

	// Past the end of the script, keep replaying the last entry. That models
	// an upstream that stays broken rather than one that runs out of replies.
	resp := h.responses[min(n, len(h.responses)-1)]
	if resp.retryAfter != "" {
		w.Header().Set("Retry-After", resp.retryAfter)
	}
	w.WriteHeader(resp.status)
	if resp.body != "" {
		fmt.Fprint(w, resp.body)
	}
}

func (h *scriptedHandler) snapshot() (arrivals []time.Duration, bodies []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]time.Duration(nil), h.arrivals...), append([]string(nil), h.bodies...)
}

func readAll(r interface{ Read([]byte) (int, error) }) string {
	var sb strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := r.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String()
		}
	}
}

// micros converts a slice of durations to whole microseconds so that failures
// print a schedule a reader can check by hand rather than a wall of
// nanoseconds.
func micros(ds []time.Duration) []int64 {
	out := make([]int64, len(ds))
	for i, d := range ds {
		out[i] = d.Microseconds()
	}
	return out
}

// TestClientBackoffSchedule is the centrepiece. It asserts the exact
// microsecond offset of every request the client makes, for a range of
// upstream behaviours.
//
// The arithmetic is worth writing out once. With Base=250ms, Multiplier=2 and
// Cap=2s the delays after attempts 1..4 are 250ms, 500ms, 1s and 2s (the
// fourth is 2s capped down from 2s exactly, the fifth would be capped from
// 4s). Cumulative offsets are therefore 0, 250ms, 750ms, 1.75s, 3.75s.
func TestClientBackoffSchedule(t *testing.T) {
	tests := []struct {
		name string
		// policy overrides ingestPolicy when non-nil.
		policy *retry.Policy
		// responses is the upstream script.
		responses []response
		// wantArrivalsMicros is the expected request arrival offset, in
		// microseconds of bubble clock, for every request the server saw.
		wantArrivalsMicros []int64
		// wantStatus is the status code the caller finally observes. Zero
		// means the call returned an error instead.
		wantStatus int
		// wantErrAttempts, when non-zero, is the attempt count carried by the
		// returned *retry.Error.
		wantErrAttempts int
	}{
		{
			// The upstream is healthy. No backoff runs at all, so the whole
			// call completes at offset zero on the fake clock.
			name:               "first attempt succeeds",
			responses:          []response{{status: http.StatusAccepted}},
			wantArrivalsMicros: []int64{0},
			wantStatus:         http.StatusAccepted,
		},
		{
			// Two 503s then a success. This is the common shape of a rolling
			// deploy: the ingest fleet is briefly short of healthy backends.
			name: "two 503s then accepted",
			responses: []response{
				{status: http.StatusServiceUnavailable},
				{status: http.StatusServiceUnavailable},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 250_000, 750_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// The upstream never recovers. All five attempts are spent and the
			// exponential curve flattens at the 2s cap on the last delay.
			name:               "exhausts all attempts on persistent 503",
			responses:          []response{{status: http.StatusServiceUnavailable}},
			wantArrivalsMicros: []int64{0, 250_000, 750_000, 1_750_000, 3_750_000},
			wantErrAttempts:    5,
		},
		{
			// 400 is the client's own fault. Retrying it would waste the
			// upstream's time and never succeed, so the client stops at one
			// attempt and hands the response back.
			name:               "does not retry 400",
			responses:          []response{{status: http.StatusBadRequest}},
			wantArrivalsMicros: []int64{0},
			wantStatus:         http.StatusBadRequest,
		},
		{
			// 429 with Retry-After in delta-seconds. The server's number wins
			// over the client's computed 250ms, so attempt two lands at 3s
			// rather than 250ms. Attempt three uses the computed delay for
			// attempt 2, which is 500ms, giving 3.5s.
			name: "retry-after seconds overrides computed backoff",
			responses: []response{
				{status: http.StatusTooManyRequests, retryAfter: "3"},
				{status: http.StatusServiceUnavailable},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 3_000_000, 3_500_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// A Retry-After shorter than the computed backoff must not shorten
			// it. Honouring a 10ms Retry-After after a 503 storm would let a
			// misconfigured upstream talk the client out of backing off.
			name: "retry-after shorter than computed backoff is ignored",
			responses: []response{
				{status: http.StatusTooManyRequests, retryAfter: "0"},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 250_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// Retry-After is clamped to MaxRetryAfter, which is a separate
			// ceiling from the computed-backoff Cap: a server saying "come
			// back in an hour" is trusted more than the client's own guess,
			// so it is allowed past Cap, just not without limit. Setting
			// MaxRetryAfter above Cap here makes that distinction visible:
			// the clamp lands at 5s, not at the 2s backoff Cap.
			name: "retry-after longer than MaxRetryAfter is clamped",
			policy: &retry.Policy{
				MaxAttempts:       5,
				Base:              250 * time.Millisecond,
				Multiplier:        2,
				Cap:               2 * time.Second,
				RespectRetryAfter: true,
				MaxRetryAfter:     5 * time.Second,
			},
			responses: []response{
				{status: http.StatusServiceUnavailable, retryAfter: "3600"},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 5_000_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// A garbage Retry-After falls back to the computed schedule rather
			// than failing the request.
			name: "unparseable retry-after falls back to computed backoff",
			responses: []response{
				{status: http.StatusServiceUnavailable, retryAfter: "soon"},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 250_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// With RespectRetryAfter off the header is not even read.
			name: "retry-after ignored when policy disables it",
			policy: &retry.Policy{
				MaxAttempts: 3,
				Base:        250 * time.Millisecond,
				Multiplier:  2,
				Cap:         2 * time.Second,
			},
			responses: []response{
				{status: http.StatusTooManyRequests, retryAfter: "30"},
				{status: http.StatusAccepted},
			},
			wantArrivalsMicros: []int64{0, 250_000},
			wantStatus:         http.StatusAccepted,
		},
		{
			// Multiplier 1 degrades to a constant schedule, which some ingest
			// APIs prefer because it is easier to capacity-plan against.
			name: "constant backoff when multiplier is one",
			policy: &retry.Policy{
				MaxAttempts: 4,
				Base:        400 * time.Millisecond,
				Multiplier:  1,
				Cap:         10 * time.Second,
			},
			responses:          []response{{status: http.StatusBadGateway}},
			wantArrivalsMicros: []int64{0, 400_000, 800_000, 1_200_000},
			wantErrAttempts:    4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Everything from here runs inside a bubble with its own fake
			// clock starting at midnight UTC 2000-01-01.
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()

				h := &scriptedHandler{start: start, responses: tt.responses}
				// NewTestServer is go1.27rc1. It serves over an in-memory
				// network and registers its own t.Cleanup, so there is no
				// defer srv.Close() here and no loopback socket to keep the
				// bubble awake.
				srv := httptest.NewTestServer(t, h)

				policy := ingestPolicy
				if tt.policy != nil {
					policy = *tt.policy
				}
				c := &retry.Client{HTTP: srv.Client(), Policy: policy}

				const batch = `{"metric":"http_requests_total","value":41}`
				resp, err := c.Post(t.Context(), "http://ingest.example.com/v1/batch",
					"application/json", []byte(batch))
				if resp != nil {
					resp.Body.Close()
				}

				arrivals, bodies := h.snapshot()
				got := micros(arrivals)
				if !equalInt64(got, tt.wantArrivalsMicros) {
					t.Errorf("request arrival offsets = %v us, want %v us", got, tt.wantArrivalsMicros)
				}

				// Every attempt must carry the full body. A retry client that
				// replays a drained io.Reader silently ships empty batches.
				for i, b := range bodies {
					if b != batch {
						t.Errorf("attempt %d body = %q, want %q", i+1, b, batch)
					}
				}

				switch {
				case tt.wantStatus != 0:
					if err != nil {
						t.Fatalf("Post: unexpected error %v", err)
					}
					if resp.StatusCode != tt.wantStatus {
						t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
					}
				default:
					var rerr *retry.Error
					if !errors.As(err, &rerr) {
						t.Fatalf("Post: error = %v, want *retry.Error", err)
					}
					if rerr.Attempts != tt.wantErrAttempts {
						t.Errorf("Error.Attempts = %d, want %d", rerr.Attempts, tt.wantErrAttempts)
					}
				}
			})
		})
	}
}

// TestClientTotalElapsed asserts the wall clock the caller experiences, as
// opposed to the offsets the server sees. On the fake clock the two agree
// exactly, because the in-memory network and the handler both take zero time.
// On a real clock this assertion could only be written as a tolerance band.
func TestClientTotalElapsed(t *testing.T) {
	tests := []struct {
		name              string
		attempts          int
		wantElapsedMicros int64
	}{
		{"one attempt", 1, 0},
		{"two attempts", 2, 250_000},
		{"three attempts", 3, 750_000},
		{"four attempts", 4, 1_750_000},
		{"five attempts", 5, 3_750_000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Fail for the first attempts-1 requests, then accept.
				script := make([]response, 0, tt.attempts)
				for range tt.attempts - 1 {
					script = append(script, response{status: http.StatusServiceUnavailable})
				}
				script = append(script, response{status: http.StatusAccepted})

				h := &scriptedHandler{start: time.Now(), responses: script}
				srv := httptest.NewTestServer(t, h)
				c := &retry.Client{HTTP: srv.Client(), Policy: ingestPolicy}

				start := time.Now()
				resp, err := c.Post(t.Context(), "http://ingest.example.com/v1/batch",
					"application/json", []byte(`{}`))
				elapsed := time.Since(start)
				if err != nil {
					t.Fatalf("Post: %v", err)
				}
				resp.Body.Close()

				if got := elapsed.Microseconds(); got != tt.wantElapsedMicros {
					t.Errorf("elapsed = %d us, want %d us", got, tt.wantElapsedMicros)
				}
			})
		})
	}
}

// TestClientContextDeadline checks that the retry loop respects a deadline
// rather than sleeping past it. The interesting part is that the client must
// abandon the wait as soon as the deadline passes, not after the sleep it had
// already committed to.
func TestClientContextDeadline(t *testing.T) {
	tests := []struct {
		name string
		// deadline is measured from the start of the call.
		deadline time.Duration
		// wantArrivalsMicros is how many requests reach the server, and when.
		wantArrivalsMicros []int64
		// wantElapsedMicros is when the call returns.
		wantElapsedMicros int64
	}{
		{
			// The deadline lands between attempt 1 and the 250ms retry, so
			// only one request is ever sent and the call returns at the
			// deadline rather than at 250ms.
			name:               "deadline during first backoff",
			deadline:           100 * time.Millisecond,
			wantArrivalsMicros: []int64{0},
			wantElapsedMicros:  100_000,
		},
		{
			// The schedule under ingestPolicy is 0, 250ms, 750ms, 1.75s, 3.75s.
			// A 900ms deadline leaves enough room for the attempts at 0 and
			// 250ms, and for the wait after the 250ms attempt (500ms, landing
			// the third request at 750ms, still inside the deadline). What it
			// does not leave room for is the 1s wait after that third attempt:
			// 750ms + 1s would land the fourth request at 1.75s, so the
			// deadline cuts that wait short at 900ms instead. Three requests
			// reach the server, not two.
			name:               "deadline during third backoff",
			deadline:           900 * time.Millisecond,
			wantArrivalsMicros: []int64{0, 250_000, 750_000},
			wantElapsedMicros:  900_000,
		},
		{
			// Comfortably past the whole 3.75s schedule, so the deadline never
			// bites and the call ends when the attempts run out.
			name:               "deadline beyond full schedule",
			deadline:           10 * time.Second,
			wantArrivalsMicros: []int64{0, 250_000, 750_000, 1_750_000, 3_750_000},
			wantElapsedMicros:  3_750_000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := &scriptedHandler{
					start:     time.Now(),
					responses: []response{{status: http.StatusServiceUnavailable}},
				}
				srv := httptest.NewTestServer(t, h)
				c := &retry.Client{HTTP: srv.Client(), Policy: ingestPolicy}

				ctx, cancel := context.WithTimeout(t.Context(), tt.deadline)
				defer cancel()

				start := time.Now()
				resp, err := c.Post(ctx, "http://ingest.example.com/v1/batch",
					"application/json", []byte(`{}`))
				elapsed := time.Since(start)
				if resp != nil {
					resp.Body.Close()
				}
				if err == nil {
					t.Fatalf("Post: want error, got status %d", resp.StatusCode)
				}

				arrivals, _ := h.snapshot()
				if got := micros(arrivals); !equalInt64(got, tt.wantArrivalsMicros) {
					t.Errorf("request arrival offsets = %v us, want %v us", got, tt.wantArrivalsMicros)
				}
				if got := elapsed.Microseconds(); got != tt.wantElapsedMicros {
					t.Errorf("elapsed = %d us, want %d us", got, tt.wantElapsedMicros)
				}
			})
		})
	}
}

// TestClientOnRetryCallback checks the observability hook. A retry client that
// backs off silently is indistinguishable from a slow upstream in a dashboard,
// so the hook has to fire once per retry with the delay it is about to take.
func TestClientOnRetryCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &scriptedHandler{
			start: time.Now(),
			responses: []response{
				{status: http.StatusServiceUnavailable},
				{status: http.StatusTooManyRequests, retryAfter: "1"},
				{status: http.StatusAccepted},
			},
		}
		srv := httptest.NewTestServer(t, h)

		type retryEvent struct {
			attempt int
			delay   time.Duration
			reason  string
		}
		var events []retryEvent

		c := &retry.Client{
			HTTP:   srv.Client(),
			Policy: ingestPolicy,
			OnRetry: func(attempt int, delay time.Duration, reason string) {
				// Called on the caller's goroutine, so no lock is needed.
				events = append(events, retryEvent{attempt, delay, reason})
			},
		}

		resp, err := c.Post(t.Context(), "http://ingest.example.com/v1/batch",
			"application/json", []byte(`{}`))
		if err != nil {
			t.Fatalf("Post: %v", err)
		}
		resp.Body.Close()

		want := []retryEvent{
			{attempt: 1, delay: 250 * time.Millisecond, reason: "status 503"},
			{attempt: 2, delay: 1 * time.Second, reason: "status 429 (Retry-After)"},
		}
		if len(events) != len(want) {
			t.Fatalf("OnRetry fired %d times, want %d: %+v", len(events), len(want), events)
		}
		for i := range want {
			if events[i] != want[i] {
				t.Errorf("OnRetry event %d = %+v, want %+v", i, events[i], want[i])
			}
		}
	})
}

// errorRoundTripper is a fake transport that always fails without doing any
// I/O. It is what backs TestClientRetriesTransportErrors below.
//
// An earlier version of this test tried to force a transport error by calling
// srv.Close() on an httptest.NewTestServer before sending any request, then
// dialing the closed server through the in-memory network. That deadlocks the
// synctest bubble instead of failing the dial: internal/nettest.Listener's
// NewConn does not check whether the listener has been closed, so the client
// side of the pipe is created successfully and queued for an Accept that will
// never come, since the server's Serve loop already exited when the listener
// closed. Both ends then block forever with no timer running to wake them,
// which is exactly the "all goroutines in bubble are blocked" deadlock
// synctest.Test panics on. That is a genuine quirk of go1.27rc1's in-memory
// test network worth knowing about; see NOTES.md. A stub RoundTripper sidesteps
// it entirely and is arguably a better test of this specific behaviour anyway,
// since it is not coupled to that quirk.
type errorRoundTripper struct{ err error }

func (rt errorRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, rt.err
}

// TestClientRetriesTransportErrors covers the case where no HTTP response
// comes back at all: the transport fails before it has a status code to
// report. The retry loop still has to back off on the same schedule and still
// has to report an *retry.Error with LastStatus 0 and the transport error
// wrapped underneath.
func TestClientRetriesTransportErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()

		dialErr := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
		c := &retry.Client{
			HTTP: &http.Client{Transport: errorRoundTripper{err: dialErr}},
			Policy: retry.Policy{
				MaxAttempts: 3,
				Base:        100 * time.Millisecond,
				Multiplier:  2,
				Cap:         time.Second,
			},
		}

		_, err := c.Post(t.Context(), "http://ingest.example.com/v1/batch",
			"application/json", []byte(`{}`))
		elapsed := time.Since(start)

		var rerr *retry.Error
		if !errors.As(err, &rerr) {
			t.Fatalf("Post: error = %v, want *retry.Error", err)
		}
		if rerr.Attempts != 3 {
			t.Errorf("Error.Attempts = %d, want 3", rerr.Attempts)
		}
		if rerr.LastStatus != 0 {
			t.Errorf("Error.LastStatus = %d, want 0 for a transport failure", rerr.LastStatus)
		}
		if !errors.Is(err, dialErr) {
			t.Errorf("errors.Is(err, dialErr) = false, want true: err = %v", err)
		}
		// Delays of 100ms and 200ms, so the call ends at 300ms exactly.
		if got := elapsed.Microseconds(); got != 300_000 {
			t.Errorf("elapsed = %d us, want 300000 us", got)
		}
	})
}

// TestPolicyDelay pins the arithmetic on its own, outside any bubble. The
// schedule assertions above depend on it, so a failure here localises the
// fault to the maths rather than the HTTP plumbing.
func TestPolicyDelay(t *testing.T) {
	p := retry.Policy{
		MaxAttempts: 6,
		Base:        250 * time.Millisecond,
		Multiplier:  2,
		Cap:         2 * time.Second,
	}

	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 250 * time.Millisecond},
		{2, 500 * time.Millisecond},
		{3, 1 * time.Second},
		{4, 2 * time.Second}, // 2s exactly, at the cap
		{5, 2 * time.Second}, // 4s clamped to the cap
		{9, 2 * time.Second}, // far past the cap, and no overflow
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("attempt%d", tt.attempt), func(t *testing.T) {
			if got := p.Delay(tt.attempt); got != tt.want {
				t.Errorf("Delay(%d) = %v, want %v", tt.attempt, got, tt.want)
			}
		})
	}
}

// TestPolicyDelayJitter checks that jitter is applied to the computed delay and
// that it cannot push a delay negative.
func TestPolicyDelayJitter(t *testing.T) {
	p := retry.Policy{
		MaxAttempts: 3,
		Base:        1 * time.Second,
		Multiplier:  2,
		Cap:         10 * time.Second,
		// Full jitter, pinned to its lower bound so the test stays exact.
		Jitter: func(d time.Duration) time.Duration { return d / 4 },
	}
	if got, want := p.Delay(1), 250*time.Millisecond; got != want {
		t.Errorf("Delay(1) with jitter = %v, want %v", got, want)
	}

	negative := retry.Policy{
		MaxAttempts: 3,
		Base:        time.Second,
		Multiplier:  2,
		Cap:         10 * time.Second,
		Jitter:      func(time.Duration) time.Duration { return -time.Hour },
	}
	if got := negative.Delay(1); got != 0 {
		t.Errorf("Delay(1) with negative jitter = %v, want 0", got)
	}
}

// TestParseRetryAfter covers both forms RFC 9110 allows for the header, plus
// the shapes a misbehaving proxy emits.
func TestParseRetryAfter(t *testing.T) {
	// The bubble clock's epoch. Every HTTP-date case below is expressed
	// relative to it.
	now := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		header string
		want   time.Duration
		wantOK bool
	}{
		{"delta seconds", "120", 120 * time.Second, true},
		{"zero seconds", "0", 0, true},
		{"http date in the future", "Sat, 01 Jan 2000 00:00:30 GMT", 30 * time.Second, true},
		{"http date in the past", "Fri, 31 Dec 1999 23:59:00 GMT", 0, true},
		{"empty header", "", 0, false},
		{"non-numeric", "soon", 0, false},
		{"negative seconds", "-5", 0, false},
		{"fractional seconds", "1.5", 0, false},
		{"leading whitespace is trimmed", "  90  ", 90 * time.Second, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := retry.ParseRetryAfter(tt.header, now)
			if ok != tt.wantOK {
				t.Fatalf("ParseRetryAfter(%q) ok = %v, want %v", tt.header, ok, tt.wantOK)
			}
			if ok && got != tt.want {
				t.Errorf("ParseRetryAfter(%q) = %v, want %v", tt.header, got, tt.want)
			}
		})
	}
}

// TestIsRetryableStatus documents which status codes the client will spend a
// retry budget on.
func TestIsRetryableStatus(t *testing.T) {
	tests := []struct {
		status int
		want   bool
	}{
		{http.StatusOK, false},
		{http.StatusAccepted, false},
		{http.StatusMovedPermanently, false},
		{http.StatusBadRequest, false},
		{http.StatusUnauthorized, false},
		{http.StatusNotFound, false},
		{http.StatusConflict, false},
		{http.StatusUnprocessableEntity, false},
		{http.StatusTooManyRequests, true},
		{http.StatusInternalServerError, true},
		{http.StatusNotImplemented, false}, // the upstream will never implement it
		{http.StatusBadGateway, true},
		{http.StatusServiceUnavailable, true},
		{http.StatusGatewayTimeout, true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			if got := retry.IsRetryableStatus(tt.status); got != tt.want {
				t.Errorf("IsRetryableStatus(%d) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

func equalInt64(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
