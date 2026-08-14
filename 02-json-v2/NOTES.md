# NOTES: 02-json-v2

Phase A notes for post 3, `go-1-27-json-v2`. Written against `go1.27rc1`
(darwin/arm64, cut 2026-06-18) with `go1.26.5` as the baseline.

## What I built

| File | What it is |
|---|---|
| `semantics.go` | The fixed inputs and the v1-against-v2 decode and encode helpers. `Contrast` returns both outcomes for one input. |
| `semantics_test.go` | The behaviour contrast. `TestV1KeepsV1Semantics` is the load-bearing one. |
| `options.go` | Five named `Options` positions: `V1Semantics`, `V1SemanticsStrictText`, `V2Defaults`, `V2Strict`, `V2CaseInsensitive`. |
| `options_test.go` | A 15-cell table across those positions, plus the error-shape and error-text findings. |
| `payload.go` | The payment webhook the redaction work runs over. Deterministic, no clock, no RNG. |
| `redact.go` | The `jsontext` streaming redactor and the `map[string]any` baseline it is measured against. |
| `redact_test.go` | Correctness table, pointer-escaping oracle test, and the preservation comparison. |
| `redact_bench_test.go` | The redaction and pointer-construction benchmarks. |
| `cmd/jsonsemantics/` | Runnable version of the contrast. Its output is quoted in `README.md`. |
| `compare/` | Nested `go 1.26` module. Cross-version marshal and unmarshal benchmarks, v1 API only. |
| `testdata/nojsonv2/engine/` | `go 1.26` module that reports which engine is compiled in. Runs on both toolchains and under the experiment. |
| `testdata/nojsonv2/importv2/` | `go 1.27` module that fails to build under `GOEXPERIMENT=nojsonv2`. |

I fixed one build failure inherited from the partial state: `semantics_test.go`
had two `switch` cases whose constants were byte-identical, because the constant
meant to hold the six-character escape `\ufffd` had been written with a literal
U+FFFD instead. The compiler rejected it as `duplicate case go126Form`. The
underlying claim the test makes is correct and now verified: see the escaping
discrepancy below.

## Benchmark names to look for in `results/`

### `results/02-json-v2-126.txt` and `results/02-json-v2-127.txt`

Written by `make bench-json`, which runs `02-json-v2/compare` under `go1.26.5`
and `go1.27rc1`. Same source, both toolchains, so `benchstat` attributes the
difference to the engine.

```
BenchmarkMarshal/status_flat
BenchmarkMarshal/config_nested
BenchmarkMarshal/logbatch_array
BenchmarkUnmarshalStruct/status_flat
BenchmarkUnmarshalStruct/config_nested
BenchmarkUnmarshalStruct/logbatch_array
BenchmarkUnmarshalAny/status_flat
BenchmarkUnmarshalAny/config_nested
BenchmarkUnmarshalAny/logbatch_array
BenchmarkEncoderStream/logbatch_array
BenchmarkDecoderStream/logbatch_array
```

Payload shapes: `status_flat` is a nine-field health response, `config_nested`
is a deployment manifest eight levels deep, `logbatch_array` is 512 structured
access log entries in one array.

### `results/02-json-v2.txt` (rc1 only)

The redaction and pointer benchmarks live in the parent `go 1.27` module and
cannot run under 1.26, because `jsontext` does not exist there. They are not a
cross-version comparison: they compare two ways of writing the same thing on one
toolchain.

```
BenchmarkRedact/jsontext_stream/64_items
BenchmarkRedact/jsontext_stream/512_items
BenchmarkRedact/map_round_trip/64_items
BenchmarkRedact/map_round_trip/512_items
BenchmarkRedactToDiscard/jsontext_stream/512_items
BenchmarkPointerAppendToken
BenchmarkAppendPointerToken
```

## Deterministic measurements recorded in Phase A

`allocs/op` is contention-immune, so these are safe to quote. All from
`go1.27rc1` at `-benchtime=200x -count=1`.

| Benchmark | allocs/op | B/op |
|---|---|---|
| `BenchmarkRedact/jsontext_stream/64_items` | 100 | 30752 |
| `BenchmarkRedact/jsontext_stream/512_items` | 100 | 108576 |
| `BenchmarkRedact/map_round_trip/64_items` | 1305 | 53058 |
| `BenchmarkRedact/map_round_trip/512_items` | 9394 | 427395 |
| `BenchmarkRedactToDiscard/jsontext_stream/512_items` | 98 | 18440 |
| `BenchmarkPointerAppendToken` | 1 | 32 |
| `BenchmarkAppendPointerToken` | 0 | 0 |

The claim the post can make from this, scoped: **on the payment webhook in
`payload.go`, the streaming redactor's allocation count is flat at 100 per
document across a 64-item and a 512-item payload, while the `map[string]any`
round trip goes from 1305 to 9394.** Not "streaming is faster". Timings come
from Phase B.

