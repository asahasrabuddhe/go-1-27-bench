// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

// Command leakfixture runs one goroutine leak scenario, writes the go1.27
// goroutineleak profile to stdout and exits.
//
// It exists because the scenarios cannot be exercised in-process: they leak
// goroutines by design, and a leak profile taken inside `go test` would also
// observe the testing package's own machinery. Running each scenario in a
// short-lived subprocess is how the Go runtime tests its own leak profile
// (src/runtime/goroutineleakprofile_test.go).
//
// Usage:
//
//	leakfixture -scenario pipeline -debug 2
//
// Run it with GOMAXPROCS=1 and GODEBUG=asyncpreemptoff=1 for a stable result.
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/leaks"
)

// yieldCount matches the runtime's own fixtures: the profiling goroutine hands
// the processor over repeatedly so the leaking goroutines get scheduled and
// reach their blocking operation before the profile is taken.
const yieldCount = 16

// settle is an additional grace period on top of the yields. Scenarios that
// hand work between several goroutines need it; pure yields are not enough
// when a goroutine has to wake, run and block again.
const settle = 250 * time.Millisecond

// scenarios maps a command-line name to the function that seeds the leak.
//
// Each function must return promptly and must not keep the leaked primitive
// alive on the calling goroutine's stack, otherwise the primitive stays
// reachable from a runnable root and the detector reports nothing.
var scenarios = map[string]func(){
	// Detected: workers stranded on a results channel nobody drains.
	"pipeline": leaks.LeakPipeline,
	// Detected: background reaper waiting on a mutex that Drain never released.
	"sessionstore": leaks.LeakSessionStore,
	// NOT detected: response channel abandoned but still held by a global map.
	"dispatcher": leaks.LeakDispatcher,
	// Detected: the same abandoned response channel, minus the global reference.
	"dispatcher-deregistered": leaks.LeakDispatcherDeregistered,
}

func main() {
	scenario := flag.String("scenario", "", "leak scenario to run")
	debug := flag.Int("debug", 2, "pprof debug level: 1 for the text profile, 2 for stack dumps")
	inflight := flag.Bool("inflight", false,
		"print the dispatcher inflight registry size before the profile, as `leakfixture: inflight=N`")
	countProbe := flag.Bool("countprobe", false,
		"print Profile.Count() either side of the profile write, to show that the count is stale until a leak-detection GC has run")
	flag.Parse()

	seed, ok := scenarios[*scenario]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown scenario %q; known scenarios:\n", *scenario)
		for name := range scenarios {
			fmt.Fprintf(os.Stderr, "  %s\n", name)
		}
		os.Exit(2)
	}

	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		fmt.Fprintln(os.Stderr, "no goroutineleak profile: this needs go1.27 or later")
		os.Exit(1)
	}

	seed()

	// Let the leaking goroutines run into their blocking operation.
	for i := 0; i < yieldCount; i++ {
		runtime.Gosched()
	}
	time.Sleep(settle)
	for i := 0; i < yieldCount; i++ {
		runtime.Gosched()
	}

	// The registry size is the evidence behind the two dispatcher scenarios:
	// the leak is identical, and the only difference between the reported one
	// and the invisible one is whether a global map still holds the channel.
	// Off by default so a captured profile stays free of anything the runtime
	// did not print.
	if *inflight {
		fmt.Printf("leakfixture: inflight=%d\n", leaks.InflightCount())
	}

	// Profile.Count() for goroutineleak reads work.goroutineLeak.count, which
	// the runtime only updates during a leak-detection GC cycle. Nothing
	// schedules such a cycle on its own, so the count reads 0 no matter how
	// many goroutines are stranded until somebody writes the profile.
	if *countProbe {
		fmt.Printf("leakfixture: count-before-profile=%d\n", prof.Count())
	}

	// WriteTo runs a dedicated GC cycle with leak detection enabled before it
	// renders anything, so no explicit runtime.GC() is needed here.
	if err := prof.WriteTo(os.Stdout, *debug); err != nil {
		fmt.Fprintf(os.Stderr, "writing goroutineleak profile: %v\n", err)
		os.Exit(1)
	}

	if *countProbe {
		fmt.Printf("leakfixture: count-after-profile=%d\n", prof.Count())
	}
}
