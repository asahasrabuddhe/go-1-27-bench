// Package retry provides an HTTP client that retries a request against a
// flaky upstream on an exponential backoff schedule.
//
// It exists to be tested. The interesting property of a retry client is not
// that it eventually succeeds but that it waits for the right amount of time
// between attempts, and until go1.27rc1 there was no cheap way to assert that.
// A test could either sleep for real, which makes the suite slow and the
// assertion a tolerance band, or inject a clock, which tests the injected
// clock rather than the code that ships.
//
// The package therefore takes no clock parameter and hides no time behind an
// interface. It calls time.Sleep. Inside a testing/synctest bubble that sleep
// runs against the bubble's fake clock, so the tests in retry_test.go assert
// the schedule to the microsecond without waiting for any of it.
//
// Companion to https://ajitem.com/blog/go-1-27-net-http-testing-toolchain
package retry

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Policy describes when and how long to wait between attempts.
//
// The zero Policy is not useful; Client fills in defaults for any field left
// at zero. See [Policy.WithDefaults] for what those defaults are.
type Policy struct {
	// MaxAttempts is the total number of requests, not the number of retries.
	// MaxAttempts of 1 disables retrying. Default 3.
	MaxAttempts int

	// Base is the delay after the first failed attempt. Default 200ms.
	Base time.Duration

	// Multiplier is applied to the delay after each subsequent attempt. A
	// Multiplier of 1 gives a constant schedule. Default 2.
	Multiplier float64

	// Cap is the ceiling on a computed delay. It bounds the exponential curve
	// so that a long outage does not park a request for minutes. Default 30s.
	Cap time.Duration

	// Jitter, if non-nil, maps a computed delay to the delay actually taken.
	// It is the caller's whole jitter strategy, not an offset: full jitter is
	// func(d time.Duration) time.Duration { return rand.N(d) }.
	//
	// A negative result is treated as zero. Leave it nil in tests that assert
	// an exact schedule.
	Jitter func(time.Duration) time.Duration

	// RespectRetryAfter enables reading the Retry-After response header. When
	// the header parses and asks for a longer wait than the computed delay,
	// the header wins, up to MaxRetryAfter.
	//
	// A Retry-After shorter than the computed delay is ignored. Honouring it
	// would let a misconfigured upstream talk its clients out of backing off
	// at exactly the moment it needs them to.
	RespectRetryAfter bool

	// MaxRetryAfter bounds a server-supplied Retry-After. It is deliberately
	// separate from Cap: Cap bounds a delay this client chose, and a server
	// that says "come back in 3 seconds" usually knows something the client
	// does not, so it is allowed to exceed Cap. MaxRetryAfter stops it
	// exceeding it without limit. Default 30s.
	MaxRetryAfter time.Duration
}

// WithDefaults returns p with every zero field replaced by its default.
func (p Policy) WithDefaults() Policy {
	if p.MaxAttempts <= 0 {
		p.MaxAttempts = 3
	}
	if p.Base <= 0 {
		p.Base = 200 * time.Millisecond
	}
	if p.Multiplier <= 0 {
		p.Multiplier = 2
	}
	if p.Cap <= 0 {
		p.Cap = 30 * time.Second
	}
	if p.MaxRetryAfter <= 0 {
		p.MaxRetryAfter = 30 * time.Second
	}
	return p
}

// Delay returns how long to wait after the given attempt, which is 1-based:
// Delay(1) is the pause between the first and second requests.
//
// The result is Base * Multiplier^(attempt-1), clamped to Cap, then passed
// through Jitter if one is set.
func (p Policy) Delay(attempt int) time.Duration {
	p = p.WithDefaults()
	if attempt < 1 {
		attempt = 1
	}

	// math.Pow on a large exponent returns +Inf rather than wrapping, and the
	// float64-to-Duration conversion of +Inf is implementation-defined, so
	// clamp in float space before converting.
	growth := math.Pow(p.Multiplier, float64(attempt-1))
	scaled := float64(p.Base) * growth
	d := p.Cap
	if scaled < float64(p.Cap) {
		d = time.Duration(scaled)
	}

	if p.Jitter != nil {
		d = p.Jitter(d)
	}
	if d < 0 {
		d = 0
	}
	return d
}

// Client wraps an *http.Client with the retry loop described by Policy.
//
// The zero Client is usable: it retries three times over http.DefaultClient.
type Client struct {
	// HTTP is the underlying client. Nil means http.DefaultClient.
	HTTP *http.Client

	// Policy is the retry schedule. The zero value is filled in by
	// [Policy.WithDefaults].
	Policy Policy

	// OnRetry, if non-nil, is called once per retry, immediately before the
	// wait, on the goroutine that called Post or Get. attempt is the 1-based
	// number of the attempt that just failed, delay is the wait about to be
	// taken, and reason is a short human-readable cause suitable for a log
	// line or a metric label.
	//
	// A retry client that backs off silently is indistinguishable from a slow
	// upstream in a dashboard, which is why this hook is not optional
	// decoration.
	OnRetry func(attempt int, delay time.Duration, reason string)
}

// Error is returned when every attempt failed.
//
// It is deliberately not an error for a request to come back 404 or 400. Those
// are answers, and Post returns them as a normal response with a nil error.
// Error means the client ran out of attempts without getting an answer it
// could accept.
type Error struct {
	// Attempts is how many requests were actually sent.
	Attempts int

	// LastStatus is the status code of the final response, or 0 if the final
	// attempt failed at the transport before any response arrived.
	LastStatus int

	// Elapsed is the wall clock spent across every attempt and every wait.
	Elapsed time.Duration

	// Err is the underlying transport or context error, if the final failure
	// was not an HTTP status.
	Err error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("retry: gave up after %d attempts in %v: %v", e.Attempts, e.Elapsed, e.Err)
	}
	return fmt.Sprintf("retry: gave up after %d attempts in %v: last status %d", e.Attempts, e.Elapsed, e.LastStatus)
}

