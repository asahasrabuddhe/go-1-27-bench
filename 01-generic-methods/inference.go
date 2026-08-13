package genericmethods

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Generalised function type inference.
//
// Go 1.21 taught the compiler to infer type arguments when an uninstantiated
// generic function is assigned to a variable of function type or passed as an
// argument. Go 1.27 extends that to *all* assignment contexts, which in
// practice means composite literal elements and channel sends.
//
// Measured on this machine, comparing go1.26.5 with go1.27rc1 on the same
// source:
//
//	context                                   1.26.5   go1.27rc1
//	var declaration                           OK       OK
//	return statement                          OK       OK
//	assignment to a struct field              OK       OK
//	assignment to a map index                 OK       OK
//	ordinary function argument                OK       OK
//	variadic function argument                OK       OK
//	slice literal element                     FAIL     OK
//	map literal value                         FAIL     OK
//	struct literal field value                FAIL     OK
//	channel send                              FAIL     OK
//	argument to the built-in append           FAIL     FAIL
//
// The 1.26.5 failures all read:
//
//	cannot use generic function NotBlank without instantiation
//
// The append row is the interesting one and is covered below.

// Username is a defined string type, the sort a codebase introduces so a user
// identifier cannot be passed where a title is expected. Rules constrained to
// ~string accept it without a conversion.
type Username string

// FieldRule validates one submitted form field.
type FieldRule func(string) error

// UsernameRule is the same shape specialised to Username, used to show the
// inference working for a defined string type rather than string itself.
type UsernameRule func(Username) error

// Sentinel errors, so a caller can branch on the reason a field was rejected
// rather than matching on message text.
var (
	ErrBlank       = errors.New("value is blank")
	ErrControlChar = errors.New("value contains a control character")
	ErrNonASCII    = errors.New("value contains a non-ASCII character")
)

// NotBlank rejects a value that is empty or made only of whitespace.
func NotBlank[S ~string](v S) error {
	if strings.TrimSpace(string(v)) == "" {
		return ErrBlank
	}
	return nil
}

// NoControlChars rejects a value containing any Unicode control character,
// which is the usual defence against log injection and terminal escapes.
func NoControlChars[S ~string](v S) error {
	for _, r := range string(v) {
		if unicode.IsControl(r) {
			return ErrControlChar
		}
	}
	return nil
}

// ASCIIOnly rejects a value with any rune above U+007F. Some legacy downstream
// systems still need this, which is why it is a separate opt-in rule rather
// than part of NoControlChars.
func ASCIIOnly[S ~string](v S) error {
	for _, r := range string(v) {
		if r > unicode.MaxASCII {
			return ErrNonASCII
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Contexts that only infer from go1.27 onwards.
// ---------------------------------------------------------------------------

// DefaultRules is a slice composite literal whose elements are uninstantiated
// generic functions. Under go1.26.5 each element is rejected with
// "cannot use generic function NotBlank without instantiation".
var DefaultRules = []FieldRule{
	NotBlank,
	NoControlChars,
	ASCIIOnly,
}

// UsernameRules is the same construction at a different instantiation. The
// element type UsernameRule drives S to Username.
var UsernameRules = []UsernameRule{
	NotBlank,
	NoControlChars,
}

// rulesByField is a map composite literal: the values are uninstantiated
// generic functions and the map's value type supplies the type argument.
//
// The summary field deliberately allows non-ASCII text, so the registry is not
// simply the same rule list three times.
var rulesByField = map[string][]FieldRule{
	"username": {NotBlank, NoControlChars, ASCIIOnly},
	"title":    {NotBlank, NoControlChars},
	"summary":  {NoControlChars},
}

// FormPolicy carries the rules a single endpoint applies. Constructing one
// with a struct composite literal is the third new context.
type FormPolicy struct {
	Name     string
	Primary  FieldRule
	Fallback FieldRule
}

// StrictPolicy is a struct composite literal with uninstantiated generic
// functions as field values.
var StrictPolicy = FormPolicy{
	Name:     "strict",
	Primary:  NotBlank,
	Fallback: ASCIIOnly,
}

// SendDefaultRules pushes the default rules down a channel. A channel send is
// an assignment context, and it is the fourth one that only started inferring
// in go1.27.
func SendDefaultRules(ch chan<- FieldRule) {
	ch <- NotBlank
	ch <- NoControlChars
	ch <- ASCIIOnly
}

// ---------------------------------------------------------------------------
// The context that still does not infer.
// ---------------------------------------------------------------------------

// AppendDefaultRules extends base with the default rules.
//
// The natural spelling is:
//
//	return append(base, NotBlank, NoControlChars, ASCIIOnly)
//
// go1.27rc1 rejects it:
//
//	cannot use generic function NotBlank without instantiation
//
// append's variadic arguments are an assignment context by the spec's own
// definition, so by the release note wording this ought to infer. It does not.
// See testdata/appendinference/append.go and TestAppendNeedsExplicitInstantiation,
// which compile that source with go/types and assert the error.
//
// Explicit instantiation is the workaround and costs nothing at runtime.
func AppendDefaultRules(base []FieldRule) []FieldRule {
	return append(base,
		NotBlank[string],
		NoControlChars[string],
		ASCIIOnly[string],
	)
}

// ---------------------------------------------------------------------------
// Contexts that already inferred before 1.27, kept so the post can be precise
// about what actually changed.
// ---------------------------------------------------------------------------

// PrimaryRule is a var declaration. Inferring here has worked since Go 1.21.
var PrimaryRule FieldRule = NotBlank

// NewFallbackRule returns an uninstantiated generic function from a function
// whose result type is FieldRule. A return statement has inferred since 1.21.
func NewFallbackRule() FieldRule { return ASCIIOnly }

// SetPrimary assigns to a struct field. Assignment has inferred since 1.21.
func SetPrimary(p *FormPolicy) { p.Primary = NoControlChars }

// ---------------------------------------------------------------------------
// The consumer.
// ---------------------------------------------------------------------------

// ValidateForm applies the registry to a submitted form and returns the first
// failure for each field. Fields with no registered rules are ignored, which
// is what lets an endpoint accept extra keys without rejecting the request.
func ValidateForm(form map[string]string) map[string]error {
	failures := make(map[string]error)

	for field, rules := range rulesByField {
		value, submitted := form[field]
		if !submitted {
			continue
		}
		for _, rule := range rules {
			if err := rule(value); err != nil {
				// Wrap so the caller learns both which field failed and why,
				// and errors.Is still matches the sentinel.
				failures[field] = fmt.Errorf("field %q: %w", field, err)
				break
			}
		}
	}

	if len(failures) == 0 {
		return nil
	}
	return failures
}
