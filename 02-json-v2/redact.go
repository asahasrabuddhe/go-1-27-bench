package jsonv2demo

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// The third thing go1.27rc1 shipped, after the v1 shims and encoding/json/v2
// itself, is encoding/json/jsontext: a syntax-only layer that reads and writes
// JSON tokens with no knowledge of Go types at all.
//
// That layer is what makes the redactor below possible. A service that has to
// strip a card number out of a webhook before writing it to a log has, until
// now, had two options in the standard library. Decode into map[string]any,
// mutate, re-encode, and pay for the whole document in allocations while
// silently reordering object members and rounding every number through float64.
// Or decode into a concrete type, which means owning a struct definition for a
// payload shape somebody else controls.
//
// jsontext offers a third: stream tokens through, rewrite the ones that match a
// path, and never build the document at all.

// Redactor rewrites the values at a set of JSON pointers while copying a
// document from a reader to a writer.
//
// It is a syntactic transform. It does not know what a card number is, it does
// not need a Go type for the payload, and it does not care what shape the
// document has outside the paths it was given. Everything it does not match is
// copied through byte for byte, which is the property that separates it from a
// map round trip.
type Redactor struct {
	// Replacements maps a JSON pointer (RFC 6901) to the string that replaces
	// whatever value sits there. The replacement is always written as a JSON
	// string, whatever the original value was: a redacted number stops being a
	// number, which is usually what a log pipeline wants.
	//
	// A pointer that matches an object or an array replaces the whole subtree.
	// A pointer that matches nothing is not an error: documents in the wild are
	// heterogeneous, and a redactor that refuses payloads missing an optional
	// field is a redactor that gets switched off.
	Replacements map[jsontext.Pointer]string
}

// ErrNoReplacements is returned by Redact when the Redactor has nothing to do.
// A zero Redactor is almost always a wiring mistake rather than an intent to
// copy the document unchanged.
var ErrNoReplacements = errors.New("jsonv2demo: redactor has no replacements")

// Redact copies every top-level JSON value from src to dst, rewriting the
// values at the configured pointers as it goes. It handles a single document
// and a stream of concatenated documents equally, because the token layer does
// not distinguish between them.
//
// Peak memory is a function of the deepest single value in the document, not of
// the document's size.
func (r Redactor) Redact(dst io.Writer, src io.Reader) error {
	if len(r.Replacements) == 0 {
		return ErrNoReplacements
	}
	w := walker{
		enc:          jsontext.NewEncoder(dst),
		dec:          jsontext.NewDecoder(src),
		replacements: r.Replacements,
		// One buffer for the whole walk. 128 bytes covers any pointer this
		// redactor is likely to build without a second allocation.
		path: make([]byte, 0, 128),
	}
	for {
		if w.dec.PeekKind() == 0 {
			// PeekKind reports 0 for both end of input and a read error, so
			// draw the actual error out of the decoder before deciding.
			if _, err := w.dec.ReadToken(); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return fmt.Errorf("jsonv2demo: reading input: %w", err)
			}
			return errors.New("jsonv2demo: decoder reported no kind but read a token")
		}
		if err := w.value(); err != nil {
			return err
		}
	}
}

// RedactBytes is Redact over a byte slice, for callers that already have the
// document in memory. It exists mostly so tests and the map comparison have the
// same signature.
func (r Redactor) RedactBytes(in []byte) ([]byte, error) {
	var buf sliceWriter
	buf.b = make([]byte, 0, len(in))
	if err := r.Redact(&buf, byteReader(in)); err != nil {
		return nil, err
	}
	return buf.b, nil
}

// walker carries the decoder, the encoder and the one mutable thing in the
// whole design: a byte buffer holding the JSON pointer of the value currently
// being copied.
//
// The buffer is the difference between a redactor that allocates once per
// document and one that allocates once per value. Building the pointer with
// jsontext.Pointer.AppendToken reads better, but it returns a new string every
// time, and on a 512-item webhook that is several thousand allocations spent on
// bookkeeping. Appending into a reused slice and truncating on the way back up
// costs nothing, and looking the result up as replacements[Pointer(w.path)]
// compiles to a map probe with no string allocated for the key.
type walker struct {
	enc          *jsontext.Encoder
	dec          *jsontext.Decoder
	replacements map[jsontext.Pointer]string
	path         []byte
}

// value copies exactly one JSON value, the one w.path currently addresses,
// from the decoder to the encoder.
//
// The pointer is threaded down the recursion in w.path rather than read back
// from dec.StackPointer for two reasons. StackPointer allocates a string on
// every call, and it only becomes an array element's pointer after the element
// has been read, which is too late to decide whether to skip it.
func (w *walker) value() error {
	if replacement, ok := w.replacements[jsontext.Pointer(w.path)]; ok {
		// SkipValue consumes the whole value, however large, without
		// materialising it. This is where an object-valued pointer becomes
		// cheap rather than expensive.
		if err := w.dec.SkipValue(); err != nil {
			return fmt.Errorf("jsonv2demo: skipping redacted value at %s: %w", w.path, err)
		}
		if err := w.enc.WriteToken(jsontext.String(replacement)); err != nil {
			return fmt.Errorf("jsonv2demo: writing redaction at %s: %w", w.path, err)
		}
		return nil
	}

	switch w.dec.PeekKind() {
	case '{':
		if err := w.copyToken(); err != nil {
			return err
		}
		for w.dec.PeekKind() != '}' {
			name, err := w.dec.ReadToken()
			if err != nil {
				return fmt.Errorf("jsonv2demo: reading member name under %s: %w", w.path, err)
			}
			// A Token borrows the decoder's buffer and is valid only until the
			// next read, so consume it before anything else happens. Passing
			// name.String() straight into a function that does not retain it
			// keeps the string off the heap: see the comment on Token.String
			// in the standard library about function outlining.
			mark := len(w.path)
			w.path = appendPointerToken(w.path, name.String())
			if err := w.enc.WriteToken(name); err != nil {
				return fmt.Errorf("jsonv2demo: writing member name at %s: %w", w.path, err)
			}
			if err := w.value(); err != nil {
				return err
			}
			w.path = w.path[:mark]
		}
		return w.copyToken()

	case '[':
		if err := w.copyToken(); err != nil {
			return err
		}
		for i := 0; w.dec.PeekKind() != ']'; i++ {
			mark := len(w.path)
			w.path = appendPointerIndex(w.path, i)
			if err := w.value(); err != nil {
				return err
			}
			w.path = w.path[:mark]
		}
		return w.copyToken()

	default:
		// A scalar. ReadValue hands back the raw bytes exactly as they appeared,
		// so 1.0000000000000002 and 9007199254740993 survive the copy. That is
		// the second thing a map round trip cannot do.
		v, err := w.dec.ReadValue()
		if err != nil {
			return fmt.Errorf("jsonv2demo: reading value at %s: %w", w.path, err)
		}
		if err := w.enc.WriteValue(v); err != nil {
			return fmt.Errorf("jsonv2demo: writing value at %s: %w", w.path, err)
		}
		return nil
	}
}

