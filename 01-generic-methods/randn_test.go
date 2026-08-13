package genericmethods_test

import (
	"math/rand/v2"
	"testing"
	"time"

	genericmethods "github.com/asahasrabuddhe/go-1-27-bench/01-generic-methods"
)

// newSeededSource returns a source with a fixed seed, so that every assertion
// below is reproducible. This is the whole reason the method form matters: a
// seeded source is only useful if the draw actually reads from it.
func newSeededSource() rand.Source {
	return rand.NewPCG(0x5eed, 0x1727)
}

// TestDelayIsBoundedByPolicy checks the jitter window for each attempt.
//
// Full jitter draws from [0, capped), so the assertion is a bound rather than
// an exact value. The exact-sequence assertion lives in the next test.
func TestDelayIsBoundedByPolicy(t *testing.T) {
	const (
		base = 100 * time.Millisecond
		max  = 2 * time.Second
	)

	tests := []struct {
		name       string
		attempt    int
		wantWindow time.Duration
	}{
		{name: "first attempt uses base", attempt: 0, wantWindow: 100 * time.Millisecond},
		{name: "second attempt doubles", attempt: 1, wantWindow: 200 * time.Millisecond},
		{name: "third attempt doubles again", attempt: 2, wantWindow: 400 * time.Millisecond},
		{name: "fourth attempt doubles again", attempt: 3, wantWindow: 800 * time.Millisecond},
		{name: "growth stops at max", attempt: 6, wantWindow: 2 * time.Second},
		{name: "far past max stays capped", attempt: 40, wantWindow: 2 * time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := genericmethods.NewBackoffPolicy(base, max, newSeededSource())

			// Draw repeatedly: a single draw could land inside the window by
			// luck even if the bound were wrong.
			for i := 0; i < 200; i++ {
				got := p.Delay(tc.attempt)
				if got < 0 {
					t.Fatalf("Delay(%d) = %v, want >= 0", tc.attempt, got)
				}
				if got >= tc.wantWindow {
					t.Fatalf("Delay(%d) = %v, want < %v", tc.attempt, got, tc.wantWindow)
				}
			}
		})
	}
}

// TestDelayIsReproducibleFromItsOwnSource is the point of the generic method.
//
// Two policies built from identically seeded sources must produce identical
// schedules, because each draws from the source it owns.
func TestDelayIsReproducibleFromItsOwnSource(t *testing.T) {
	const (
		base = 50 * time.Millisecond
		max  = time.Second
	)

	first := genericmethods.NewBackoffPolicy(base, max, newSeededSource())
	second := genericmethods.NewBackoffPolicy(base, max, newSeededSource())

	for attempt := 0; attempt < 8; attempt++ {
		want := first.Delay(attempt)
		got := second.Delay(attempt)
		if got != want {
			t.Errorf("attempt %d: second policy = %v, first = %v; sources were seeded identically so these must match",
				attempt, got, want)
		}
	}
}

// TestDelayDiffersAcrossSeeds guards against the method silently reading the
// global source. If it did, differently seeded policies would agree, and this
// test would fail.
func TestDelayDiffersAcrossSeeds(t *testing.T) {
	const (
		base = 50 * time.Millisecond
		max  = time.Second
	)

	a := genericmethods.NewBackoffPolicy(base, max, rand.NewPCG(1, 2))
	b := genericmethods.NewBackoffPolicy(base, max, rand.NewPCG(99, 100))

	// Compare a run of draws. Any single pair could collide by chance; a whole
	// sequence colliding would mean the draws are not coming from the seeds.
	var identical int
	const draws = 32
	for attempt := 0; attempt < draws; attempt++ {
		if a.Delay(attempt%6) == b.Delay(attempt%6) {
			identical++
		}
	}
	if identical == draws {
		t.Error("differently seeded policies produced identical schedules; the draw is not reading the policy's own source")
	}
}

// TestSampleIndexInfersInt shows the same method inferring int rather than
// time.Duration, from the argument type alone.
func TestSampleIndexInfersInt(t *testing.T) {
	tests := []struct {
		name string
		n    int
	}{
		{name: "single element", n: 1},
		{name: "small slice", n: 8},
		{name: "larger slice", n: 1024},
		{name: "zero is clamped", n: 0},
		{name: "negative is clamped", n: -5},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := genericmethods.NewBackoffPolicy(time.Millisecond, time.Second, newSeededSource())

			for i := 0; i < 100; i++ {
				got := p.SampleIndex(tc.n)
				if tc.n <= 0 {
					if got != 0 {
						t.Fatalf("SampleIndex(%d) = %d, want 0", tc.n, got)
					}
					continue
				}
				if got < 0 || got >= tc.n {
					t.Fatalf("SampleIndex(%d) = %d, want in [0, %d)", tc.n, got, tc.n)
				}
			}
		})
	}
}

// TestPackageFuncIgnoresPolicySource documents the limitation of the pre-1.27
// form. It draws from the global source, so it cannot be pinned by a seed.
//
// The assertion is deliberately weak: the point is that the value is in range
// but not reproducible, and asserting irreproducibility directly would be a
// flaky test.
func TestPackageFuncIgnoresPolicySource(t *testing.T) {
	const (
		base = 100 * time.Millisecond
		max  = time.Second
	)

	for i := 0; i < 100; i++ {
		got := genericmethods.DelayViaPackageFunc(base, max, 2)
		if got < 0 || got >= 400*time.Millisecond {
			t.Fatalf("DelayViaPackageFunc = %v, want in [0, 400ms)", got)
		}
	}
}
