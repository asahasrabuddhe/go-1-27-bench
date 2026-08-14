// This is a nested module, deliberately pinned to `go 1.26` rather than the
// repository's `go 1.27`, so that go1.26.5 and go1.27rc1 compile byte-identical
// source. Nothing in here may import encoding/json/v2 or encoding/json/jsontext:
// those packages do not exist in 1.26 and would break the baseline side of the
// comparison.
//
// Because internal/godebugs in rc1 carries no `Changed:` entry for json, a
// `go 1.26` module compiled by rc1 still gets the v2 engine behind the v1 API.
// That is what makes this cross-version benchmark measure the engine swap
// rather than a language-version gate.
module github.com/asahasrabuddhe/go-1-27-bench/02-json-v2/compare

go 1.26
