// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile
//
// This file drives the goroutine leak profile end to end.
//
// Every scenario leaks goroutines on purpose, so none of them can run inside
// the test binary: a leaked goroutine never returns, and a leak profile taken
// in-process would also observe the testing package's own goroutines. Each
// scenario therefore runs as a subprocess of a fixture binary that the test
// builds once, exactly the way the runtime's own goroutineleakprofile_test.go
// does. The subprocess writes the profile to stdout and exits, so `go test`
// always terminates.
package leaks_test

import (
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixtureTimeout bounds every subprocess run. A scenario that hangs is a test
// failure, never a hung suite.
const fixtureTimeout = 90 * time.Second

var (
	buildOnce sync.Once
	buildExe  string
	buildErr  error
)

// fixtureBinary builds cmd/leakfixture once per test binary and returns its
// path. The binary is written into t.TempDir()'s parent (os.MkdirTemp) so that
// parallel subtests share a single build.
func fixtureBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "leakfixture")
		if err != nil {
			buildErr = err
			return
		}
		exe := filepath.Join(dir, "leakfixture")
		cmd := exec.Command(goToolPath(t), "build", "-o", exe, "../cmd/leakfixture")
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = &buildFailure{out: string(out), err: err}
			return
		}
		buildExe = exe
	})
	if buildErr != nil {
		t.Fatalf("building cmd/leakfixture: %v", buildErr)
	}
	return buildExe
}

type buildFailure struct {
	out string
	err error
}

func (b *buildFailure) Error() string { return b.err.Error() + "\n" + b.out }

// goToolPath returns the go command that compiled this test. Using the same
// toolchain matters: the goroutineleak profile does not exist before go1.27,
// and the default `go` on PATH may well be older.
func goToolPath(t *testing.T) string {
	t.Helper()
	goroot := build.Default.GOROOT
	if goroot == "" {
		t.Skip("cannot determine GOROOT of the running toolchain")
	}
	return filepath.Join(goroot, "bin", "go")
}

// runFixture executes one scenario and returns its combined output.
func runFixture(t *testing.T, scenario string, debug string, extra ...string) string {
	t.Helper()
	exe := fixtureBinary(t)

	args := append([]string{"-scenario", scenario, "-debug", debug}, extra...)
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(),
		// Match the runtime's own leak profile tests: disabling asynchronous
		// preemption and pinning to one P removes most scheduling noise, which
		// is what makes the expected leak set stable.
		"GODEBUG=asyncpreemptoff=1",
		"GOMAXPROCS=1",
	)

	done := make(chan struct{})
	var out []byte
	var err error
	go func() {
		out, err = cmd.CombinedOutput()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(fixtureTimeout):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("scenario %q did not finish within %v", scenario, fixtureTimeout)
	}
	if err != nil {
		t.Fatalf("scenario %q failed: %v\noutput:\n%s", scenario, err, out)
	}
	if len(out) == 0 {
		t.Fatalf("scenario %q produced no output; was the goroutine leak profile collected?", scenario)
	}
	return string(out)
}

// goroutineHeader matches the first line of a debug=2 stack dump entry.
var goroutineHeader = regexp.MustCompile(`^goroutine \d+ \[`)

// leakedStacks splits a debug=2 dump into the stacks of goroutines the runtime
// tagged "(leaked)". Every other goroutine is discarded.
//
// A debug=2 entry looks like:
//
//	goroutine 21 [chan send (leaked)]:
//	github.com/.../leaks.(*Pipeline).Run.func1()
//	        /path/pipeline.go:74 +0x8c
//	created by github.com/.../leaks.(*Pipeline).Run in goroutine 18
//	        /path/pipeline.go:70 +0x104
func leakedStacks(dump string) []string {
	var leaked []string
	for _, block := range strings.Split(dump, "\n\n") {
		block = strings.TrimSpace(block)
		if !goroutineHeader.MatchString(block) {
			continue
		}
		header, _, _ := strings.Cut(block, "\n")
		if !strings.Contains(header, "(leaked)") {
			continue
		}
		leaked = append(leaked, block)
	}
	return leaked
}

