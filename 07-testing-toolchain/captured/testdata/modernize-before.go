// Package sample is a nested module (its own go.mod, go 1.27) written
// deliberately in pre-modernisation idiom, to be run through
// "go fix -diff" and "go fix" so the real before/after diff can be captured
// under captured/. It is excluded from the parent module's build.
//
// Companion to https://ajitem.com/blog/go-1-27-net-http-testing-toolchain
package sample

import "sort"

// Tags holds arbitrary metadata attached to a metric sample. Written with
// interface{} rather than any, the pre-1.18 idiom.
type Tags map[string]interface{}

// Max returns the larger of a and b, written as the pre-1.21 if/else idiom
// that min and max as builtins made unnecessary.
func Max(a, b int) int {
	var m int
	if a > b {
		m = a
	} else {
		m = b
	}
	return m
}

// SortedCopy returns a sorted copy of xs, written with sort.Slice rather than
// the type-safe slices.Sort added in Go 1.21.
func SortedCopy(xs []int) []int {
	out := append([]int(nil), xs...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// SumFirst adds up the first n elements of xs, written as a classic
// three-clause loop rather than a range-over-int.
func SumFirst(xs []int, n int) int {
	total := 0
	for i := 0; i < n; i++ {
		total += xs[i]
	}
	return total
}
