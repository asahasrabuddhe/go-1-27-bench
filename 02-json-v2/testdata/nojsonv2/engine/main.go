// Command engine reports which JSON engine is compiled in behind
// encoding/json, using only the v1 API, so that go1.26.5 and go1.27rc1 both
// build it.
//
// There is no supported way to ask the standard library which engine it is
// using. There is a byte-level tell, and it is the one discrepancy I found
// between the two releases for v1 output: marshalling a Go string that is not
// valid UTF-8. Both releases substitute U+FFFD. go1.26.5 writes it as the
// six-character JSON escape \ufffd. go1.27rc1 writes the three raw UTF-8
// bytes.
// Setting GOEXPERIMENT=nojsonv2 puts rc1 back on the old engine and the escape
// comes back, which is what makes this a test of the engine rather than of the
// release.
//
// Run all three, from this directory:
//
//	GOTOOLCHAIN=local go1.26.5 run .
//	GOTOOLCHAIN=local go1.27rc1 run .
//	GOEXPERIMENT=nojsonv2 GOTOOLCHAIN=local go1.27rc1 run .
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
)

// AuthRequest matches the type in the parent package, so the output of this
// command and of cmd/jsonsemantics line up.
type AuthRequest struct {
	Subject  string `json:"subject"`
	Action   string `json:"action"`
	Resource string `json:"resource"`
}

func main() {
	bad := AuthRequest{Subject: "ali\xffce", Action: "read", Resource: "/v1/invoices"}
	out, err := json.Marshal(bad)
	if err != nil {
		fmt.Printf("%s: encoding/json refused invalid UTF-8: %v\n", runtime.Version(), err)
		fmt.Println("neither engine did that when I wrote this. Something changed.")
		os.Exit(1)
	}

	const (
		// The literal six characters \ufffd, as go1.26.5 writes them.
		escaped = "{\"subject\":\"ali\\ufffdce\",\"action\":\"read\",\"resource\":\"/v1/invoices\"}"
		// The three raw UTF-8 bytes of U+FFFD, as go1.27rc1 writes them.
		raw = "{\"subject\":\"ali\ufffdce\",\"action\":\"read\",\"resource\":\"/v1/invoices\"}"
	)

	fmt.Printf("toolchain:   %s\n", runtime.Version())
	fmt.Printf("GOEXPERIMENT %s\n", experimentNote())
	fmt.Printf("marshalled:  %s\n", out)
	switch string(out) {
	case escaped:
		fmt.Println("engine:      v1 (U+FFFD written as the six-character escape)")
	case raw:
		fmt.Println("engine:      v2 (U+FFFD written as three raw UTF-8 bytes)")
	default:
		fmt.Println("engine:      unrecognised output, neither known form")
		os.Exit(1)
	}

	// The second half of the contrast: v1 still accepts what v2 rejects,
	// whichever engine is underneath. This is the part that does not change.
	var v AuthRequest
	dup := []byte(`{"subject":"alice","action":"read","subject":"root","resource":"/etc/shadow"}`)
	if err := json.Unmarshal(dup, &v); err != nil {
		fmt.Printf("duplicates:  rejected (%v)\n", err)
		os.Exit(1)
	}
	fmt.Printf("duplicates:  accepted, subject=%q\n", v.Subject)
}

// experimentNote reports what the environment asked for. There is no API for
// the resolved experiment set, so this reads the request. rc1 also folds any
// non-default experiment into runtime.Version, which prints as
// "go1.27rc1-X:nojsonv2" and is the more trustworthy of the two lines.
func experimentNote() string {
	if v, ok := os.LookupEnv("GOEXPERIMENT"); ok && v != "" {
		return "requested: " + v
	}
	return "not set"
}
