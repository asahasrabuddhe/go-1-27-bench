package genericmethods

import (
	"errors"
	"sort"
	"strings"
	"testing"
)

// TestFieldRulesRunEveryContext exercises each of the assignment contexts in
// inference.go. Every rule in the registry got there by an uninstantiated
// generic function being assigned to a FieldRule, and each of those assignment
// contexts is a different corner of the type checker. If any of them stopped
// inferring, the package would not compile at all, so this test is really
// checking that the rules behave once inference has done its job.
func TestFieldRulesRunEveryContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		rule    FieldRule
		input   string
		wantErr error
	}{
		{name: "NotBlank accepts a real value", rule: NotBlank[string], input: "priya", wantErr: nil},
		{name: "NotBlank rejects empty", rule: NotBlank[string], input: "", wantErr: ErrBlank},
		{name: "NotBlank rejects whitespace only", rule: NotBlank[string], input: "   \t ", wantErr: ErrBlank},

		{name: "NoControlChars accepts printable text", rule: NoControlChars[string], input: "hello world", wantErr: nil},
		{name: "NoControlChars rejects a tab", rule: NoControlChars[string], input: "a\tb", wantErr: ErrControlChar},
		{name: "NoControlChars rejects a NUL", rule: NoControlChars[string], input: "a\x00b", wantErr: ErrControlChar},

		{name: "ASCIIOnly accepts ASCII", rule: ASCIIOnly[string], input: "ajitem", wantErr: nil},
		{name: "ASCIIOnly rejects a pound sign", rule: ASCIIOnly[string], input: "cost: £5", wantErr: ErrNonASCII},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.rule(tt.input)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("rule(%q) = %v, want %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

// TestNamedStringTypeInference checks that the rules still work when the
// argument is a defined string type rather than string itself. That is the
// reason the rules are generic over ~string in the first place.
func TestNamedStringTypeInference(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		value   Username
		wantErr error
	}{
		{name: "valid username", value: "marcus", wantErr: nil},
		{name: "blank username", value: "", wantErr: ErrBlank},
		{name: "username with a newline", value: "mar\ncus", wantErr: ErrControlChar},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Type argument inferred from the argument, which has worked since
			// Go 1.18.
			if err := NotBlank(tt.value); tt.wantErr == ErrBlank && !errors.Is(err, ErrBlank) {
				t.Errorf("NotBlank(%q) = %v, want %v", tt.value, err, ErrBlank)
			}

			// A rule set specialised to Username. The literal elements are
			// uninstantiated generic functions, which needs go1.27.
			var firstErr error
			for _, rule := range UsernameRules {
				if err := rule(tt.value); err != nil {
					firstErr = err
					break
				}
			}
			if !errors.Is(firstErr, tt.wantErr) {
				t.Errorf("UsernameRules on %q = %v, want %v", tt.value, firstErr, tt.wantErr)
			}
		})
	}
}

func TestValidateForm(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		form       map[string]string
		wantFields []string // sorted names of fields that failed
	}{
		{
			name: "a clean submission",
			form: map[string]string{
				"username": "priya",
				"title":    "Reading a Go escape analysis dump",
				"summary":  "Notes on -gcflags=-m output.",
			},
			wantFields: nil,
		},
		{
			name: "missing title",
			form: map[string]string{
				"username": "priya",
				"title":    "",
				"summary":  "Notes.",
			},
			wantFields: []string{"title"},
		},
		{
			name: "two bad fields at once",
			form: map[string]string{
				"username": "  ",
				"title":    "a\x07b",
				"summary":  "fine",
			},
			wantFields: []string{"title", "username"},
		},
		{
			name: "a field the registry does not know is ignored",
			form: map[string]string{
				"username": "priya",
				"title":    "ok",
				"summary":  "ok",
				"honeypot": "\x00\x00",
			},
			wantFields: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			failures := ValidateForm(tt.form)

			got := make([]string, 0, len(failures))
			for field := range failures {
				got = append(got, field)
			}
			sort.Strings(got)

			if len(got) != len(tt.wantFields) {
				t.Fatalf("failed fields = %v, want %v", got, tt.wantFields)
			}
			for i := range got {
				if got[i] != tt.wantFields[i] {
					t.Fatalf("failed fields = %v, want %v", got, tt.wantFields)
				}
			}
		})
	}
}

// TestRulePipelineOverChannel drives the channel-send inference context, which
// is one of the four contexts that only started inferring in go1.27.
func TestRulePipelineOverChannel(t *testing.T) {
	t.Parallel()

	ch := make(chan FieldRule, 3)
	SendDefaultRules(ch)
	close(ch)

	var applied int
	for rule := range ch {
		applied++
		if err := rule("perfectly fine text"); err != nil {
			t.Errorf("rule %d rejected a valid value: %v", applied, err)
		}
	}
	if got, want := applied, 3; got != want {
		t.Errorf("received %d rules, want %d", got, want)
	}
}

// TestAppendNeedsExplicitInstantiation documents the one assignment context
// that go1.27rc1 does not infer: an argument to the built-in append. The
// release notes say function type inference applies in all assignment contexts
// involving functions, and append's variadic arguments are an assignment
// context, but rc1 rejects the uninstantiated form.
//
// AppendDefaultRules therefore instantiates explicitly. This test proves the
// workaround produces the same rules the inferred contexts do.
func TestAppendNeedsExplicitInstantiation(t *testing.T) {
	t.Parallel()

	base := []FieldRule{NotBlank[string]}
	got := AppendDefaultRules(base)

	if len(got) != 4 {
		t.Fatalf("AppendDefaultRules returned %d rules, want 4", len(got))
	}
	// The appended rules must behave identically to the ones the slice literal
	// in DefaultRules produced through inference.
	for i, rule := range got[1:] {
		if err := rule("clean value"); err != nil {
			t.Errorf("appended rule %d rejected a valid value: %v", i, err)
		}
	}
	if err := got[2]("a\tb"); !errors.Is(err, ErrControlChar) {
		t.Errorf("appended NoControlChars rule = %v, want ErrControlChar", err)
	}
}

// TestErrorMessagesNameTheField checks the wrapping, because a validation
// failure that does not say which field failed is not much use in an API
// response.
func TestErrorMessagesNameTheField(t *testing.T) {
	t.Parallel()

	failures := ValidateForm(map[string]string{"username": "", "title": "ok", "summary": "ok"})

	err, ok := failures["username"]
	if !ok {
		t.Fatal("expected a failure for the username field")
	}
	if !strings.Contains(err.Error(), "username") {
		t.Errorf("error %q does not name the field", err)
	}
	if !errors.Is(err, ErrBlank) {
		t.Errorf("errors.Is(err, ErrBlank) = false, want true; err = %v", err)
	}
}
