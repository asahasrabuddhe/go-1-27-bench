package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"errors"
	"strings"
	"testing"
)

// TestRedactRewritesTargets is the correctness table for the streaming
// redactor. Each case is a small document rather than the full webhook, so a
// failure prints something a human can read.
func TestRedactRewritesTargets(t *testing.T) {
	tests := []struct {
		name         string
		why          string
		replacements map[jsontext.Pointer]string
		in           string
		want         string
	}{
		{
			name:         "scalar at depth one",
			why:          "the simplest case: one string member replaced",
			replacements: map[jsontext.Pointer]string{"/email": "[redacted]"},
			in:           `{"id":"cus_9","email":"ajitem.s@outlook.com","since":"2019-11-03"}`,
			want:         `{"id":"cus_9","email":"[redacted]","since":"2019-11-03"}`,
		},
		{
			name:         "scalar at depth three",
			why:          "the pointer has to survive two levels of nesting",
			replacements: map[jsontext.Pointer]string{"/payment_method/card/number": "[redacted:pan]"},
			in:           `{"payment_method":{"type":"card","card":{"brand":"visa","number":"4111111111111111"}}}`,
			want:         `{"payment_method":{"type":"card","card":{"brand":"visa","number":"[redacted:pan]"}}}`,
		},
		{
			name:         "number becomes a string",
			why:          "a redacted value is always written as a JSON string",
			replacements: map[jsontext.Pointer]string{"/charge/amount_minor": "[redacted]"},
			in:           `{"charge":{"amount_minor":419900,"currency":"gbp"}}`,
			want:         `{"charge":{"amount_minor":"[redacted]","currency":"gbp"}}`,
		},
		{
			name:         "whole object subtree",
			why:          "SkipValue swallows the subtree without building it",
			replacements: map[jsontext.Pointer]string{"/billing_address": "[redacted:address]"},
			in:           `{"id":"pm_1","billing_address":{"line1":"14 Kingsway","city":"London","postal_code":"WC2B 6LH"},"type":"card"}`,
			want:         `{"id":"pm_1","billing_address":"[redacted:address]","type":"card"}`,
		},
		{
			name:         "whole array subtree",
			why:          "an array-valued target is skipped the same way",
			replacements: map[jsontext.Pointer]string{"/line_items": "[redacted:basket]"},
			in:           `{"id":"evt_1","line_items":[{"sku":"SKU-100000"},{"sku":"SKU-100037"}],"currency":"gbp"}`,
			want:         `{"id":"evt_1","line_items":"[redacted:basket]","currency":"gbp"}`,
		},
		{
			name:         "array element by index",
			why:          "array indices are pointer tokens, and the redactor counts them itself",
			replacements: map[jsontext.Pointer]string{"/line_items/1/sku": "[redacted:sku]"},
			in:           `{"line_items":[{"sku":"SKU-100000"},{"sku":"SKU-100037"},{"sku":"SKU-100074"}]}`,
			want:         `{"line_items":[{"sku":"SKU-100000"},{"sku":"[redacted:sku]"},{"sku":"SKU-100074"}]}`,
		},
		{
			name:         "member name containing a slash",
			why:          "Pointer.AppendToken escapes / as ~1, string concatenation would not",
			replacements: map[jsontext.Pointer]string{"/metadata/internal~1trace-id": "[redacted:trace]"},
			in:           `{"metadata":{"channel":"web","internal/trace-id":"4bf92f3577b34da6"}}`,
			want:         `{"metadata":{"channel":"web","internal/trace-id":"[redacted:trace]"}}`,
		},
		{
			name:         "member name containing a tilde",
			why:          "and ~ as ~0, which is the other RFC 6901 escape",
			replacements: map[jsontext.Pointer]string{"/metadata/approx~0value": "[redacted]"},
			in:           `{"metadata":{"approx~value":"1200"}}`,
			want:         `{"metadata":{"approx~value":"[redacted]"}}`,
		},
		{
			name:         "pointer that matches nothing",
			why:          "a heterogeneous feed must not fail because an optional field is absent",
			replacements: map[jsontext.Pointer]string{"/payment_method/card/cvc": "[redacted:cvc]"},
			in:           `{"payment_method":{"type":"bank_transfer","sort_code":"04-00-04"}}`,
			want:         `{"payment_method":{"type":"bank_transfer","sort_code":"04-00-04"}}`,
		},
		{
			name: "several targets at once",
			why:  "the map is consulted at every value position, not walked per target",
			replacements: map[jsontext.Pointer]string{
				"/customer/email":             "[redacted:email]",
				"/payment_method/card/number": "[redacted:pan]",
			},
			in:   `{"customer":{"email":"a@b.test"},"payment_method":{"card":{"number":"4111111111111111"}}}`,
			want: `{"customer":{"email":"[redacted:email]"},"payment_method":{"card":{"number":"[redacted:pan]"}}}`,
		},
		{
			name:         "root pointer replaces the document",
			why:          "an empty pointer addresses the top-level value, and that has to work too",
			replacements: map[jsontext.Pointer]string{"": "[redacted:all]"},
			in:           `{"customer":{"email":"a@b.test"}}`,
			want:         `"[redacted:all]"`,
		},
		{
			name:         "top-level scalar untouched",
			why:          "the walker must not assume the document is an object",
			replacements: map[jsontext.Pointer]string{"/email": "[redacted]"},
			in:           `"just a string"`,
			want:         `"just a string"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Redactor{Replacements: tt.replacements}
			got, err := r.RedactBytes([]byte(tt.in))
			if err != nil {
				t.Fatalf("%s: Redact: %v", tt.why, err)
			}
			// jsontext.Encoder terminates each top-level value with a newline.
			if trimmed := strings.TrimRight(string(got), "\n"); trimmed != tt.want {
				t.Errorf("%s:\n got: %s\nwant: %s", tt.why, trimmed, tt.want)
			}
		})
	}
}

// TestAppendPointerTokenMatchesStdlib holds the redactor's hand-written pointer
// escaping to the standard library's.
//
// Redactor.value cannot use jsontext.Pointer.AppendToken on the hot path,
// because it allocates a string at every value position. Replacing a standard
// library function with a local copy is the sort of decision that quietly rots,
// so the standard library is the oracle here: any name where the two disagree
// is a bug in appendPointerToken, not a licence to change the expectation.
func TestAppendPointerTokenMatchesStdlib(t *testing.T) {
	bases := []jsontext.Pointer{"", "/payment_method", "/line_items/7"}
	names := []string{
		"number",
		"internal/trace-id",
		"approx~value",
		"~",
		"/",
		"~1",
		"a/b~c/d",
		"",
		"0",
		"member with spaces",
		"Ünïcödé-näme",
		`quote"inside`,
	}

	for _, base := range bases {
		for _, name := range names {
			t.Run(string(base)+"|"+name, func(t *testing.T) {
				want := base.AppendToken(name)
				got := jsontext.Pointer(appendPointerToken([]byte(base), name))
				if got != want {
					t.Errorf("appendPointerToken(%q, %q) = %q, jsontext gives %q",
						base, name, got, want)
				}
				if !got.IsValid() {
					t.Errorf("%q is not a valid RFC 6901 pointer", got)
				}
				if got.LastToken() != name {
					t.Errorf("round trip lost the name: LastToken() = %q, want %q",
						got.LastToken(), name)
				}
			})
		}
	}
}

// TestRedactHandlesAStream checks the concatenated-document case, which is what
// a newline-delimited ingest endpoint actually pushes through.
func TestRedactHandlesAStream(t *testing.T) {
	const in = `{"email":"a@b.test"}` + "\n" +
		`{"email":"c@d.test"}` + "\n" +
		`{"email":"e@f.test"}` + "\n"
	const want = `{"email":"[redacted]"}` + "\n" +
		`{"email":"[redacted]"}` + "\n" +
		`{"email":"[redacted]"}`

	r := Redactor{Replacements: map[jsontext.Pointer]string{"/email": "[redacted]"}}
	got, err := r.RedactBytes([]byte(in))
	if err != nil {
		t.Fatalf("Redact: %v", err)
	}
	if trimmed := strings.TrimRight(string(got), "\n"); trimmed != want {
		t.Errorf("\n got: %s\nwant: %s", trimmed, want)
	}
}

// TestRedactRejectsAnEmptyConfiguration guards the wiring mistake. A Redactor
// with no replacements copies the document verbatim, which in a redaction
// pipeline means the secrets went to the log.
func TestRedactRejectsAnEmptyConfiguration(t *testing.T) {
	var r Redactor
	if _, err := r.RedactBytes(PaymentEventJSON); !errors.Is(err, ErrNoReplacements) {
		t.Errorf("RedactBytes with no replacements returned %v, want ErrNoReplacements", err)
	}
	if _, err := RedactViaMap(PaymentEventJSON, nil); !errors.Is(err, ErrNoReplacements) {
		t.Errorf("RedactViaMap with no replacements returned %v, want ErrNoReplacements", err)
	}
}

// TestRedactPropagatesSyntaxErrors checks that malformed input fails rather than
// producing half a document. The error text is jsontext's, which is more useful
// than v1's ever was, so it is asserted.
func TestRedactPropagatesSyntaxErrors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantSub string
	}{
		{
			name:    "truncated object",
			in:      `{"customer":{"email":"a@b.test"`,
			wantSub: "unexpected EOF",
		},
		{
			name:    "invalid UTF-8 in a member value",
			in:      "{\"email\":\"a\xffb\"}",
			wantSub: `invalid UTF-8 within "/email"`,
		},
		{
			name:    "duplicate member name",
			in:      `{"email":"a@b.test","email":"c@d.test"}`,
			wantSub: `duplicate object member name "email"`,
		},
	}

	// The redactor takes jsontext's defaults, which are the strict ones. That
	// is the right default for something whose job is to sanitise a payload:
	// a document two parsers can read differently should not reach a log at
	// all. This test pins that choice.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Redactor{Replacements: map[jsontext.Pointer]string{"/email": "[redacted]"}}
			_, err := r.RedactBytes([]byte(tt.in))
			if err == nil {
				t.Fatal("Redact accepted malformed input")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not contain %q", err, tt.wantSub)
			}
		})
	}
}

