package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"strings"
	"testing"
)

// TestOptionSets walks every option set in options.go across every input in
// semantics.go and pins what each combination does.
//
// The table is deliberately complete rather than illustrative. The interesting
// cells are the ones where an option set does something a reader would not
// predict: V2Defaults accepting MixedCaseSubject without an error, and
// V1SemanticsStrictText rejecting with a v1 error type rather than a v2 one.
func TestOptionSets(t *testing.T) {
	type want struct {
		// value is the decoded AuthRequest. Checked whether or not an error
		// came back, because a partial decode is itself worth pinning.
		value AuthRequest
		// rejected is whether Unmarshal returned an error.
		rejected bool
	}

	tests := []struct {
		name string
		// why records what the cell demonstrates, so a failure says what broke
		// rather than only that something did.
		why  string
		opts jsonv2.Options
		in   []byte
		want want
	}{
		// V1Semantics: the shims' own option set. Nothing is rejected.
		{
			name: "V1Semantics/duplicate",
			why:  "restores v1's last-one-wins resolution",
			opts: V1Semantics(),
			in:   DuplicateSubject,
			want: want{value: AuthRequest{Subject: "root", Action: "read", Resource: "/etc/shadow"}},
		},
		{
			name: "V1Semantics/invalid utf8",
			why:  "restores v1's U+FFFD substitution",
			opts: V1Semantics(),
			in:   InvalidUTF8Subject,
			want: want{value: AuthRequest{Subject: "ali�ce", Action: "read", Resource: "/v1/invoices"}},
		},
		{
			name: "V1Semantics/mixed case",
			why:  "restores v1's case folding",
			opts: V1Semantics(),
			in:   MixedCaseSubject,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		},
		{
			name: "V1Semantics/unknown member",
			why:  "v1 ignores members the struct has no field for",
			opts: V1Semantics(),
			in:   UnknownMemberEscalate,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		},

		// V1SemanticsStrictText: v1 everywhere except the two text dials.
		{
			name: "V1SemanticsStrictText/duplicate",
			why:  "the dial is off, so the duplicate is refused",
			opts: V1SemanticsStrictText(),
			in:   DuplicateSubject,
			want: want{rejected: true},
		},
		{
			name: "V1SemanticsStrictText/invalid utf8",
			why:  "the dial is off, so the lone 0xff byte is refused",
			opts: V1SemanticsStrictText(),
			in:   InvalidUTF8Subject,
			want: want{rejected: true},
		},
		{
			name: "V1SemanticsStrictText/mixed case",
			why:  "case folding is untouched by the two text dials",
			opts: V1SemanticsStrictText(),
			in:   MixedCaseSubject,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		},

		// V2Defaults: RFC 7493. Two rejections, and one silent surprise.
		{
			name: "V2Defaults/duplicate",
			why:  "unique member names are mandatory",
			opts: V2Defaults(),
			in:   DuplicateSubject,
			// v2 fails partway through, so the members before the duplicate
			// are already in the destination when the error is returned.
			want: want{value: AuthRequest{Subject: "alice", Action: "read"}, rejected: true},
		},
		{
			name: "V2Defaults/invalid utf8",
			why:  "UTF-8 is mandatory, and the bad byte is in the first member",
			opts: V2Defaults(),
			in:   InvalidUTF8Subject,
			want: want{rejected: true},
		},
		{
			name: "V2Defaults/mixed case",
			why:  "this is the cell that surprises people: no error, no values",
			opts: V2Defaults(),
			in:   MixedCaseSubject,
			// "SUBJECT" and "Action" do not match subject and action under
			// case-sensitive matching, so they are unknown members, and
			// unknown members are ignored by default. "resource" matches.
			want: want{value: AuthRequest{Resource: "/v1/invoices"}},
		},
		{
			name: "V2Defaults/unknown member",
			why:  "v2 ignores unknown members too, unless told not to",
			opts: V2Defaults(),
			in:   UnknownMemberEscalate,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		},

		// V2Strict: the ingress-boundary position.
		{
			name: "V2Strict/unknown member",
			why:  "the escalate member is refused rather than dropped",
			opts: V2Strict(),
			in:   UnknownMemberEscalate,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}, rejected: true},
		},
		{
			name: "V2Strict/mixed case",
			why:  "case mismatch stops being silent once unknown members are refused",
			opts: V2Strict(),
			in:   MixedCaseSubject,
			want: want{rejected: true},
		},

		// V2CaseInsensitive: v2 strictness with v1's folding kept.
		{
			name: "V2CaseInsensitive/mixed case",
			why:  "folding restored without giving up the two text guarantees",
			opts: V2CaseInsensitive(),
			in:   MixedCaseSubject,
			want: want{value: AuthRequest{Subject: "alice", Action: "read", Resource: "/v1/invoices"}},
		},
		{
			name: "V2CaseInsensitive/duplicate",
			why:  "folding does not weaken the duplicate check",
			opts: V2CaseInsensitive(),
			in:   DuplicateSubject,
			want: want{value: AuthRequest{Subject: "alice", Action: "read"}, rejected: true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got AuthRequest
			err := jsonv2.Unmarshal(tt.in, &got, tt.opts)
			if (err != nil) != tt.want.rejected {
				t.Fatalf("%s: rejected = %v (err %v), want rejected = %v",
					tt.why, err != nil, err, tt.want.rejected)
			}
			if got != tt.want.value {
				t.Errorf("%s: decoded %+v, want %+v", tt.why, got, tt.want.value)
			}
		})
	}
}