### Cross-version allocs, indicative only

Also from `-benchtime=200x`, `compare/` under both toolchains. Flagged as
indicative because `allocs/op` in the two `*Stream` benchmarks moves with
`-benchtime` (buffer reuse amortises differently at 1x and 200x), so Phase B
must re-record these at whatever benchtime `make bench-json` settles on rather
than copying them from here.

| Benchmark | 1.26.5 | rc1 |
|---|---|---|
| `Marshal/status_flat` | 1 | 2 |
| `Marshal/config_nested` | 15 | 12 |
| `Marshal/logbatch_array` | 1 | 2 |
| `UnmarshalStruct/status_flat` | 10 | 1 |
| `UnmarshalStruct/config_nested` | 133 | 60 |
| `UnmarshalStruct/logbatch_array` | 3604 | 2213 |
| `UnmarshalAny/status_flat` | 33 | 27 |
| `UnmarshalAny/config_nested` | 437 | 516 |
| `UnmarshalAny/logbatch_array` | 17944 | 17128 |
| `EncoderStream/logbatch_array` | 8 | 16 |
| `DecoderStream/logbatch_array` | 28797 | 17738 |

Two cells go the wrong way for the new engine: `UnmarshalAny/config_nested`
(437 to 516) and `EncoderStream/logbatch_array` (8 to 16). The post must not
present the allocation story as uniformly better. It is not.

## Discrepancies and surprises

Numbered so the post can cite them.

### D1. `jsontext.WithByteLimit` and `jsontext.WithDepthLimit` do not exist in rc1

Both are fully written and documented in
`$GOROOT/src/encoding/json/jsontext/options.go`, and both sit inside a `/* ... */`
comment block spanning lines 272 to 304. They are not exported. Any write-up
that lists them as available resource limits for `go1.27rc1` is wrong.

```
./main.go:48:44: undefined: jsontext.WithByteLimit
./main.go:52:44: undefined: jsontext.WithDepthLimit
```

`jsontext` still enforces a default depth limit of 10000. There is no exported
way to change it in rc1.

### D2. `*jsonv2.SemanticError` error text is deliberately non-deterministic

`src/encoding/json/v2/errors.go:324` builds the modal verb once per process by
ranging over a two-element map literal and taking whichever key comes out first,
riding on Go's randomised map iteration. The source comment calls it
Hyrum-proofing.

```go
var errorModalVerb = sync.OnceValue(func() string {
	for phrase := range map[string]struct{}{"cannot": {}, "unable to": {}} {
		return phrase // use whichever phrase we get in the first iteration
	}
	return ""
})
```

So the same error renders as either of these, and which one a given process gets
is decided at first use:

```
json: cannot unmarshal JSON string into Go jsonv2demo.AuthRequest: unknown object member name "escalate"
json: unable to unmarshal JSON string into Go jsonv2demo.AuthRequest: unknown object member name "escalate"
```

I ran one binary 200 times: 181 "cannot", 19 "unable to". The split is not even,
which makes this worse rather than better, because a test asserting the text
will pass locally and fail in CI about one run in ten.

Consequence for anyone upgrading: **never assert the exact string of a
`*jsonv2.SemanticError`.** Use `errors.Is` against `jsonv2.ErrUnknownName` and
friends. `TestSemanticErrorTextIsDeliberatelyUnstable` demonstrates both the
trap and the remedy.

`*jsontext.SyntacticError` messages are not randomised, so those are asserted
exactly in `semantics_test.go` and `options_test.go`.

### D3. v1 marshal output for invalid UTF-8 changed bytes between 1.26.5 and rc1

Both releases substitute U+FFFD. `go1.26.5` writes the six-character JSON escape
`\ufffd`. `go1.27rc1` writes the three raw UTF-8 bytes `ef bf bd`. The documents
are semantically identical and decode to the same Go string, so nothing breaks
except golden-file comparisons of marshal output.

`GOEXPERIMENT=nojsonv2` restores the 1.26 form under rc1, which is what makes
this attributable to the engine rather than to anything else in the release.
`testdata/nojsonv2/engine` prints all three.

This is the only byte-level change I found in v1 output. I did not fuzz for
others, so the post should say "the one I found", not "the only one".

### D4. `GOEXPERIMENT=nojsonv2` removes `jsontext` as well as `v2`

The error names both packages, not just `encoding/json/v2`:

```
package importv2
	imports encoding/json/jsontext: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/jsontext
package importv2
	imports encoding/json/v2: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/v2
```

Also worth recording: rc1 folds the experiment into `runtime.Version()`, which
prints `go1.27rc1-X:nojsonv2`. That is a cleaner way to detect it from inside a
running program than reading the environment.

### D5. `DefaultOptionsV1` flattens strict errors past recognition

