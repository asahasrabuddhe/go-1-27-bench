module github.com/asahasrabuddhe/go-1-27-bench/07-testing-toolchain/modtidy/sample

go 1.27

require golang.org/x/text v0.33.0

require (
	golang.org/x/sync v0.19.0
)

// Stale: nothing in this module imports x/crypto any more, but the
// requirement was never removed by hand. go mod tidy should drop it.
require golang.org/x/crypto v0.47.0 // indirect