// Unwrap exposes the transport or context error so callers can test for
// context.DeadlineExceeded and friends with errors.Is.
func (e *Error) Unwrap() error { return e.Err }

// Post sends body to url, retrying according to the client's Policy.
//
// body is a []byte rather than an io.Reader on purpose. A retry client handed
// a Reader has already lost: the first attempt drains it and every retry ships
// an empty request. Requiring the bytes up front makes the replay obvious
// instead of making it a bug.
//
// The returned response, when the error is nil, has an unread body that the
// caller must close.
func (c *Client) Post(ctx context.Context, url, contentType string, body []byte) (*http.Response, error) {
	return c.do(ctx, http.MethodPost, url, contentType, body)
}

// Get sends a GET to url, retrying according to the client's Policy.
func (c *Client) Get(ctx context.Context, url string) (*http.Response, error) {
	return c.do(ctx, http.MethodGet, url, "", nil)
}

func (c *Client) do(ctx context.Context, method, url, contentType string, body []byte) (*http.Response, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	policy := c.Policy.WithDefaults()
	start := time.Now()

	var (
		lastStatus int
		lastErr    error
	)

	for attempt := 1; ; attempt++ {
		// A fresh request per attempt. Reusing one *http.Request across
		// retries is unsound: the transport may have consumed its body, and
		// the previous attempt's context may already be dead.
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, url, rdr)
		if err != nil {
			// A malformed URL will not become well-formed on a retry.
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		// GetBody lets the transport replay the body itself across a redirect
		// or an HTTP/2 stream refusal, before this loop ever sees a failure.
		if body != nil {
			req.ContentLength = int64(len(body))
			req.GetBody = func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(body)), nil
			}
		}

		resp, err := httpClient.Do(req)

		var (
			retryable bool
			reason    string
			// serverDelay is a Retry-After value, or -1 if there is none.
			serverDelay = time.Duration(-1)
		)
		switch {
		case err != nil:
			lastErr = err
			lastStatus = 0
			// A dead context is not the upstream's fault and will not heal.
			retryable = ctx.Err() == nil
			reason = "transport error"
		default:
			lastErr = nil
			lastStatus = resp.StatusCode
			retryable = IsRetryableStatus(resp.StatusCode)
			reason = fmt.Sprintf("status %d", resp.StatusCode)
			if retryable && policy.RespectRetryAfter {
				if d, ok := ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); ok {
					serverDelay = d
				}
			}
		}

		if !retryable {
			if err != nil {
				return nil, &Error{
					Attempts:   attempt,
					LastStatus: 0,
					Elapsed:    time.Since(start),
					Err:        err,
				}
			}
			// A definitive answer, whether that is 200 or 404. Hand it back
			// with its body intact.
			return resp, nil
		}

		// The response is retryable, so its body is of no interest. Drain and
		// close it: an undrained body pins the connection and forces the next
		// attempt onto a fresh one.
		if resp != nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}

		if attempt >= policy.MaxAttempts {
			return nil, &Error{
				Attempts:   attempt,
				LastStatus: lastStatus,
				Elapsed:    time.Since(start),
				Err:        lastErr,
			}
		}

		delay := policy.Delay(attempt)
		if serverDelay >= 0 {
			if serverDelay > policy.MaxRetryAfter {
				serverDelay = policy.MaxRetryAfter
			}
			if serverDelay > delay {
				delay = serverDelay
				reason += " (Retry-After)"
			}
		}

		if c.OnRetry != nil {
			c.OnRetry(attempt, delay, reason)
		}

		// This is a plain time.Sleep raced against the context. Inside a
		// synctest bubble both the timer and the context's Done channel belong
		// to the bubble, so the whole select is durably blocking and the fake
		// clock jumps straight to whichever fires first.
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, &Error{
				Attempts:   attempt,
				LastStatus: lastStatus,
				Elapsed:    time.Since(start),
				Err:        ctx.Err(),
			}
		}
	}
}

// IsRetryableStatus reports whether a status code is worth another attempt.
//
// The set is deliberately narrow. 429 means the upstream asked for a pause,
// and 500, 502, 503 and 504 are all transient by definition. 501 is not: an
// upstream that has not implemented the endpoint will not implement it in
// 250ms. Everything in the 4xx range other than 429 is the client's own
// mistake and will fail identically on every attempt.
func IsRetryableStatus(status int) bool {
	switch status {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	}
	return false
}

// ParseRetryAfter parses a Retry-After header value relative to now.
//
// RFC 9110 section 10.2.3 allows two forms: a non-negative number of seconds,
// or an HTTP-date. A date already in the past yields a zero duration rather
// than a negative one. Anything else reports ok false, and the caller should
// fall back to its own schedule rather than failing the request.
func ParseRetryAfter(header string, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(header)
	if v == "" {
		return 0, false
	}

	// delta-seconds. ParseUint rejects a leading sign, which is what the grammar
	// wants: "-5" is not a valid delta-seconds.
	if secs, err := strconv.ParseUint(v, 10, 32); err == nil {
		return time.Duration(secs) * time.Second, true
	}

	// HTTP-date. http.ParseTime accepts all three formats RFC 9110 requires.
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}

	return 0, false
}
