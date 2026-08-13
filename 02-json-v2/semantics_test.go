package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"testing"
)

// TestV1KeepsV1Semantics is the most important test in this directory.
//
// go1.27rc1 reimplements encoding/json on top of encoding/json/v2. The obvious
// worry, and the thing several summaries of the release got wrong, is that this
// makes encoding/json strict. It does not. The v1 shims apply
// json.DefaultOptionsV1() to every call, so every ambiguity v1 used to resolve
// silently, it still resolves silently.
//
// If this test ever fails, the post built on it is wrong and must be corrected
// rather than the test relaxed.
func TestV1KeepsV1Semantics(t *testing.T) {
	tests := []struct {
		name string
		// what the input is and why anyone would care
		why   string
		input []byte
		// want is the value v1 must decode. No error is expected in any case.
		want AuthRequest
	}{
		{
			name:  "duplicate object name",
			why:   "two services can disagree about which subject the request names",
			input: DuplicateSubject,
			// Last one wins: v1 overwrites the field as it walks the object.
			want: AuthRequest{Subject: "root", Action: "read", Resource: "/etc/shadow"},
		},
		{
			name:  "invalid UTF-8 in a string",
			why:   "the replacement character silently changes the subject's identity",
			input: InvalidUTF8Subject,
			// The 0xff byte becomes U+FFFD, so the decoded subject is not the
			// subject the sender wrote.
			want: AuthRequest{Subject: "ali�ce", Action: "read", Resource: "/v1/invoices"},
		},
		{
			name:  "case-insensitive name match",
			why:   "v1 folds names, so SUBJECT and subject land in the same field",
			input: MixedCaseSubject,
			want:  AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecodeWithV1(tt.input)
			if got.Err != nil {
				t.Fatalf("encoding/json rejected %s (%s): %v\n"+
					"this contradicts the finding that rc1 preserves v1 semantics",
					tt.name, tt.why, got.Err)
			}
			if got.Value != tt.want {
				t.Errorf("decoded %+v, want %+v", got.Value, tt.want)
			}
			if got.Decision != Accepted {
				t.Errorf("Decision = %v, want Accepted", got.Decision)
			}
		})
	}
}

// TestV2RejectsAmbiguousInput is the contrast: the same inputs through
// encoding/json/v2, which refuses them.
func TestV2RejectsAmbiguousInput(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		// wantErr is the exact error string v2 produces. Exact rather than a
		// substring, because the README quotes these and a silent change to the
		// wording should break the build rather than the documentation.
		wantErr string
		// sentinel is the error the result must match with errors.Is, which is
		// what calling code should test rather than the string.
		sentinel error
	}{
		{
			name:     "duplicate object name",
			input:    DuplicateSubject,
			wantErr:  `jsontext: duplicate object member name "subject"`,
			sentinel: jsontext.ErrDuplicateName,
		},
		{
			name:  "invalid UTF-8 in a string",
			input: InvalidUTF8Subject,
			// The pointer in the message names the member the bad byte sat in,
			// which is more than the v1 implementation ever told anyone.
			wantErr: `jsontext: invalid UTF-8 within "/subject" after offset 15`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecodeWithV2(tt.input)
			if got.Err == nil {
				t.Fatalf("encoding/json/v2 accepted %s and decoded %+v, want an error",
					tt.name, got.Value)
			}
			if got.Decision != Rejected {
				t.Errorf("Decision = %v, want Rejected", got.Decision)
			}
			if got.Err.Error() != tt.wantErr {
				t.Errorf("error text drifted\n got: %s\nwant: %s", got.Err, tt.wantErr)
			}
			if tt.sentinel != nil && !errors.Is(got.Err, tt.sentinel) {
				t.Errorf("errors.Is(err, %v) = false, want true", tt.sentinel)
			}
			// Whatever the sentinel, every one of these is a syntactic problem
			// and so reports as *jsontext.SyntacticError.
			var syn *jsontext.SyntacticError
			if !errors.As(got.Err, &syn) {
				t.Errorf("error is %T, want *jsontext.SyntacticError", got.Err)
			}
		})
	}
}

