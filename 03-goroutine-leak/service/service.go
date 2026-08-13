// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

// Package service wires the go1.27 goroutineleak profile onto an HTTP server.
//
// net/http/pprof needs no new code for this: pprof.Index dispatches any
// registered runtime/pprof profile by name, and go1.27 registers
// "goroutineleak" alongside "goroutine", "heap" and the rest. Registering the
// handlers on an explicit mux rather than importing net/http/pprof for its
// side effect keeps the profile off http.DefaultServeMux, which is what you
// want on anything reachable from outside.
package service

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"sync"
	"time"
)

// NewMux returns the application mux with the pprof endpoints attached.
func NewMux() *http.ServeMux {
	mux := http.NewServeMux()

	// Application routes.
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /demo/leak", demoLeak)

	// pprof routes. Index serves the listing at /debug/pprof/ and also
	// dispatches every named profile below it, including goroutineleak.
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("POST /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)

	return mux
}

// NewServer returns a server serving NewMux on addr, with the timeouts you
// would want in production.
//
// ReadHeaderTimeout in particular matters here: a pprof endpoint that anyone
// can hold open is a denial-of-service surface, and the goroutineleak profile
// is more expensive than most because it forces a GC cycle.
func NewServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           NewMux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Long enough for a leak profile on a large heap to finish streaming.
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, "ok")
}

// seedOnce keeps /demo/leak idempotent. Without it, a browser refresh loop
// would leak an unbounded number of goroutines.
var seedOnce sync.Once

// demoLeak strands exactly two goroutines so a curl against
// /debug/pprof/goroutineleak has something to report. Repeat calls are no-ops.
func demoLeak(w http.ResponseWriter, _ *http.Request) {
	seedOnce.Do(SeedLeak)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintln(w, "seeded two leaked goroutines")
}

// SeedLeak strands two goroutines: one on a channel receive and one on a
// channel send. Neither channel escapes this function, so once SeedLeak
// returns nothing reachable references them and the detector reports both.
//
// Exported so tests can call it directly and so the stack frame carries a
// readable name in the profile.
func SeedLeak() {
	// A reply that never arrives: the classic abandoned request/response pair.
	reply := make(chan string)
	go func() {
		<-reply
	}()

	// A publisher whose subscriber went away.
	events := make(chan string)
	go func() {
		events <- "account.created"
	}()
}
