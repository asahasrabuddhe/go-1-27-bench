package genericmethods_test

import (
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"strings"
	"testing"

	genericmethods "github.com/asahasrabuddhe/go-1-27-bench/01-generic-methods"
)

// This file asserts the two cases that must NOT compile.
//
// Both are quoted in the blog post as evidence about go1.27rc1, so both need a
// test rather than a comment. If the final release changes either behaviour,
// these tests fail and the post gets corrected instead of quietly going stale.
//
// The two failures happen at different stages, which is itself worth knowing:
//
//   - An interface method declaring type parameters is rejected by the
//     PARSER. It never reaches the type checker.
//   - An uninstantiated generic function passed to append is rejected by the
//     TYPE CHECKER. It parses cleanly.
//
// checkFile therefore collects errors from both stages.
//
// The fixtures carry //go:build ignore so that `go build ./...` skips them.
// go/parser ignores build constraints, so it reads them regardless, and the
// checker compiled into the test binary is the one from the toolchain running
// the test.

// checkFile parses and type-checks a single source file, returning every
// diagnostic produced, from whichever stage produced it.
func checkFile(t *testing.T, path string) []string {
	t.Helper()

	var got []string

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.AllErrors)
	if err != nil {
		// A syntax error means type checking never runs, so these are all the
		// diagnostics there will be.
		var list scanner.ErrorList
		if errors.As(err, &list) {
			for _, e := range list {
				got = append(got, e.Error())
			}
		} else {
			got = append(got, err.Error())
		}
		return got
	}

	conf := types.Config{
		Importer: importer.Default(),
		// Collect every error rather than stopping at the first, so a change
		// in error ordering does not turn into a confusing failure.
		Error: func(err error) {
			got = append(got, err.Error())
		},
	}

	// Errors are delivered through conf.Error; the returned error is just the
	// first of them and is deliberately ignored here.
	_, _ = conf.Check("fixture", fset, []*ast.File{file}, nil)

	return got
}

// assertDiagnostic fails unless one of the diagnostics contains want.
func assertDiagnostic(t *testing.T, got []string, want string) {
	t.Helper()

	if len(got) == 0 {
		t.Fatalf("expected a diagnostic containing %q, but the fixture compiled cleanly; go1.27 may have changed and the post must be corrected", want)
	}
	for _, g := range got {
		if strings.Contains(g, want) {
			return
		}
	}
	t.Errorf("no diagnostic contained %q; got %v", want, got)
}

// TestInterfaceMethodCannotDeclareTypeParameters pins the limit of the
// feature. Methods on concrete types may declare type parameters in
// go1.27rc1. Interface methods may not, and the parser is what says so.
func TestInterfaceMethodCannotDeclareTypeParameters(t *testing.T) {
	t.Parallel()

	got := checkFile(t, "testdata/interface_method_typeparams.go")
	assertDiagnostic(t, got, "interface method must have no type parameters")
}

// TestAppendArgumentDoesNotInfer records a discrepancy between the release
// note wording and go1.27rc1.
//
// The notes describe function type inference as applying to assignment
// contexts involving functions. A variadic call argument is an assignment
// context by the spec's definition, so passing an uninstantiated generic
// function to append reads like it ought to infer. It does not.
//
// TestAssignmentContextStillInfers is the control: the same function infers in
// a plain assignment, so this is specific to the append argument position
// rather than a problem with the function itself.
func TestAppendArgumentDoesNotInfer(t *testing.T) {
	t.Parallel()

	got := checkFile(t, "testdata/appendinference/append.go")
	assertDiagnostic(t, got, "cannot use generic function NotBlank without instantiation")
}

// TestAssignmentContextStillInfers is the control for the test above.
func TestAssignmentContextStillInfers(t *testing.T) {
	t.Parallel()

	// PrimaryRule is `var PrimaryRule FieldRule = NotBlank`, an uninstantiated
	// generic function assigned to a named function type. If the package
	// compiles at all, that inference succeeded. Exercising the value proves
	// it holds the rule rather than a nil function.
	if err := genericmethods.PrimaryRule("   "); err == nil {
		t.Error("expected the inferred NotBlank rule to reject a blank value")
	}
	if err := genericmethods.PrimaryRule("a real title"); err != nil {
		t.Errorf("expected the inferred NotBlank rule to accept a valid value, got %v", err)
	}
}
