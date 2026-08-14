// A `go 1.27` module whose only job is to fail to build under
// GOEXPERIMENT=nojsonv2. It sits under testdata so `go test ./...` in the
// parent module never sees it, and it carries its own go.mod so nothing in the
// parent's build graph depends on a package that may or may not exist.
module importv2

go 1.27
