//go:build ignore

// This file demonstrates Part Four of the companion brief: goroutine
// labels appearing in the traceback header line, gated by the
// tracebacklabels GODEBUG (internal/godebugs/table.go: Changed: 27,
// Old: "0", Opaque: true).
//
// It carries the "ignore" build tag for the same reason
// ../asynctimerchan/main.go does: this program deliberately panics to
// produce a real crash traceback, and must never be picked up by
// `go build ./...` or `go test ./...`. Run it directly:
//
//	cd 04-allocation/godebug/tracebacklabels
//	GOTOOLCHAIN=local go1.27rc1 run main.go
//	GOTOOLCHAIN=local GODEBUG=tracebacklabels=0 go1.27rc1 run main.go
//
// tracebacklabels_test.go runs exactly these invocations as subprocesses
// and asserts on their output.
//
// A note on how the labels are set: runtime/pprof.Do defers a call that
// restores the parent goroutine's labels before it returns, and Go runs
// all pending deferred functions during an unrecovered panic before the
// runtime prints the crash traceback. A panic raised inside
// pprof.Do(ctx, labels, func(context.Context){ panic(...) }) therefore
// prints a traceback with NO labels, because the restoring defer already
// ran by the time the header line is printed. This program uses
// pprof.SetGoroutineLabels directly, with no deferred restore, so the
// labels are still attached to the goroutine when it panics. That
// pprof.Do interaction is a real finding from writing this file, not
// something the release notes mention; see NOTES.md.
package main

import (
	"context"
	"runtime/pprof"
)

func main() {
	ctx := pprof.WithLabels(context.Background(), pprof.Labels(
		"request_id", "abc-123",
		"handler", "checkout",
	))
	pprof.SetGoroutineLabels(ctx)
	panic("simulated failure inside a labelled goroutine")
}
