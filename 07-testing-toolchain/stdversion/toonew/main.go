// Package toonew is a deliberately broken fixture for go1.27rc1's stdversion
// vet check. It is a nested module (its own go.mod, go 1.21) excluded from
// the parent module's build, so it never runs as part of
// "go test ./07-testing-toolchain/...". Its only purpose is to be vetted
// directly and to capture the exact diagnostic stdversion produces.
//
// The module declares go 1.21 but calls slices.Concat, added in Go 1.22.
// stdversion catches this at vet time, something the compiler alone would not
// flag since slices.Concat compiles fine under a go1.27rc1 toolchain
// regardless of the go.mod version; only the language version gate in vet
// notices the mismatch.
//
// go 1.21 rather than something lower is deliberate: stdversion.go
// (golang.org/x/tools/go/analysis/passes/stdversion) explicitly skips modules
// marked before go1.21, since the go directive was not clearly specified as a
// toolchain requirement before then. A module declaring go 1.20 with the same
// slices.Concat call produces no diagnostic at all.
package toonew

import "slices"

// Combine concatenates two batches of metric samples for a single upload.
// Written with slices.Concat, which does not exist at the go 1.21 language
// version this file claims.
func Combine(a, b []int) []int {
	return slices.Concat(a, b)
}