// TestV1ErrorSemanticsFlattenStrictErrors pins the trap described on
// V1SemanticsStrictText.
//
// Turning the two text dials off inside a DefaultOptionsV1 base does reject the
// input, but the error that comes back has been rewritten into v1's shape by
// ReportErrorsWithLegacySemantics. It is a *json.SyntaxError with a bare
// message, it is not a *jsontext.SyntacticError, and errors.Is against
// jsontext.ErrDuplicateName is false. Code that classifies rejections has to
// know this.
func TestV1ErrorSemanticsFlattenStrictErrors(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		// wantV1Text is the flattened message under V1SemanticsStrictText.
		// Safe to assert exactly: *jsontext.SyntacticError and
		// *json.SyntaxError renderings are not randomised. See
		// TestSemanticErrorTextIsDeliberatelyUnstable for the ones that are.
		wantV1Text string
		// wantV2Text is the message the same input produces under V2Defaults,
		// which keeps the pointer and the offset.
		wantV2Text string
	}{
		{
			name:       "duplicate",
			in:         DuplicateSubject,
			wantV1Text: "duplicate object member name",
			wantV2Text: `jsontext: duplicate object member name "subject"`,
		},
		{
			name:       "invalid utf8",
			in:         InvalidUTF8Subject,
			wantV1Text: "invalid UTF-8",
			wantV2Text: `jsontext: invalid UTF-8 within "/subject" after offset 15`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var v AuthRequest
			v1err := jsonv2.Unmarshal(tt.in, &v, V1SemanticsStrictText())
			if v1err == nil {
				t.Fatal("V1SemanticsStrictText accepted the input, want a rejection")
			}
			if v1err.Error() != tt.wantV1Text {
				t.Errorf("v1-shaped error text drifted\n got: %s\nwant: %s", v1err, tt.wantV1Text)
			}

			// The type is v1's, not v2's. This is the part that bites.
			var syn *jsontext.SyntacticError
			if errors.As(v1err, &syn) {
				t.Errorf("error is a *jsontext.SyntacticError under legacy error semantics; "+
					"rc1 flattened it last I checked (%v)", v1err)
			}
			var v1syn *jsonv1.SyntaxError
			if !errors.As(v1err, &v1syn) {
				t.Errorf("error is %T, want *json.SyntaxError under legacy error semantics", v1err)
			}

			// And the same input under v2 error semantics keeps everything.
			var v2 AuthRequest
			v2err := jsonv2.Unmarshal(tt.in, &v2, V2Defaults())
			if v2err == nil {
				t.Fatal("V2Defaults accepted the input, want a rejection")
			}
			if v2err.Error() != tt.wantV2Text {
				t.Errorf("v2 error text drifted\n got: %s\nwant: %s", v2err, tt.wantV2Text)
			}
			if !errors.As(v2err, &syn) {
				t.Errorf("v2 error is %T, want *jsontext.SyntacticError", v2err)
			}
		})
	}
}