// copyToken moves one structural token across.
func (w *walker) copyToken() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return fmt.Errorf("jsonv2demo: reading structural token at %s: %w", w.path, err)
	}
	if err := w.enc.WriteToken(tok); err != nil {
		return fmt.Errorf("jsonv2demo: writing structural token at %s: %w", w.path, err)
	}
	return nil
}

// appendPointerToken appends "/" followed by tok, escaped per RFC 6901, to dst.
//
// It is the allocation-free equivalent of jsontext.Pointer.AppendToken.
// TestAppendPointerTokenMatchesStdlib checks the two agree on every name shape
// I could think of, using the standard library as the oracle, so this stays
// honest rather than merely convenient.
func appendPointerToken(dst []byte, tok string) []byte {
	dst = append(dst, '/')
	for i := 0; i < len(tok); i++ {
		switch c := tok[i]; c {
		case '~':
			dst = append(dst, '~', '0')
		case '/':
			dst = append(dst, '~', '1')
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

// appendPointerIndex appends "/" followed by a base-10 array index. Indices
// need no escaping, and strconv.AppendInt writes into the buffer directly.
func appendPointerIndex(dst []byte, i int) []byte {
	dst = append(dst, '/')
	return strconv.AppendInt(dst, int64(i), 10)
}

// ---------------------------------------------------------------------------
// The baseline the redactor is measured against.
// ---------------------------------------------------------------------------

// RedactViaMap does the same job the way it has always been done: decode the
// whole document into map[string]any, walk to each target, assign, re-encode.
//
// It is here to be measured, not to be copied. Three things it gets wrong that
// the streaming redactor does not:
//
//   - It allocates the entire document as interface values.
//   - It reorders object members, because encoding/json sorts map keys.
//   - It rounds every number through float64, so an integer above 2^53 comes
//     back changed.
//
// It is still what most code does, which is why the comparison is worth having.
func RedactViaMap(in []byte, replacements map[jsontext.Pointer]string) ([]byte, error) {
	if len(replacements) == 0 {
		return nil, ErrNoReplacements
	}
	var doc any
	if err := jsonv1.Unmarshal(in, &doc); err != nil {
		return nil, fmt.Errorf("jsonv2demo: decoding for map redaction: %w", err)
	}
	for pointer, replacement := range replacements {
		assignAtPointer(doc, pointer, replacement)
	}
	out, err := jsonv1.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("jsonv2demo: re-encoding after map redaction: %w", err)
	}
	return out, nil
}

// assignAtPointer walks doc to the parent of pointer and assigns replacement.
// A pointer that does not resolve is ignored, matching the streaming redactor.
func assignAtPointer(doc any, pointer jsontext.Pointer, replacement string) {
	tokens := make([]string, 0, 8)
	for tok := range pointer.Tokens() {
		tokens = append(tokens, tok)
	}
	if len(tokens) == 0 {
		return
	}

	node := doc
	for _, tok := range tokens[:len(tokens)-1] {
		next, ok := child(node, tok)
		if !ok {
			return
		}
		node = next
	}

	last := tokens[len(tokens)-1]
	switch parent := node.(type) {
	case map[string]any:
		if _, ok := parent[last]; ok {
			parent[last] = replacement
		}
	case []any:
		if i, err := strconv.Atoi(last); err == nil && i >= 0 && i < len(parent) {
			parent[i] = replacement
		}
	}
}

// child resolves one pointer token against a decoded node.
func child(node any, token string) (any, bool) {
	switch n := node.(type) {
	case map[string]any:
		v, ok := n[token]
		return v, ok
	case []any:
		i, err := strconv.Atoi(token)
		if err != nil || i < 0 || i >= len(n) {
			return nil, false
		}
		return n[i], true
	default:
		return nil, false
	}
}

// ---------------------------------------------------------------------------
// Small io adapters, so the benchmarks measure json and not bytes.Buffer's
// growth policy.
// ---------------------------------------------------------------------------

// sliceWriter appends to a slice it owns, with no interface indirection past
// the first call.
type sliceWriter struct{ b []byte }

func (w *sliceWriter) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}

// byteReader returns an io.Reader over b. It is a named function rather than
// bytes.NewReader so the allocation is visible at the call site.
func byteReader(b []byte) io.Reader { return &sliceReader{b: b} }

type sliceReader struct {
	b []byte
	i int
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}
