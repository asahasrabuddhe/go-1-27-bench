// Package jsonv2demo demonstrates what encoding/json/v2 changed in go1.27rc1
// and, more usefully, what it did not.
//
// The headline is easy to get wrong. rc1 reimplements encoding/json on top of
// encoding/json/v2: the v1 package is now a set of shims that call into v2 with
// json.DefaultOptionsV1() applied. That is a change of implementation, not of
// behaviour. Existing encoding/json code keeps every v1 semantic it had,
// including the two that the v2 documentation calls out as security relevant:
// duplicate object member names are still accepted with the last one winning,
// and invalid UTF-8 is still replaced with U+FFFD instead of rejected.
//
// Strictness is opt-in, and the way to opt in is to import encoding/json/v2
// directly. This package shows both sides of that with the same inputs, so the
// difference is a property of the API chosen and not of the data.
//
// Accurate framing: v1 API, v2 engine, v1 semantics.
package jsonv2demo

import (
	jsonv1 "encoding/json"
	jsonv2 "encoding/json/v2"
)

// AuthRequest is the body an internal authorisation service receives. The
// stdlib's own security notes use exactly this shape of example: one service
// authenticates a request, a second executes it, and if the two disagree about
// what the document says, an attacker gets to act as somebody else.
//
// Keeping the type this small is deliberate. Every difference shown below is a
// property of the JSON text, not of the Go type.
type AuthRequest struct {
	Subject  string `json:"subject"`
	Action   string `json:"action"`
	Resource string `json:"resource"`
}

// The inputs every demonstration in this package uses. They are package level
// and fixed so that the error offsets quoted in README.md and asserted in the
// tests stay stable.
var (
	// DuplicateSubject names "subject" twice. An authenticator that reads the
	// first occurrence and an executor that reads the last will authorise
	// alice and then act as root. RFC 8259 leaves this undefined, which is why
	// two conforming parsers can disagree.
	DuplicateSubject = []byte(`{"subject":"alice","action":"read","subject":"root","resource":"/etc/shadow"}`)

	// InvalidUTF8Subject carries a lone 0xff byte inside the subject. It is not
	// valid UTF-8 and so not valid JSON under RFC 8259, but v1 accepts it and
	// substitutes U+FFFD, quietly turning "ali\xffce" into a different string.
	InvalidUTF8Subject = []byte("{\"subject\":\"ali\xffce\",\"action\":\"read\",\"resource\":\"/v1/invoices\"}")

	// MixedCaseSubject spells the member name in a different case. v1 matches
	// struct fields case-insensitively, v2 does not. This is the third vector
	// the stdlib docs list, and it is how duplicates sneak in even when the
	// literal names differ.
	MixedCaseSubject = []byte(`{"SUBJECT":"alice","Action":"read","resource":"/v1/invoices"}`)

	// UnknownMemberEscalate carries a member AuthRequest has no field for. Both
	// APIs ignore it by default. Only RejectUnknownMembers, or v1's
	// Decoder.DisallowUnknownFields, notices. It is here because an ingress
	// boundary that silently drops members it does not understand is the same
	// class of problem as one that silently resolves duplicates.
	UnknownMemberEscalate = []byte(`{"subject":"alice","action":"read","resource":"/v1/invoices","escalate":true}`)
)

// Decision records whether an API took an input or refused it, so results can
// be tabulated and printed without every caller re-deriving it from err != nil.
type Decision int

const (
	// Accepted means the decoder returned no error.
	Accepted Decision = iota
	// Rejected means the decoder returned an error and decoded nothing usable.
	Rejected
)

// String makes Decision printable in reports and test failures.
func (d Decision) String() string {
	switch d {
	case Accepted:
		return "accepted"
	case Rejected:
		return "rejected"
	default:
		return "unknown"
	}
}

// Outcome is what one API did with one input.
type Outcome struct {
	// API is the import path that produced this outcome.
	API string
	// Decision is Accepted or Rejected.
	Decision Decision
	// Err is the decode error, nil when Decision is Accepted.
	Err error
	// Value is what was decoded. Only meaningful when Decision is Accepted,
	// though v2 does partially populate it before failing, which is itself
	// worth seeing.
	Value AuthRequest
}

// DecodeWithV1 decodes through the v1 API. Under go1.27rc1 this runs on the v2
// engine, with json.DefaultOptionsV1() applied by the shim in v2_decode.go.
// The caller cannot pass options: v1's Unmarshal signature has none, which is
// exactly why v1 semantics are not configurable from v1.
func DecodeWithV1(in []byte) Outcome {
	out := Outcome{API: "encoding/json"}
	out.Err = jsonv1.Unmarshal(in, &out.Value)
	if out.Err != nil {
		out.Decision = Rejected
	}
	return out
}

// DecodeWithV2 decodes through the v2 API. With no options it uses v2 defaults,
// which are RFC 7493: unique member names, mandatory UTF-8, case-sensitive
// matching. Pass options to move it back towards v1, or further towards strict.
func DecodeWithV2(in []byte, opts ...jsonv2.Options) Outcome {
	out := Outcome{API: "encoding/json/v2"}
	out.Err = jsonv2.Unmarshal(in, &out.Value, opts...)
	if out.Err != nil {
		out.Decision = Rejected
	}
	return out
}

// EncodeWithV1 marshals through the v1 API.
func EncodeWithV1(v AuthRequest) ([]byte, error) {
	return jsonv1.Marshal(v)
}

// EncodeWithV2 marshals through the v2 API, which refuses to emit a Go string
// containing invalid UTF-8 rather than corrupting it on the way out.
func EncodeWithV2(v AuthRequest, opts ...jsonv2.Options) ([]byte, error) {
	return jsonv2.Marshal(v, opts...)
}

// Contrast runs one input through both APIs and returns both outcomes, in the
// order (v1, v2). It is what the cmd/jsonsemantics report is built from.
func Contrast(in []byte, v2opts ...jsonv2.Options) (v1, v2 Outcome) {
	return DecodeWithV1(in), DecodeWithV2(in, v2opts...)
}
