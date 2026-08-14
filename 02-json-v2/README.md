# 02-json-v2

Companion code for post 3 of the Go 1.27 series,
[Go 1.27 and encoding/json/v2](https://ajitem.com/blog/go-1-27-json-v2).

Written and benchmarked against `go1.27rc1`, cut from `release-branch.go1.27` on
18 June 2026. The release notes carried a draft warning at the time of writing.
Final release is 25 August 2026.

## What this directory shows

`go1.27rc1` reimplements `encoding/json` on top of `encoding/json/v2`. The v1
package is now a set of shims that call into v2 with `json.DefaultOptionsV1()`
applied.

That is a change of implementation, not of behaviour. `encoding/json` in rc1
still accepts duplicate object member names with the last one winning, still
replaces invalid UTF-8 with U+FFFD, and still matches struct fields
case-insensitively. Strictness is opt-in, and the way to opt in is to import
`encoding/json/v2` yourself.

The accurate framing is: v1 API, v2 engine, v1 semantics.

Four things are here.

| What | Where |
|---|---|
| The behaviour contrast, v1 against v2 on identical inputs | `semantics.go`, `semantics_test.go`, `cmd/jsonsemantics` |
| The `Options` that restore v1 semantics or opt into strictness | `options.go`, `options_test.go` |
| Cross-version marshal and unmarshal benchmarks | `compare/` (a nested `go 1.26` module) |
| A `jsontext` streaming redactor, measured against a `map[string]any` round trip | `redact.go`, `payload.go`, `redact_bench_test.go` |

Plus `testdata/nojsonv2/`, two throwaway modules that demonstrate
`GOEXPERIMENT=nojsonv2`.

## Run it

Every command assumes `$(go env GOPATH)/bin` is on `PATH` and is run from the
repository root unless stated otherwise. Bare `go` on my machine is 1.24.2 and
will not build any of this.

```sh
# Tests and vet.
GOTOOLCHAIN=local go1.27rc1 test ./02-json-v2/...
GOTOOLCHAIN=local go1.27rc1 vet ./02-json-v2/...

# The behaviour contrast, printed.
GOTOOLCHAIN=local go1.27rc1 run ./02-json-v2/cmd/jsonsemantics

# The redaction benchmarks. Read allocs/op and B/op, not ns/op.
GOTOOLCHAIN=local go1.27rc1 test -run='^$' -bench=Redact -benchtime=200x ./02-json-v2/

# The cross-version benchmarks, same source compiled by both toolchains.
cd 02-json-v2/compare
GOTOOLCHAIN=local go1.26.5  test -run='^$' -bench=. -benchtime=1x -count=1 ./...
GOTOOLCHAIN=local go1.27rc1 test -run='^$' -bench=. -benchtime=1x -count=1 ./...
```

`make bench-json` from the repository root runs the `compare/` module under both
toolchains and writes `results/02-json-v2-126.txt` and
`results/02-json-v2-127.txt`.

### The `GOEXPERIMENT=nojsonv2` demonstrations

Both live under `testdata/`, so `go test ./...` never sees them and neither can
break the build.

```sh
# Which engine is compiled in. Same source, three answers.
cd 02-json-v2/testdata/nojsonv2/engine
GOTOOLCHAIN=local go1.26.5  run .
GOTOOLCHAIN=local go1.27rc1 run .
GOEXPERIMENT=nojsonv2 GOTOOLCHAIN=local go1.27rc1 run .

# encoding/json/v2 is importable only with the experiment on.
cd ../importv2
GOTOOLCHAIN=local go1.27rc1 run .                        # works
GOEXPERIMENT=nojsonv2 GOTOOLCHAIN=local go1.27rc1 run .  # fails to build
```

## Captured output

### `cmd/jsonsemantics` under `go1.27rc1`

```
go1.27rc1: encoding/json against encoding/json/v2, same inputs
==============================================================

duplicate object name
  the member "subject" appears twice
  input: {"subject":"alice","action":"read","subject":"root","resource":"/etc/shadow"}

  encoding/json        accepted
                       subject="root" action="read" resource="/etc/shadow"
  encoding/json/v2     rejected
                       jsontext: duplicate object member name "subject"

invalid UTF-8
  the subject carries a lone 0xff byte
  input: {"subject":"ali\xffce","action":"read","resource":"/v1/invoices"}

  encoding/json        accepted
                       subject="ali<U+FFFD>ce" action="read" resource="/v1/invoices"
  encoding/json/v2     rejected
                       jsontext: invalid UTF-8 within "/subject" after offset 15

case-mismatched names
  the document spells "subject" as "SUBJECT"
  input: {"SUBJECT":"alice","Action":"read","resource":"/v1/invoices"}

  encoding/json        accepted
                       subject="alice" action="read" resource="/v1/invoices"
  encoding/json/v2     accepted
                       subject="" action="" resource="/v1/invoices"
```

The third block is the one worth staring at. `encoding/json/v2` does not reject
a case-mismatched member name. It treats it as an unknown member and ignores it,
so the struct comes back with two empty fields and no error. v1 folds the case
and fills them in. Both are silent, in opposite directions.

On the encoding side:

```
marshalling a Go string that is not valid UTF-8:
  encoding/json      wrote {"subject":"ali<U+FFFD>ce","action":"read","resource":"/v1/invoices"}
                     (the 0xff byte became U+FFFD, silently)
  encoding/json/v2   refused: jsontext: invalid UTF-8 within "/subject" after offset 11
```

`<U+FFFD>` above stands for the three raw bytes `ef bf bd`, written out so this
file stays readable.

### `testdata/nojsonv2/engine` on all three configurations

```
=== GOTOOLCHAIN=local go1.26.5 run .
toolchain:   go1.26.5
GOEXPERIMENT not set
marshalled:  {"subject":"ali\ufffdce","action":"read","resource":"/v1/invoices"}
engine:      v1 (U+FFFD written as the six-character escape)
duplicates:  accepted, subject="root"

=== GOTOOLCHAIN=local go1.27rc1 run .
toolchain:   go1.27rc1
GOEXPERIMENT not set
marshalled:  {"subject":"ali<U+FFFD>ce","action":"read","resource":"/v1/invoices"}
engine:      v2 (U+FFFD written as three raw UTF-8 bytes)
duplicates:  accepted, subject="root"

=== GOEXPERIMENT=nojsonv2 GOTOOLCHAIN=local go1.27rc1 run .
toolchain:   go1.27rc1-X:nojsonv2
GOEXPERIMENT requested: nojsonv2
marshalled:  {"subject":"ali\ufffdce","action":"read","resource":"/v1/invoices"}
engine:      v1 (U+FFFD written as the six-character escape)
duplicates:  accepted, subject="root"
```

Three things fall out of that.

The escaping of U+FFFD is the only byte-level change I found in v1's output
between `go1.26.5` and `go1.27rc1`. 1.26 writes the six-character JSON escape,
rc1 writes the three raw UTF-8 bytes. Both documents decode to the same string.
Anything comparing marshal output against a golden file will still notice.

Turning the experiment off puts the escaping back, which is what makes this a
test of the engine rather than of the release.

The duplicate is accepted in all three. The engine changed. The semantics did
not.

### `testdata/nojsonv2/importv2` with the experiment off

```
package importv2
	imports encoding/json/jsontext: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/jsontext
package importv2
	imports encoding/json/v2: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/v2
```

`GOEXPERIMENT=nojsonv2` does not change how `encoding/json/v2` behaves. It
removes the package, and `encoding/json/jsontext` with it. There is no runtime
GODEBUG and no way to fall back at run time: a binary either has v2 compiled in
or does not compile. The GOROOT paths are this machine's.

## The option sets

`options.go` names five positions. All of them are values, so a codebase can
pass the same one everywhere rather than repeating a call convention.

| Function | What it does |
|---|---|
| `V1Semantics()` | `json.DefaultOptionsV1()`. Exactly what the rc1 shims apply. Changes nothing. |
| `V1SemanticsStrictText()` | v1 everywhere, except duplicate names and invalid UTF-8 are refused. |
| `V2Defaults()` | RFC 7493: unique names, mandatory UTF-8, case-sensitive matching. |
| `V2Strict()` | v2 defaults plus `RejectUnknownMembers(true)`. |
| `V2CaseInsensitive()` | v2 defaults plus `MatchCaseInsensitiveNames(true)`, for producers that were never tidied up. |

v1's own `Marshal` and `Unmarshal` take no options: their signatures are frozen.
`json.Options` exists in rc1 as an alias for the type `encoding/json/v2` uses,
and the v1 package exports constructors for it, but the only way to apply one is
to call a v2 function.

`V1SemanticsStrictText` has a catch worth knowing before reaching for it.
`DefaultOptionsV1` implies `ReportErrorsWithLegacySemantics`, which rewrites
errors into v1's shapes. A rejection under that option set arrives as a
`*json.SyntaxError` carrying the bare text `duplicate object member name`, not
as a `*jsontext.SyntacticError`, and `errors.Is(err, jsontext.ErrDuplicateName)`
is false. The input is refused, which is the point, but the error is no longer
machine-classifiable. `TestV1ErrorSemanticsFlattenStrictErrors` pins both halves.

## The streaming redactor

`redact.go` walks a document as `jsontext` tokens, rewrites the values at a set
of JSON pointers, and copies everything else through untouched. It never builds
the document.

The comparison is against `RedactViaMap`, which does the same job the way it has
always been done: decode into `map[string]any`, walk to the target, assign,
re-encode. Measured on the 64-item and 512-item payment webhook in `payload.go`,
at `-benchtime=200x` on `go1.27rc1`:

| Benchmark | allocs/op |
|---|---|
| `BenchmarkRedact/jsontext_stream/64_items` | 100 |
| `BenchmarkRedact/jsontext_stream/512_items` | 100 |
| `BenchmarkRedact/map_round_trip/64_items` | 1305 |
| `BenchmarkRedact/map_round_trip/512_items` | 9394 |

The streaming figure is flat in the document's size and the map figure is not.
That is the shape of the result, and it is contention-immune, so it holds
whatever else is running on the machine. Timings are recorded in Phase B on an
idle machine, not here.

Two things the map round trip gets wrong that the streaming redactor does not,
both asserted in `TestRedactPreservesWhatTheMapRoundTripDestroys`:

- It reorders object members, because `encoding/json` sorts map keys. The
  redacted document no longer matches the sender's byte order.
- It rounds every number through `float64`. The payload carries
  `"sequence":9007199254740993`, which is 2^53 + 1, and the map round trip
  returns `9007199254740992`.

The redactor keeps the current pointer in a reused byte buffer rather than
calling `jsontext.Pointer.AppendToken`, which allocates a string at every value
position. `BenchmarkPointerAppendToken` and `BenchmarkAppendPointerToken` show
32 B and 1 alloc against 0 B and 0 allocs.
`TestAppendPointerTokenMatchesStdlib` uses the standard library as the oracle
for the RFC 6901 escaping, so the local copy cannot drift.

## What is not here

No claim that Go 1.27 makes `encoding/json` strict. It does not, and the
correction is the story.

No `jsontext.WithByteLimit` or `jsontext.WithDepthLimit`. Both are documented in
`$GOROOT/src/encoding/json/jsontext/options.go`, and both sit inside a `/* ... */`
block in `go1.27rc1`, so neither is exported. See `NOTES.md`.

No ns/op figures. Phase A ran six benchmark processes at once on 14 cores, which
measures scheduler contention rather than Go 1.27.