// liveStacks is the complement of leakedStacks: goroutines present in the dump
// that the runtime did NOT tag as leaked.
func liveStacks(dump string) []string {
	var live []string
	for _, block := range strings.Split(dump, "\n\n") {
		block = strings.TrimSpace(block)
		if !goroutineHeader.MatchString(block) {
			continue
		}
		header, _, _ := strings.Cut(block, "\n")
		if strings.Contains(header, "(leaked)") {
			continue
		}
		live = append(live, block)
	}
	return live
}

func countMatching(stacks []string, re *regexp.Regexp) int {
	n := 0
	for _, s := range stacks {
		if re.MatchString(s) {
			n++
		}
	}
	return n
}

// TestGoroutineLeakProfileDetects covers the two scenarios the reachability
// based detector is expected to report.
func TestGoroutineLeakProfileDetects(t *testing.T) {
	tests := []struct {
		name     string
		scenario string
		// wantLeaked must match at least minLeaked leaked stacks.
		wantLeaked *regexp.Regexp
		minLeaked  int
		// wantWaitReason must appear in the header of a matching leaked stack.
		wantWaitReason string
	}{
		{
			name:     "ingest pipeline whose consumer returns on the first error",
			scenario: "pipeline",
			// Workers block sending into a results channel nobody drains.
			wantLeaked:     regexp.MustCompile(`\(\*Pipeline\)\.Run\.func1`),
			minLeaked:      7,
			wantWaitReason: "chan send",
		},
		{
			name:     "session store reaper waiting on a mutex Drain never released",
			scenario: "sessionstore",
			// The reaper blocks in Mutex.Lock because Drain returned holding it.
			wantLeaked:     regexp.MustCompile(`\(\*SessionStore\)\.reap`),
			minLeaked:      1,
			wantWaitReason: "sync.Mutex.Lock",
		},
		{
			name:     "dispatcher that deregisters its response channel",
			scenario: "dispatcher-deregistered",
			// Identical leak to the "dispatcher" scenario, except the global
			// registry no longer holds the channel. Reachability is the only
			// difference, and it is enough to make the leak visible.
			wantLeaked:     regexp.MustCompile(`\(\*Dispatcher\)\.Do`),
			minLeaked:      1,
			wantWaitReason: "chan receive",
		},
	}

	for _, tc := range tests {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()
			dump := runFixture(t, tc.scenario, "2")
			leaked := leakedStacks(dump)

			if got := countMatching(leaked, tc.wantLeaked); got < tc.minLeaked {
				t.Fatalf("%s: got %d leaked stacks matching %s, want at least %d\n\nfull dump:\n%s",
					tc.name, got, tc.wantLeaked, tc.minLeaked, dump)
			}

			var sawReason bool
			for _, s := range leaked {
				if !tc.wantLeaked.MatchString(s) {
					continue
				}
				header, _, _ := strings.Cut(s, "\n")
				if strings.Contains(header, tc.wantWaitReason) {
					sawReason = true
					break
				}
			}
			if !sawReason {
				t.Errorf("%s: no leaked stack matching %s reported wait reason %q\n\nfull dump:\n%s",
					tc.name, tc.wantLeaked, tc.wantWaitReason, dump)
			}
		})
	}
}

