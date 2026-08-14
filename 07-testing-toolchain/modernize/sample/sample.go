// Package sample is a nested module (its own go.mod, go 1.27) that
// demonstrates go1.27rc1's "go fix" modernisers. It is excluded from the
// parent module's build.
//
// This file is the AFTER state: the actual output of running
// "GOTOOLCHAIN=local go1.27rc1 fix ./..." against the pre-modernisation
// version of this same file. Both states, and the diff between them, are
// captured verbatim under captured/:
//
//   - captured/modernize-before.go: this file before go fix ran.
//   - captured/modernize-after.go: this file after, identical to what
//     is checked in here.
//   - captured/modernize-diff.txt: the output of "go fix -diff", which
//     computes the same diff without writing it to disk.
//
// Four modernisers fired on the before state: any (interface{} -> any),
// minmax (if/else assignment -> the max builtin), slices (sort.Slice ->
// slices.Sort), and rangeint (three-clause counting loop -> range-over-int).
//
// Note the shape "go fix" left behind in Max: it collapsed the if/else into
// "m = max(a, b)" but left the surrounding "var m int" and "return m" alone,
// rather than simplifying to "return max(a, b)". The modernisers rewrite the
// specific statement they recognise; they do not also clean up what is left
// around it.
//
// Companion to https://ajitem.com/blog/go-1-27-net-http-testing-toolchain
package sample

import "slices"

// Tags holds arbitrary metadata attached to a metric sample.
type Tags map[string]any

// Max returns the larger of a and b.
func Max(a, b int) int {
	var m int
	m = max(a, b)
	return m
}

// SortedCopy returns a sorted copy of xs.
func SortedCopy(xs []int) []int {
	out := append([]int(nil), xs...)
	slices.Sort(out)
	return out
}

// SumFirst adds up the first n elements of xs.
func SumFirst(xs []int, n int) int {
	total := 0
	for i := range n {
		total += xs[i]
	}
	return total
}