// TestV2RejectsInvalidUTF8OnEncode covers the write side. v1 will happily emit
// a Go string containing invalid UTF-8, substituting U+FFFD as it goes. v2
// refuses and returns an error with the offending member's pointer.
func TestV2RejectsInvalidUTF8OnEncode(t *testing.T) {
	// A subject read from a database column that is not valid UTF-8. Real, and
	// the reason this case matters more than it looks.
	bad := AuthRequest{Subject: "ali\xffce", Action: "read", Resource: "/v1/invoices"}

	t.Run("v1 substitutes", func(t *testing.T) {
		out, err := EncodeWithV1(bad)
		if err != nil {
			t.Fatalf("encoding/json refused to encode invalid UTF-8: %v", err)
		}
		// The encoded document is valid JSON and round trips, but the subject
		// it carries is not the subject that went in.
		var back AuthRequest
		if err := jsonv1.Unmarshal(out, &back); err != nil {
			t.Fatalf("re-decoding v1 output: %v", err)
		}
		if back.Subject != "ali�ce" {
			t.Errorf("round tripped subject = %q, want %q", back.Subject, "ali�ce")
		}
		if back.Subject == bad.Subject {
			t.Error("round trip preserved the original bytes, expected corruption")
		}
	})

	t.Run("v2 refuses", func(t *testing.T) {
		_, err := EncodeWithV2(bad)
		if err == nil {
			t.Fatal("encoding/json/v2 encoded invalid UTF-8, want an error")
		}
		const want = `jsontext: invalid UTF-8 within "/subject" after offset 11`
		if err.Error() != want {
			t.Errorf("error text drifted\n got: %s\nwant: %s", err, want)
		}
	})
}

// TestV1OutputIsByteIdenticalForValidInput backs the claim that the engine swap
// is invisible to code handling well-formed data. Encoding a value with v1 and
// with v2 under DefaultOptionsV1 must produce the same bytes.
//
// It also guards the one case where the byte output did change between 1.26 and
// rc1: see TestReplacementCharacterEscapingDiffers below.
func TestV1OutputIsByteIdenticalForValidInput(t *testing.T) {
	tests := []struct {
		name  string
		value AuthRequest
	}{
		{"plain ascii", AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		{"html sensitive", AuthRequest{Subject: "a<b>&c", Action: "read", Resource: "/v1/a?b=1&c=2"}},
		{"non ascii", AuthRequest{Subject: "Ajitem Sahasrabuddhe", Action: "पढ़ना", Resource: "/v1/चालान"}},
		{"control characters", AuthRequest{Subject: "line\none\ttab", Action: "read", Resource: "/v1/invoices"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v1out, err := EncodeWithV1(tt.value)
			if err != nil {
				t.Fatalf("v1 encode: %v", err)
			}
			v2out, err := jsonv2.Marshal(tt.value, jsonv1.DefaultOptionsV1())
			if err != nil {
				t.Fatalf("v2 encode with v1 options: %v", err)
			}
			if string(v1out) != string(v2out) {
				t.Errorf("v1 and v2-with-v1-options disagree\nv1: %s\nv2: %s", v1out, v2out)
			}
		})
	}
}

// TestReplacementCharacterEscapingDiffers records the single byte-level output
// change I found between go1.26.5 and go1.27rc1 for the v1 API.
//
// Both releases replace an invalid UTF-8 byte with U+FFFD when marshalling,
// but they do not write the same bytes. go1.26.5 emits the six-character JSON
// escape \ufffd. go1.27rc1 emits the three raw UTF-8 bytes EF BF BD.
// The two documents are semantically identical and decode to the same string,
// but they are not the same bytes, so anything comparing marshal output against
// a golden file will notice.
//
// This test asserts the rc1 form, since that is the toolchain the module is
// built with. It exists so the difference is recorded in code rather than only
// in prose.
func TestReplacementCharacterEscapingDiffers(t *testing.T) {
	out, err := EncodeWithV1(AuthRequest{Subject: "ali\xffce", Action: "read", Resource: "/v1/invoices"})
	if err != nil {
		t.Fatalf("v1 encode: %v", err)
	}
	const (
		// Raw U+FFFD, three bytes EF BF BD. What rc1 writes.
		rc1Form = `{"subject":"ali` + "\ufffd" + `ce","action":"read","resource":"/v1/invoices"}`
		// The literal six characters \ufffd. What go1.26.5 writes. This is a
		// raw string literal, so the backslash stays a backslash.
		go126Form = `{"subject":"ali\ufffdce","action":"read","resource":"/v1/invoices"}`
	)
	switch string(out) {
	case rc1Form:
		// Expected on go1.27rc1.
	case go126Form:
		t.Errorf("got the go1.26.5 escaped form %s\n"+
			"either this ran on 1.26, or rc1 changed back", out)
	default:
		t.Errorf("unrecognised output %s", out)
	}
}
