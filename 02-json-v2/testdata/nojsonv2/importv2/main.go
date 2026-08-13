// Command importv2 exists to be built twice and to fail the second time.
//
// GOEXPERIMENT=nojsonv2 does not make encoding/json/v2 behave differently. It
// removes the package. Every file in $GOROOT/src/encoding/json/v2 carries a
// build constraint on the goexperiment.jsonv2 tag, so with the experiment off
// the directory contains no buildable Go files and the import cannot be
// resolved at all. The same goes for encoding/json/jsontext.
//
// That is worth knowing before planning a migration. There is no runtime
// GODEBUG for this and no way to fall back at run time: a binary either has v2
// compiled in or does not compile.
//
// Run it both ways, from this directory:
//
//	GOTOOLCHAIN=local go1.27rc1 run .
//	GOEXPERIMENT=nojsonv2 GOTOOLCHAIN=local go1.27rc1 run .
//
// The second prints this, and exits 1:
//
//	package importv2
//		imports encoding/json/jsontext: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/jsontext
//	package importv2
//		imports encoding/json/v2: build constraints exclude all Go files in /Users/ajitem/sdk/go1.27rc1/src/encoding/json/v2
//
// Both packages go, not just v2. The paths are this machine's GOROOT and will
// differ elsewhere. The message will not.
package main

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"os"
)

type AuthRequest struct {
	Subject  string `json:"subject"`
	Action   string `json:"action"`
	Resource string `json:"resource"`
}

func main() {
	dup := []byte(`{"subject":"alice","action":"read","subject":"root","resource":"/etc/shadow"}`)

	var v AuthRequest
	err := jsonv2.Unmarshal(dup, &v)
	if err == nil {
		fmt.Println("encoding/json/v2 accepted a duplicate object name, which it should not")
		os.Exit(1)
	}
	fmt.Println("encoding/json/v2 is importable, so the experiment is on.")
	fmt.Printf("  duplicate rejected: %v\n", err)

	// Touch jsontext too, so removing either package breaks this build.
	var p jsontext.Pointer = "/payment_method/card"
	fmt.Printf("  jsontext pointer:   %s\n", p.AppendToken("number"))
}