// TestRedactPreservesWhatTheMapRoundTripDestroys is the reason the streaming
// redactor is worth writing rather than just measuring.
//
// Both approaches redact the same fields. Only one of them returns a document
// that still says what the sender said.
func TestRedactPreservesWhatTheMapRoundTripDestroys(t *testing.T) {
	streamed, err := Redactor{Replacements: SensitiveFields()}.RedactBytes(PaymentEventJSON)
	if err != nil {
		t.Fatalf("streaming redaction: %v", err)
	}
	mapped, err := RedactViaMap(PaymentEventJSON, SensitiveFields())
	if err != nil {
		t.Fatalf("map redaction: %v", err)
	}

	t.Run("both redact every target", func(t *testing.T) {
		for _, secret := range []string{
			"4111111111111111",                 // card number
			"737",                              // cvc
			"ajitem.s@outlook.com",             // email
			"14 Kingsway",                      // billing address line 1
			"4bf92f3577b34da6a3ce929d0e0e4736", // trace id
		} {
			if strings.Contains(string(streamed), secret) {
				t.Errorf("streaming output still contains %q", secret)
			}
			if strings.Contains(string(mapped), secret) {
				t.Errorf("map output still contains %q", secret)
			}
		}
	})

	t.Run("member order is preserved only by streaming", func(t *testing.T) {
		// The document starts with "id" because that is the first struct field.
		const wantPrefix = `{"id":"evt_1P4kQ2Lm9XbTfR7aWc3dY8Zn","type":"payment_intent.succeeded"`
		if !strings.HasPrefix(string(streamed), wantPrefix) {
			t.Errorf("streaming output does not start with %s\ngot: %.90s", wantPrefix, streamed)
		}
		// encoding/json sorts map keys, so the map round trip reorders the top
		// level alphabetically and "charge" comes first.
		if !strings.HasPrefix(string(mapped), `{"charge":`) {
			t.Errorf("map output does not start with the alphabetically first member\ngot: %.90s", mapped)
		}
	})

	t.Run("integers above 2^53 survive only streaming", func(t *testing.T) {
		const exact = `"sequence":9007199254740993`
		const rounded = `"sequence":9007199254740992`
		if !strings.Contains(string(streamed), exact) {
			t.Errorf("streaming output lost the exact sequence number\nwant substring %s", exact)
		}
		if !strings.Contains(string(mapped), rounded) {
			t.Errorf("map output did not round the sequence number as expected\nwant substring %s", rounded)
		}
	})

	t.Run("both outputs are valid JSON", func(t *testing.T) {
		for name, out := range map[string][]byte{"streamed": streamed, "mapped": mapped} {
			if !jsonv1.Valid(out) {
				t.Errorf("%s output is not valid JSON", name)
			}
		}
	})
}

