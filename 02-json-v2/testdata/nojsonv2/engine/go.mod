// A module pinned to `go 1.26` so all three commands in ../README.md compile
// the same source: go1.26.5, go1.27rc1, and go1.27rc1 with GOEXPERIMENT=nojsonv2.
//
// It lives under testdata so the go tool never picks it up from ./... in the
// parent module, and it carries its own go.mod so it is a separate module even
// if something does reach it.
module engine

go 1.26
