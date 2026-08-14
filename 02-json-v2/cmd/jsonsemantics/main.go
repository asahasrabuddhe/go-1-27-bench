// Command jsonsemantics prints what go1.27rc1's two JSON APIs do with the same
// three inputs.
//
// It exists because the claim it settles is easy to state and easy to get
// wrong. Go 1.27 replaced the engine under encoding/json with encoding/json/v2.
// It did not make encoding/json strict. Running this on rc1 shows the v1 column
// accepting every input and the v2 column refusing two of them, which is the
// whole story in one screen.
//
// Run it:
//
//	GOTOOLCHAIN=local go1.27rc1 run ./02-json-v2/cmd/jsonsemantics
//
// The output is quoted verbatim in ../../README.md. If the two ever disagree,
// the README is stale and this program is right.
package main

import (
	"fmt"
	"os"
	"strings"

	demo "github.com/asahasrabuddhe/go-1-27-bench/02-json-v2"
)

func main() {
	inputs := []struct {
		name  string
		what  string
		input []byte
	}{
		{
			name:  "duplicate object name",
			what:  `the member "subject" appears twice`,
			input: demo.DuplicateSubject,
		},
		{
			name:  "invalid UTF-8",
			what:  `the subject carries a lone 0xff byte`,
			input: demo.InvalidUTF8Subject,
		},
		{
			name:  "case-mismatched names",
			what:  `the document spells "subject" as "SUBJECT"`,
			input: demo.MixedCaseSubject,
		},
	}

	fmt.Println("go1.27rc1: encoding/json against encoding/json/v2, same inputs")
	fmt.Println(strings.Repeat("=", 62))

	for _, in := range inputs {
		fmt.Printf("\n%s\n  %s\n  input: %s\n\n", in.name, in.what, printable(in.input))
		v1, v2 := demo.Contrast(in.input)
		for _, out := range []demo.Outcome{v1, v2} {
			fmt.Printf("  %-20s %s\n", out.API, out.Decision)
			if out.Err != nil {
				fmt.Printf("  %-20s %s\n", "", out.Err)
			} else {
				fmt.Printf("  %-20s subject=%q action=%q resource=%q\n",
					"", out.Value.Subject, out.Value.Action, out.Value.Resource)
			}
		}
	}

	fmt.Printf("\n%s\n", strings.Repeat("-", 62))
	fmt.Println("encoding/json accepted every input above. That is not a bug in rc1:")
	fmt.Println("the v1 shims apply json.DefaultOptionsV1() to every call, which")
	fmt.Println("restores every v1 semantic on top of the v2 engine. Strictness is")
	fmt.Println("opt-in, and the way to opt in is to import encoding/json/v2.")

	// Encoding is the other half. v1 corrupts invalid UTF-8 on the way out and
	// says nothing; v2 refuses to write it.
	fmt.Printf("\n%s\n", strings.Repeat("-", 62))
	fmt.Println("marshalling a Go string that is not valid UTF-8:")
	bad := demo.AuthRequest{Subject: "ali\xffce", Action: "read", Resource: "/v1/invoices"}
	if out, err := demo.EncodeWithV1(bad); err != nil {
		fmt.Printf("  encoding/json      unexpected error: %v\n", err)
		os.Exit(1)
	} else {
		fmt.Printf("  encoding/json      wrote %s\n", out)
		fmt.Printf("  %-18s (the 0xff byte became U+FFFD, silently)\n", "")
	}
	if _, err := demo.EncodeWithV2(bad); err == nil {
		fmt.Println("  encoding/json/v2   wrote it too, which contradicts the docs")
		os.Exit(1)
	} else {
		fmt.Printf("  encoding/json/v2   refused: %s\n", err)
	}
}

// printable renders a document with its non-UTF-8 bytes escaped, so the terminal
// shows what the bytes are rather than substituting U+FFFD itself and hiding the
// very thing the program is about.
func printable(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c < 0x20 || c >= 0x7f {
			fmt.Fprintf(&sb, `\x%02x`, c)
			continue
		}
		sb.WriteByte(c)
	}
	return sb.String()
}
