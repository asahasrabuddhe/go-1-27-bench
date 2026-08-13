//go:build ignore

// This file does not compile, on purpose.
//
// Go 1.27 allows methods to declare type parameters, but only on concrete
// types. An interface method still cannot declare them, because the compiler
// would have no way to build a method set for the interface: each type
// argument would need its own entry.
//
// Run:
//
//	go1.27rc1 vet testdata/interface_method_typeparams.go
//
// The exact error is recorded in the directory README.
package main

type Article struct {
	Title string
}

// Repository tries to put a type parameter on an interface method.
type Repository interface {
	// Project is the method that cannot be declared.
	Project[R any](f func(Article) R) []R
}

func main() {}
