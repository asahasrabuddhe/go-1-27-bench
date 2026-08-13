// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile
package service_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service"
)

// get issues a bounded GET against the test server and returns the body.
func get(t *testing.T, srv *httptest.Server, path string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatalf("building request for %s: %v", path, err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return resp.StatusCode, string(body)
}

// TestPprofRoutes checks the routes the README tells readers to curl.
func TestPprofRoutes(t *testing.T) {
	srv := httptest.NewServer(service.NewMux())
	t.Cleanup(srv.Close)

	tests := []struct {
		name     string
		path     string
		wantCode int
		contains []string
	}{
		{
			name:     "index lists the new profile",
			path:     "/debug/pprof/",
			wantCode: http.StatusOK,
			contains: []string{"goroutineleak"},
		},
		{
			name:     "text rendering carries the profile header",
			path:     "/debug/pprof/goroutineleak?debug=1",
			wantCode: http.StatusOK,
			contains: []string{"goroutineleak profile: total "},
		},
		{
			name:     "stack rendering looks like a panic dump",
			path:     "/debug/pprof/goroutineleak?debug=2",
			wantCode: http.StatusOK,
			contains: []string{"goroutine "},
		},
		{
			name:     "application route still works",
			path:     "/healthz",
			wantCode: http.StatusOK,
			contains: []string{"ok"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, body := get(t, srv, tc.path)
			if code != tc.wantCode {
				t.Fatalf("GET %s = %d, want %d\nbody:\n%s", tc.path, code, tc.wantCode, body)
			}
			for _, want := range tc.contains {
				if !strings.Contains(body, want) {
					t.Errorf("GET %s body does not contain %q\nbody:\n%s", tc.path, want, truncate(body))
				}
			}
		})
	}
}

// TestPprofReportsSeededLeak drives the demo endpoint that leaks two
// goroutines, then asserts the profile picks them up.
//
// This test deliberately leaves two blocked goroutines behind in the test
// process. Blocked goroutines do not stop a test binary from exiting, so the
// suite still terminates; the count is fixed at two so the leak cannot grow.
func TestPprofReportsSeededLeak(t *testing.T) {
	srv := httptest.NewServer(service.NewMux())
	t.Cleanup(srv.Close)

	if code, body := get(t, srv, "/demo/leak"); code != http.StatusAccepted {
		t.Fatalf("GET /demo/leak = %d, want %d\nbody:\n%s", code, http.StatusAccepted, body)
	}

	// Give the seeded goroutines a chance to reach their blocking operation.
	// The profile itself runs a full GC cycle, so no sleep is needed for
	// detection, only for the goroutines to actually get scheduled.
	time.Sleep(200 * time.Millisecond)

	code, body := get(t, srv, "/debug/pprof/goroutineleak?debug=2")
	if code != http.StatusOK {
		t.Fatalf("GET goroutineleak = %d, want 200\nbody:\n%s", code, body)
	}

	frame := regexp.MustCompile(`service\.SeedLeak`)
	var found int
	for _, block := range strings.Split(body, "\n\n") {
		header, _, _ := strings.Cut(strings.TrimSpace(block), "\n")
		if !strings.Contains(header, "(leaked)") {
			continue
		}
		if frame.MatchString(block) {
			found++
		}
	}
	if found == 0 {
		t.Fatalf("no leaked goroutine from service.SeedLeak in the profile\nbody:\n%s", truncate(body))
	}
}

func truncate(s string) string {
	const limit = 8000
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "\n... (truncated)"
}
