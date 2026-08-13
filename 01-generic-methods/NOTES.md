# NOTES: 01-generic-methods

Handover for the post writer. Read this before drafting
`go-1-27-generic-methods`.

## What is here

| File | Contents |
|---|---|
| `store.go` | `Store[E]`, `Query[E]` with generic methods, each beside its pre-1.27 package-level equivalent |
| `inference.go` | Function type inference contexts: changed, unchanged, and the one still broken |
| `randn.go` | `(*Rand).N` used for jittered backoff, against the package-level `rand.N` |
| `testdata/interface_method_typeparams.go` | Does not compile, on purpose |
| `testdata/appendinference/append.go` | Does not compile, on purpose |
| `compileerrors_test.go` | Asserts both non-compiling fixtures |

## Test names to look for in `results/01-generic-methods.txt`

- `TestInterfaceMethodCannotDeclareTypeParameters`
- `TestAppendArgumentDoesNotInfer`
- `TestAssignmentContextStillInfers`
- `TestAppendNeedsExplicitInstantiation`
- `TestDelayIsBoundedByPolicy`
- `TestDelayIsReproducibleFromItsOwnSource`
- `TestDelayDiffersAcrossSeeds`
- `TestSampleIndexInfersInt`
- `TestPackageFuncIgnoresPolicySource`

No benchmarks in this directory. Nothing here produces a timing number, so the
post should quote no ns/op figures for part 2.

## Findings

### 1. Four inference contexts changed, four did not

Measured by compiling each context in isolation under both toolchains. Full
table in `README.md`.

New in `go1.27rc1`: struct composite literals, slice literals, map literal
values, channel sends.

Already inferring in `go1.26.5`: var declarations, return statements, struct
field assignment, ordinary function call arguments.

The post should not say "inference now works in assignment contexts" without
that split. Half of them already worked.

### 2. DISCREPANCY: the builtin `append` still does not infer

`append(b, NotBlank)` fails on **both** `go1.26.5` and `go1.27rc1`:

```
cannot use generic function NotBlank without instantiation
```

This is not a regression. It never worked and still does not.

The sharp version of the finding: it is specific to the **builtin**, not to
variadic arguments. A user-defined `func takesRules(rs ...FieldRule)` accepts
the uninstantiated `NotBlank` in `go1.27rc1` without complaint. So the
inconsistency is between `append` and every other variadic call, not between
variadic and non-variadic.

The release notes describe inference as applying to assignment contexts
involving functions, and a variadic argument is an assignment context by the
spec's definition. Write this up as a gap, and say plainly that explicit
instantiation is the fix and costs nothing at runtime.

### 3. The two failures happen at different stages

Worth a sentence in the post, because it explains why the errors read so
differently:

- Interface method with type parameters: rejected by the **parser**. Type
  checking never runs. Second error (`undefined: R`) is fallout from the
  first, not a separate problem.
- `append` with an uninstantiated generic function: parses cleanly, rejected
  by the **type checker**.

### 4. `Rand.N` is the standard library eating the workaround

`go1.26.5` has only the package-level `N` (`rand.go:323`). `go1.27rc1` has the
method at `rand.go:210` **and** keeps the function at `rand.go:333`.

This is the strongest illustration available: the standard library shipped the
package-level-function workaround for the same reason application code did,
and 1.27 let it add the method. Both forms still exist, so the post should not
claim the function was removed or deprecated.

The practical difference is testability. The method draws from a `*Rand` the
caller seeded; the function draws from the global source.

## What the post must NOT claim

- Do **not** say generic methods work on interfaces. They do not, and the
  parser rejects it.
- Do **not** say inference "now works everywhere" or "in all assignment
  contexts". `append` is a counterexample, and four contexts already worked
  before 1.27.
- Do **not** say `append` inference regressed. It never worked.
- Do **not** say variadic arguments do not infer. User-defined variadic
  functions do infer; only the builtin does not.
- Do **not** say `rand.N` the function was replaced or deprecated. Both the
  function and the new method exist in `go1.27rc1`.
- No ns/op figures: this directory produces no timings.