Turning the two text dials off inside a `DefaultOptionsV1` base rejects the
input, as intended, but `ReportErrorsWithLegacySemantics` (which
`DefaultOptionsV1` implies) rewrites the error:

| Option set | text | Go type | `errors.Is(err, jsontext.ErrDuplicateName)` |
|---|---|---|---|
| `V2Defaults()` | `jsontext: duplicate object member name "subject"` | `*jsontext.SyntacticError` | true |
| `V1SemanticsStrictText()` | `duplicate object member name` | `*json.SyntaxError` | false |

The pointer, the offset, the member name and the sentinel are all gone. This is
the trap in the otherwise obvious migration path of "keep v1 semantics, turn on
the two security dials". `TestV1ErrorSemanticsFlattenStrictErrors` pins it.

### D6. v2 does not reject case-mismatched member names

It ignores them. `{"SUBJECT":"alice","Action":"read","resource":"/v1/invoices"}`
decodes under `V2Defaults()` with no error and with `Subject` and `Action` left
empty. Case sensitivity in v2 is a matching rule, not a validation rule. It only
becomes an error once `RejectUnknownMembers(true)` is also set.

The migration risk is real and it is the opposite of the one people expect: v1
folding the case meant the fields were populated, and v2 silently leaves them
zero.

### D7. v2 partially populates the destination before failing

`V2Defaults()` on the duplicate-name input returns an error **and** leaves
`Subject: "alice", Action: "read"` in the destination struct, because it fails
at the duplicate rather than before starting. On the invalid-UTF-8 input the
struct is left zero, because the bad byte is in the first member.

Callers must not read a destination after an error. Obvious in principle, easy
to get wrong when the error path logs the struct.

### D8. Error offsets differ from those in the shared brief

The brief records `jsontext: invalid UTF-8 after offset 1` from an earlier
probe. The messages this directory produces carry a JSON pointer as well, and
the offsets are relative to the whole document:

```
jsontext: invalid UTF-8 within "/subject" after offset 15   (decoding)
jsontext: invalid UTF-8 within "/subject" after offset 11   (encoding)
```

Not a contradiction, a different input. Recorded so the post quotes the
offsets that match the inputs in `semantics.go` rather than the brief's.

## Nothing contradicts the shared brief's verified findings

Finding 2 held everywhere I looked. Under rc1, `encoding/json` accepts duplicate
object names with the last winning, replaces invalid UTF-8 with U+FFFD, and
folds field name case. Confirmed by `TestV1KeepsV1Semantics`, by
`cmd/jsonsemantics`, and by `testdata/nojsonv2/engine` on all three
configurations.

Finding 3 held: `compare/` is a `go 1.26` module and rc1 still compiles it
against the v2 engine, which is what makes the cross-version benchmark valid.
The `UnmarshalStruct/status_flat` allocation count dropping from 10 to 1 is the
evidence.

## What the post must NOT claim

- **Not** that Go 1.27 makes `encoding/json` strict. It does not. The v1 shims
  restore every v1 semantic. This is the story, not an aside.
- **Not** that `encoding/json/v2` rejects case-mismatched names. See D6.
- **Not** that the allocation profile improved everywhere. Two of eleven
  cross-version cells got worse. See the indicative table above.
- **Not** any ns/op figure sourced from this file. Every timing in Phase A was
  taken with six benchmark processes competing for 14 cores. Timings come from
  `results/` after the Phase B run.
- **Not** that `jsontext.WithByteLimit` or `WithDepthLimit` are available. See
  D1.
- **Not** that `GOEXPERIMENT=nojsonv2` is a runtime switch or a supported
  migration path. It is a build-time experiment that deletes two packages, and
  the release notes describe it as a temporary escape hatch.
- **Not** that the U+FFFD escaping change is the only byte-level difference in
  v1 output. It is the only one I found. See D3.
- The streaming redactor's allocation figures must be scoped to the payload:
  "flat at 100 allocations per document across a 64-item and a 512-item payment
  webhook", not "constant memory".

## Requests against shared files

None. I did not touch `README.md`, `Makefile`, the root `go.mod`,
`ENVIRONMENT.md` or `internal/`. The root `Makefile`'s `bench-json` target
already expects `02-json-v2/compare/` and that is where the cross-version
benchmarks are.

## Verification at the time of writing

```
GOTOOLCHAIN=local go1.27rc1 test ./02-json-v2/...   ok
GOTOOLCHAIN=local go1.27rc1 vet  ./02-json-v2/...   clean
cd 02-json-v2/compare && GOTOOLCHAIN=local go1.26.5  test -run='^$' -bench=. -benchtime=1x -count=1 ./...   PASS
cd 02-json-v2/compare && GOTOOLCHAIN=local go1.27rc1 test -run='^$' -bench=. -benchtime=1x -count=1 ./...   PASS
```