// TestGoroutineLeakProfileBlindSpot is the point of this directory.
//
// The detector decides a blocked goroutine is still "maybe runnable" when the
// primitive it waits on is reachable from a GC root, which during leak
// detection means globals plus the stacks of runnable goroutines. A goroutine
// blocked forever on a channel that a global map still references is therefore
// never reported, even though nothing will ever send on it.
func TestGoroutineLeakProfileBlindSpot(t *testing.T) {
	t.Parallel()
	dump := runFixture(t, "dispatcher", "2")

	dispatcherFrame := regexp.MustCompile(`\(\*Dispatcher\)\.Do`)

	if n := countMatching(leakedStacks(dump), dispatcherFrame); n != 0 {
		t.Fatalf("blind-spot scenario: profiler reported %d leaked Dispatcher.Do stacks, want 0.\n"+
			"If go1.27 now walks global roots differently this assertion is the canary.\n\nfull dump:\n%s",
			n, dump)
	}

	// The goroutine must still exist and still be blocked. Otherwise the test
	// would pass for the wrong reason: no leak at all rather than an invisible
	// one.
	live := liveStacks(dump)
	if n := countMatching(live, dispatcherFrame); n == 0 {
		t.Fatalf("blind-spot scenario: no live Dispatcher.Do goroutine in the dump; "+
			"the scenario did not leak at all\n\nfull dump:\n%s", dump)
	}
	var blocked bool
	for _, s := range live {
		if !dispatcherFrame.MatchString(s) {
			continue
		}
		header, _, _ := strings.Cut(s, "\n")
		if strings.Contains(header, "chan receive") {
			blocked = true
			break
		}
	}
	if !blocked {
		t.Errorf("blind-spot scenario: Dispatcher.Do goroutine is not blocked on a channel receive\n\nfull dump:\n%s", dump)
	}
}

// inflightLine reads the `leakfixture: inflight=N` marker the fixture prints
// under -inflight.
var inflightLine = regexp.MustCompile(`leakfixture: inflight=(\d+)`)

// TestDispatcherReachabilityIsTheOnlyDifference pins down the claim the whole
// directory rests on.
//
// Both dispatcher scenarios run the same code down the same buggy path and
// strand the same goroutine on the same kind of channel receive. The only thing
// that differs is whether the global inflight map still holds the reply
// channel. If that alone flips the profile between "total 0" and "total 1",
// then the detector is deciding on reachability and nothing else.
//
// This test is the reason the directory is not just an anecdote: it holds the
// leak constant and varies reachability.
func TestDispatcherReachabilityIsTheOnlyDifference(t *testing.T) {
	tests := []struct {
		name string
		// scenario is the fixture name passed to -scenario.
		scenario string
		// wantInflight is the registry size once the failure path has run.
		wantInflight int
		// wantTotal is the exact goroutineleak total the profile must report.
		wantTotal int
	}{
		{
			name:         "failure path leaves the correlation ID registered",
			scenario:     "dispatcher",
			wantInflight: 1,
			wantTotal:    0,
		},
		{
			name:         "failure path drops the correlation ID",
			scenario:     "dispatcher-deregistered",
			wantInflight: 0,
			wantTotal:    1,
		},
	}

	header := regexp.MustCompile(`goroutineleak profile: total (\d+)`)

	for _, tc := range tests {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()
			out := runFixture(t, tc.scenario, "1", "-inflight")

			m := inflightLine.FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("%s: no inflight marker in output:\n%s", tc.name, out)
			}
			if got := atoi(t, m[1]); got != tc.wantInflight {
				t.Fatalf("%s: inflight registry holds %d entries, want %d.\n"+
					"The two scenarios only prove anything if the registry state actually differs.\n\noutput:\n%s",
					tc.name, got, tc.wantInflight, out)
			}

			h := header.FindStringSubmatch(out)
			if h == nil {
				t.Fatalf("%s: no goroutineleak header in output:\n%s", tc.name, out)
			}
			if got := atoi(t, h[1]); got != tc.wantTotal {
				t.Fatalf("%s: goroutineleak total = %d, want %d\n\noutput:\n%s",
					tc.name, got, tc.wantTotal, out)
			}
		})
	}
}

