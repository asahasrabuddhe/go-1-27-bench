package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// The option sets below are the four positions worth knowing about when moving
// between the two APIs in go1.27rc1. Each one is a value, not a call site
// convention, so a codebase can name the position it has chosen and pass the
// same value everywhere.
//
// v1's own Marshal and Unmarshal take no options at all: their signatures are
// frozen. `json.Options` exists in rc1 as an alias for the same type
// encoding/json/v2 uses, and the v1 package exports constructors for it, but
// the only way to apply one is to call a v2 function. That is the whole shape
// of the migration. Import v2, keep passing DefaultOptionsV1, then turn dials
// off one at a time.

// V1Semantics is what the rc1 shims apply to every encoding/json call. Passing
// it to a v2 function reproduces v1 behaviour exactly: duplicate object names
// accepted with the last winning, invalid UTF-8 replaced with U+FFFD,
// case-insensitive field matching, and v1's error types and wording.
//
// This is the option set to reach for first when porting a call site to v2,
// because it changes nothing.
func V1Semantics() jsonv2.Options {
	return jsonv1.DefaultOptionsV1()
}

// V1SemanticsStrictText is the migration position that matters: keep every v1
// behaviour a codebase depends on, but stop accepting the two inputs the v2
// documentation calls out as security relevant.
//
// The catch is documented on purpose, because it cost me time. DefaultOptionsV1
// implies ReportErrorsWithLegacySemantics, which rewrites errors into v1's flat
// shapes. So a rejection under this option set arrives as a *json.SyntaxError
// carrying the bare text "duplicate object member name", not as a
// *jsontext.SyntacticError, and errors.Is(err, jsontext.ErrDuplicateName) is
// false. The input is rejected, which is the point, but the error is not
// machine-classifiable. Anything that needs to tell the two rejections apart
// has to either match on text or drop ReportErrorsWithLegacySemantics.
func V1SemanticsStrictText() jsonv2.Options {
	return jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.AllowDuplicateNames(false),
		jsontext.AllowInvalidUTF8(false),
	)
}

// V2Defaults is the zero option set: what encoding/json/v2 does when passed no
// options. RFC 7493 compliant, which means unique member names, mandatory
// UTF-8, and exact case-sensitive field matching.
//
// It is worth being precise about what v2 does not do here. A case-mismatched
// member name is not an error under v2 defaults: it is an unknown member, and
// unknown members are ignored unless RejectUnknownMembers is set. So
// {"SUBJECT":"alice"} decodes without complaint into a zero Subject field. The
// case change is silent in a different way from v1, not louder.
func V2Defaults() jsonv2.Options {
	return jsonv2.DefaultOptionsV2()
}

// V2Strict adds the option most services actually want on an ingress boundary:
// refuse a document that carries a member the destination type has no field
// for. Under v2 error semantics this reports as a *jsonv2.SemanticError
// wrapping jsonv2.ErrUnknownName.
//
// v1 had DisallowUnknownFields on Decoder for this, which only worked on the
// streaming path. RejectUnknownMembers works on Unmarshal too.
func V2Strict() jsonv2.Options {
	return jsonv2.JoinOptions(
		jsonv2.DefaultOptionsV2(),
		jsonv2.RejectUnknownMembers(true),
	)
}

// V2CaseInsensitive is the one dial most likely to be needed when porting a
// codebase whose wire format was never tidied up: v2 strictness everywhere,
// but v1's case folding kept so that existing producers keep working.
func V2CaseInsensitive() jsonv2.Options {
	return jsonv2.JoinOptions(
		jsonv2.DefaultOptionsV2(),
		jsonv2.MatchCaseInsensitiveNames(true),
	)
}
