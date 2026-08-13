//go:build ignore

// This file does not compile, on purpose.
//
// go1.27rc1 widened function type inference to cover more assignment
// contexts. The variadic arguments of a call are an assignment context by the
// spec's definition, so passing an uninstantiated generic function to append
// ought to infer. It does not.
//
// Reproduce:
//
//	go1.27rc1 build testdata/appendinference/append.go
//
// Observed on go1.27rc1 darwin/arm64:
//
//	testdata/appendinference/append.go:30:22: cannot use generic function NotBlank without instantiation
//
// The same function infers without complaint in a plain assignment, which is
// the control case in TestAppendNeedsExplicitInstantiation.
package main

type FieldRule func(string) error

func NotBlank[S ~string](v S) error { return nil }

func main() {
	var base []FieldRule

	// The natural spelling, rejected by go1.27rc1.
	base = append(base, NotBlank)

	_ = base
}