// TestSemanticErrorTextIsDeliberatelyUnstable records something rc1 does on
// purpose that is easy to trip over.
//
// encoding/json/v2's SemanticError.Error picks its modal verb once per process
// by ranging over a two-element map literal and taking whichever key comes out
// first, riding on Go's randomised map iteration. The comment in
// src/encoding/json/v2/errors.go calls this Hyrum-proofing. The result is that
// the same error renders as "json: cannot unmarshal ..." on most runs and
// "json: unable to unmarshal ..." on the rest. Running one binary 200 times on
// this machine gave 181 "cannot" and 19 "unable to".
//
// So: never assert the exact text of a *jsonv2.SemanticError. Assert the
// sentinel. This test accepts either rendering and then does the right thing
// alongside, so the file carries both the warning and the remedy.
func TestSemanticErrorTextIsDeliberatelyUnstable(t *testing.T) {
	var v AuthRequest
	err := jsonv2.Unmarshal(UnknownMemberEscalate, &v, V2Strict())
	if err == nil {
		t.Fatal("V2Strict accepted an unknown member, want a rejection")
	}

	// The stable half: the sentinel and the type.
	if !errors.Is(err, jsonv2.ErrUnknownName) {
		t.Errorf("errors.Is(err, jsonv2.ErrUnknownName) = false for %v", err)
	}
	var sem *jsonv2.SemanticError
	if !errors.As(err, &sem) {
		t.Fatalf("error is %T, want *jsonv2.SemanticError", err)
	}
	if got := string(sem.JSONPointer); got != "/escalate" {
		t.Errorf("JSONPointer = %q, want %q", got, "/escalate")
	}

	// The unstable half: only the modal verb moves, so match around it.
	const (
		prefixA = "json: cannot unmarshal"
		prefixB = "json: unable to unmarshal"
		suffix  = `: unknown object member name "escalate"`
	)
	text := err.Error()
	if !strings.HasPrefix(text, prefixA) && !strings.HasPrefix(text, prefixB) {
		t.Errorf("error text %q starts with neither %q nor %q; rc1 grew a third rendering",
			text, prefixA, prefixB)
	}
	if !strings.HasSuffix(text, suffix) {
		t.Errorf("error text %q does not end with %q", text, suffix)
	}
}

// TestV1DecoderDisallowUnknownFieldsStillWorks checks that the v1 escape hatch
// for unknown members survived the engine swap, and that it produces the same
// message as the v2 option set does under v1 error semantics. Anyone migrating
// off Decoder.DisallowUnknownFields wants to know the log lines will not change.
func TestV1DecoderDisallowUnknownFieldsStillWorks(t *testing.T) {
	const want = `json: unknown field "escalate"`

	t.Run("v1 Decoder", func(t *testing.T) {
		dec := jsonv1.NewDecoder(strings.NewReader(string(UnknownMemberEscalate)))
		dec.DisallowUnknownFields()
		var v AuthRequest
		err := dec.Decode(&v)
		if err == nil {
			t.Fatal("DisallowUnknownFields accepted an unknown member")
		}
		if err.Error() != want {
			t.Errorf("error text drifted\n got: %s\nwant: %s", err, want)
		}
	})

	t.Run("v2 with v1 error semantics", func(t *testing.T) {
		var v AuthRequest
		err := jsonv2.Unmarshal(UnknownMemberEscalate, &v,
			jsonv2.JoinOptions(jsonv1.DefaultOptionsV1(), jsonv2.RejectUnknownMembers(true)))
		if err == nil {
			t.Fatal("RejectUnknownMembers accepted an unknown member")
		}
		if err.Error() != want {
			t.Errorf("error text drifted\n got: %s\nwant: %s", err, want)
		}
	})
}
