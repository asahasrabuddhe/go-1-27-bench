// Package demo is a nested module (its own go.mod) that exists only to be run
// with "go test -json" so its raw event stream can be captured under
// captured/. It is not exercised by "go test ./07-testing-toolchain/..." at
// the parent module.
//
// Companion to https://ajitem.com/blog/go-1-27-net-http-testing-toolchain
package demo

// Clamp restricts v to the inclusive range [lo, hi]. It is the same shape of
// bounds check a rate limiter or a backoff policy uses, kept deliberately
// small so the test output captured from it stays readable.
func Clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
