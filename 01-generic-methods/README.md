# 01-generic-methods

Backs [Generic methods](https://ajitem.com/blog/go-1-27-generic-methods),
part 2 of the Go 1.27 series.

Built against `go1.27rc1`. Comparison behaviour checked against `go1.26.5`.
See [`../ENVIRONMENT.md`](../ENVIRONMENT.md) for the machine.

## What this shows

1. **Generic methods on a concrete type.** `Store[E]` and `Query[E]` declare
   methods that take their own type parameters: `Project[R]`, `GroupBy[K]`,
   `Fold[A]`, `Collect[R]`. Each sits beside the package-level function that
   was the only way to write it before 1.27: `ProjectStore`, `GroupStoreBy`,
   `FoldStore`, `CollectQuery`. Both forms are in `store.go`, compiled and
   tested together, so the difference is visible in code rather than described
   in prose.
2. **Generalised function type inference.** `inference.go` works through the
   contexts that changed, the contexts that already worked, and the one that
   still does not.
3. **`math/rand/v2`'s generic `Rand.N` method.** `randn.go` uses it for
   jittered retry backoff, and shows why the method form matters: the
   package-level function draws from the global source and cannot be pinned by
   a seed.
4. **The case that cannot compile.** An interface method may not declare type
   parameters. The fixture and the exact error are below.

## Run it

```bash
GOTOOLCHAIN=local go1.27rc1 test ./01-generic-methods/...
```

Vet:

```bash
GOTOOLCHAIN=local go1.27rc1 vet ./01-generic-methods/...
```

## Function type inference, measured

Each context below was compiled in isolation under both toolchains, assigning
an uninstantiated generic function `NotBlank[S ~string]` to the named function
type `FieldRule`.

| Context | go1.26.5 | go1.27rc1 |
|---|---|---|
| `var r FieldRule = NotBlank` | infers | infers |
| `return NotBlank` | infers | infers |
| `p.Primary = NotBlank` | infers | infers |
| `takesRule(NotBlank)` (call argument) | infers | infers |
| `Policy{Primary: NotBlank}` (struct literal) | **fails** | infers |
| `[]FieldRule{NotBlank}` (slice literal) | **fails** | infers |
| `map[string]FieldRule{"a": NotBlank}` | **fails** | infers |
| `ch <- NotBlank` (channel send) | **fails** | infers |
| `append(b, NotBlank)` | **fails** | **fails** |

Four contexts started inferring in `go1.27rc1`: struct composite literals,
slice literals, map literal values, and channel sends. Four already inferred
and are listed so the post can be precise about what actually changed.

## The two things that do not compile

### An interface method cannot declare type parameters

`testdata/interface_method_typeparams.go`. Rejected by the **parser**, so it
never reaches the type checker:

```
$ go1.27rc1 build ./testdata/interface_method_typeparams.go
# command-line-arguments
testdata/interface_method_typeparams.go:24:9: interface method must have no type parameters
testdata/interface_method_typeparams.go:24:33: undefined: R
```

Methods on concrete types may declare type parameters. Interface methods may
not, because the method set of the interface would need one entry per possible
type argument.

Asserted by `TestInterfaceMethodCannotDeclareTypeParameters`.

### The builtin `append` does not infer

`testdata/appendinference/append.go`. Rejected by the **type checker**:

```
$ go1.27rc1 build ./testdata/appendinference/append.go
# command-line-arguments
testdata/appendinference/append.go:30:22: cannot use generic function NotBlank without instantiation
```

This is specific to the builtin. A user-defined variadic function accepts the
same uninstantiated argument without complaint in `go1.27rc1`:

| Call | go1.27rc1 |
|---|---|
| `takesRules(NotBlank)` where `func takesRules(rs ...FieldRule)` | infers |
| `takesRules(NotBlank, NotBlank)` | infers |
| `append(b, NotBlank)` | **fails** |
| `append(b, NotBlank[string])` | compiles |

Explicit instantiation is the workaround and costs nothing at runtime.
`AppendDefaultRules` in `inference.go` uses it.

Asserted by `TestAppendArgumentDoesNotInfer`, with
`TestAssignmentContextStillInfers` as the control.

## `Rand.N`: the standard library's own workaround

`math/rand/v2` shipped a generic draw as a package-level function because a
method could not declare a type parameter. Verified by reading both
toolchains:

| Toolchain | Package function | Method |
|---|---|---|
| go1.26.5 | `func N[Int intType](n Int) Int` at `rand.go:323` | absent |
| go1.27rc1 | `func N[Int intType](n Int) Int` at `rand.go:333` | `func (r *Rand) N[Int intType](n Int) Int` at `rand.go:210` |

The method draws from a `*Rand` the caller owns, so a seeded source produces a
reproducible schedule. The package-level function draws from the global source
and cannot be pinned. `randn.go` shows both, and
`TestDelayDiffersAcrossSeeds` fails if the method silently reads the global
source.
