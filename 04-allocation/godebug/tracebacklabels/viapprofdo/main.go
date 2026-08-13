//go:build ignore

// This file is a deliberate contrast with ../main.go. It sets the exact
// same labels through the more common runtime/pprof.Do helper instead of
// the lower-level SetGoroutineLabels, and panics inside it:
//
//	pprof.Do(ctx, pprof.Labels(...), func(ctx context.Context) {
//	    panic("...")
//	})
//
// This is the idiom most pprof label documentation and blog posts show.
// Under go1.27rc1, with the same go.mod-driven default that makes
// tracebacklabels show labels in ../main.go, THIS traceback shows no
// labels at all. The reason is in runtime/pprof/runtime.go:
//
//	func Do(ctx context.Context, labels LabelSet, f func(context.Context)) {
//		defer SetGoroutineLabels(ctx)
//		ctx = WithLabels(ctx, labels)
//		SetGoroutineLabels(ctx)
//		f(ctx)
//	}
//
// The deferred call restores the goroutine's labels to whatever ctx held
// on entry (i.e. no labels, since this program passes a bare
// context.Background()). Go runs all pending deferred functions during an
// unrecovered panic before the runtime ever prints the crash traceback,
// so by the time the "goroutine 1 [running]" header line is generated,
// the restoring defer has already fired and the labels are gone.
//
// This is a real behavioural finding produced while writing the
// tracebacklabels probe for this repository, not something either the
// go1.27rc1 release notes or the godebug table entry mentions. See
// NOTES.md: "what the post must not claim" calls this out explicitly, so
// the post does not tell readers to reach for pprof.Do and expect labels
// in a crash dump.
package main

import (
	"context"
	"runtime/pprof"
)

func main() {
	// Labels go in the second argument, not pre-attached to the parent
	// context. This is the idiomatic call shape: an unlabelled parent
	// plus the labels to attach for the duration of f.
	pprof.Do(context.Background(), pprof.Labels(
		"request_id", "abc-123",
		"handler", "checkout",
	), func(context.Context) {
		panic("simulated failure inside pprof.Do, labels already restored by defer")
	})
}