// TestGoroutineLeakProfileCounts checks the debug=1 rendering, which is the
// text pprof format and, unlike debug=2, contains leaked goroutines only.
//
// The totals are exact, not lower bounds. Every scenario here reaches a fixed
// point before the profile is taken, so the count is a property of the
// scenario rather than of the scheduler. I checked each one over 20 runs with
// GOMAXPROCS=1 plus GODEBUG=asyncpreemptoff=1 and over 20 more with neither,
// and all 40 agreed. That is worth asserting exactly: a change in these numbers
// means the detector changed its mind about something, which is the signal I
// want the test to catch.
func TestGoroutineLeakProfileCounts(t *testing.T) {
	tests := []struct {
		name      string
		scenario  string
		wantTotal int
		why       string
	}{
		{
			name:      "seven of eight workers strand on the results channel",
			scenario:  "pipeline",
			wantTotal: 7,
			why: "8 workers each take a record and block sending a result. The consumer " +
				"receives exactly one, sees the error and returns. That one worker loops " +
				"back to a jobs channel the feeder already closed and exits. 7 remain.",
		},
		{
			name:      "one reaper strands on the mutex Drain never released",
			scenario:  "sessionstore",
			wantTotal: 1,
			why:       "The store runs a single reaper goroutine.",
		},
		{
			name:      "the registered dispatcher leak is invisible",
			scenario:  "dispatcher",
			wantTotal: 0,
			why: "The goroutine is stranded, but the global inflight map still holds its " +
				"reply channel, so the detector treats it as maybe-runnable.",
		},
		{
			name:      "the deregistered dispatcher leak is reported",
			scenario:  "dispatcher-deregistered",
			wantTotal: 1,
			why:       "Same leak, no global reference to the reply channel.",
		},
	}

	header := regexp.MustCompile(`goroutineleak profile: total (\d+)`)

	for _, tc := range tests {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()
			out := runFixture(t, tc.scenario, "1")
			m := header.FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("no %q header in debug=1 output:\n%s", "goroutineleak profile: total", out)
			}
			if total := atoi(t, m[1]); total != tc.wantTotal {
				t.Fatalf("%s: goroutineleak total = %d, want %d.\n%s\n\noutput:\n%s",
					tc.name, total, tc.wantTotal, tc.why, out)
			}
		})
	}
}

// countProbeLine matches the two markers the fixture prints under -countprobe.
var countProbeLine = regexp.MustCompile(`leakfixture: count-(before|after)-profile=(\d+)`)

// TestProfileCountIsStaleUntilTheProfileIsWritten records a trap in the API.
//
// pprof.Lookup("goroutineleak").Count() looks like a cheap way to ask "am I
// leaking goroutines?", the way Count() on the goroutine profile answers "how
// many goroutines are there?". It is not the same kind of question. For
// goroutineleak the runtime returns work.goroutineLeak.count, which is only
// written during a GC cycle that ran leak detection, and only Profile.WriteTo
// asks for one of those. Nothing else in the runtime ever schedules one.
//
// So a monitoring loop polling Count() on a process with seven stranded
// goroutines reads 0 forever. The count is a record of the last profile taken,
// not a live measurement.
func TestProfileCountIsStaleUntilTheProfileIsWritten(t *testing.T) {
	t.Parallel()

	// The pipeline scenario strands 7 goroutines well before the profile runs.
	out := runFixture(t, "pipeline", "1", "-countprobe")

	matches := countProbeLine.FindAllStringSubmatch(out, -1)
	if len(matches) != 2 {
		t.Fatalf("want a before and an after count marker, got %d:\n%s", len(matches), out)
	}

	got := map[string]int{}
	for _, m := range matches {
		got[m[1]] = atoi(t, m[2])
	}

	if got["before"] != 0 {
		t.Errorf("Count() before the first profile write = %d, want 0.\n"+
			"If this is now non-zero, go1.27 gained a leak-detection GC that runs on its own, "+
			"and polling Count() became meaningful.\n\noutput:\n%s", got["before"], out)
	}
	if got["after"] != 7 {
		t.Errorf("Count() after the profile write = %d, want 7\n\noutput:\n%s", got["after"], out)
	}
}

func atoi(t *testing.T, s string) int {
	t.Helper()
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			t.Fatalf("not a number: %q", s)
		}
		n = n*10 + int(r-'0')
	}
	return n
}