// TestRedactedPayloadDecodes checks the redacted webhook still parses back into
// the shape a downstream consumer expects, with the sensitive fields carrying
// their markers. A redactor that produced unparseable output would be caught by
// the syntax tests, but one that produced the wrong markers would not.
func TestRedactedPayloadDecodes(t *testing.T) {
	out, err := Redactor{Replacements: SensitiveFields()}.RedactBytes(PaymentEventJSON)
	if err != nil {
		t.Fatalf("Redact: %v", err)
	}

	// billing_address is now a string where a struct was, so decode loosely.
	var got struct {
		Sequence int64 `json:"sequence"`
		Customer struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"customer"`
		PaymentMethod struct {
			Card struct {
				Number      string `json:"number"`
				CVC         string `json:"cvc"`
				Brand       string `json:"brand"`
				Fingerprint string `json:"fingerprint"`
			} `json:"card"`
			BillingAddress string `json:"billing_address"`
		} `json:"payment_method"`
		LineItems []LineItem `json:"line_items"`
	}
	if err := jsonv1.Unmarshal(out, &got); err != nil {
		t.Fatalf("decoding redacted output: %v", err)
	}

	checks := []struct {
		field string
		got   string
		want  string
	}{
		{"customer.email", got.Customer.Email, "[redacted:email]"},
		{"card.number", got.PaymentMethod.Card.Number, "[redacted:pan]"},
		{"card.cvc", got.PaymentMethod.Card.CVC, "[redacted:cvc]"},
		{"billing_address", got.PaymentMethod.BillingAddress, "[redacted:address]"},
		// Untouched neighbours, to prove the redactor is not over-eager.
		{"customer.name", got.Customer.Name, "Ajitem Sahasrabuddhe"},
		{"card.brand", got.PaymentMethod.Card.Brand, "visa"},
		{"card.fingerprint", got.PaymentMethod.Card.Fingerprint, "Xt5EWLLDS7FJjR1c"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.field, c.got, c.want)
		}
	}
	if got.Sequence != 9007199254740993 {
		t.Errorf("sequence = %d, want 9007199254740993", got.Sequence)
	}
	if len(got.LineItems) != PaymentEventLineItems {
		t.Errorf("line_items has %d entries, want %d", len(got.LineItems), PaymentEventLineItems)
	}
}
