package genericmethods

import (
	"math/rand/v2"
	"time"
)

// The standard library was living with the same workaround this directory
// demonstrates.
//
// Before Go 1.27, math/rand/v2 could offer a generic draw only as a
// package-level function:
//
//	func N[Int intType](n Int) Int
//
// That form reads from the global source. It could not be a method, because a
// method could not declare a type parameter, so there was no way to write a
// generic draw bound to one specific *Rand.
//
// In go1.27rc1 the method exists as well:
//
//	func (r *Rand) N[Int intType](n Int) Int      // rand.go:210
//	func N[Int intType](n Int) Int                // rand.go:333
//
// Verified by reading both toolchains: go1.26.5 has only the package-level
// function at rand.go:323. go1.27rc1 has both.
//
// The difference matters whenever a caller needs a reproducible sequence. The
// package-level function draws from a source shared with the rest of the
// program, so a test cannot pin it. The method draws from a *Rand the caller
// owns and seeded.

// BackoffPolicy computes retry delays with full jitter.
//
// It holds its own *Rand so that a test can seed it and assert an exact
// schedule. Sharing the global source would make the schedule depend on
// whatever else in the process happened to draw from it.
type BackoffPolicy struct {
	Base time.Duration
	Max  time.Duration
	rand *rand.Rand
}

// NewBackoffPolicy returns a policy drawing from the supplied source.
//
// Pass a seeded source in tests. Pass one seeded from the OS in production.
func NewBackoffPolicy(base, max time.Duration, src rand.Source) *BackoffPolicy {
	return &BackoffPolicy{
		Base: base,
		Max:  max,
		rand: rand.New(src),
	}
}

// Delay returns the jittered delay for the given zero-based attempt.
//
// The uncapped delay doubles per attempt. The returned delay is drawn
// uniformly from [0, capped), which is the "full jitter" strategy: it spreads
// a thundering herd of retrying clients across the whole window instead of
// synchronising them on the same instant.
func (p *BackoffPolicy) Delay(attempt int) time.Duration {
	capped := p.Base << attempt
	if capped > p.Max || capped <= 0 {
		capped = p.Max
	}

	// The generic method, new in go1.27rc1.
	//
	// time.Duration is an int64, so it satisfies the intType constraint and
	// Int is inferred as time.Duration. No conversion to int64 and back is
	// needed, and the result is already a Duration.
	return p.rand.N(capped)
}

// DelayViaPackageFunc is the pre-1.27 shape, kept for contrast.
//
// It reaches the same result, but only by drawing from the global source. The
// policy's own seeded *Rand is ignored, so two policies seeded differently
// produce the same sequence here, and a test cannot pin it.
//
// This is the workaround the standard library itself shipped until the method
// became expressible.
func DelayViaPackageFunc(base, max time.Duration, attempt int) time.Duration {
	capped := base << attempt
	if capped > max || capped <= 0 {
		capped = max
	}
	return rand.N(capped)
}

// SampleIndex returns a uniform index into a slice of length n.
//
// It shows the same method inferring a different type argument, int, from its
// argument alone.
func (p *BackoffPolicy) SampleIndex(n int) int {
	if n <= 0 {
		return 0
	}
	return p.rand.N(n)
}
