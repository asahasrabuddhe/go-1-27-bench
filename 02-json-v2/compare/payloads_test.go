package compare

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPayloadsAreDeterministic is the load-bearing test of this module. The
// benchmarks below are run twice, once by go1.26.5 and once by go1.27rc1, and
// benchstat compares the two result files. That comparison is only meaningful
// if both toolchains encoded and decoded exactly the same bytes. Any hidden
// nondeterminism in payload construction (a map iteration leaking into a slice,
// a time.Now, an RNG whose stream changed between releases) would show up as a
// fake speed difference.
//
// So: build each payload twice and require the marshalled bytes to be equal.
func TestPayloadsAreDeterministic(t *testing.T) {
	tests := []struct {
		name  string
		build func() any
	}{
		{"status_flat", func() any { return NewServiceStatus() }},
		{"config_nested", func() any { return NewDeploymentConfig() }},
		{"logbatch_array", func() any { return NewLogBatch(LogBatchEntries) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, err := json.Marshal(tt.build())
			if err != nil {
				t.Fatalf("first Marshal: %v", err)
			}
			second, err := json.Marshal(tt.build())
			if err != nil {
				t.Fatalf("second Marshal: %v", err)
			}
			if string(first) != string(second) {
				t.Errorf("payload is not deterministic across two builds\nfirst:  %s\nsecond: %s",
					truncate(first), truncate(second))
			}
		})
	}
}

// TestPayloadShapes pins the properties each benchmark shape is supposed to
// exercise. Without this a later edit could quietly turn the "deeply nested"
// payload into a shallow one, and the benchmark would keep passing while
// measuring something else entirely.
func TestPayloadShapes(t *testing.T) {
	tests := []struct {
		name string
		json []byte
		// minBytes guards against a payload shrinking to the point where the
		// benchmark measures function call overhead instead of encoding.
		minBytes int
		// minDepth is the maximum nesting depth the encoded document must reach.
		minDepth int
		// minElements is the largest array length the document must contain.
		minElements int
	}{
		{
			name:        "status_flat",
			json:        StatusJSON,
			minBytes:    150,
			minDepth:    1,
			minElements: 0,
		},
		{
			name:        "config_nested",
			json:        ConfigJSON,
			minBytes:    1200,
			minDepth:    8,
			minElements: 2,
		},
		{
			name:        "logbatch_array",
			json:        LogBatchJSON,
			minBytes:    100_000,
			minDepth:    3,
			minElements: LogBatchEntries,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.json) < tt.minBytes {
				t.Errorf("payload is %d bytes, want at least %d", len(tt.json), tt.minBytes)
			}
			if got := maxDepth(t, tt.json); got < tt.minDepth {
				t.Errorf("max nesting depth is %d, want at least %d", got, tt.minDepth)
			}
			if got := maxArrayLen(t, tt.json); got < tt.minElements {
				t.Errorf("longest array has %d elements, want at least %d", got, tt.minElements)
			}
			if !json.Valid(tt.json) {
				t.Error("payload is not valid JSON")
			}
		})
	}
}

// TestRoundTrip checks that each payload decodes back into a value that
// re-encodes to the same bytes. A benchmark that unmarshals into a type which
// silently drops half the document would report a flattering number.
func TestRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		json []byte
		// decode returns a pointer to a fresh zero value of the payload type.
		decode func() any
	}{
		{"status_flat", StatusJSON, func() any { return new(ServiceStatus) }},
		{"config_nested", ConfigJSON, func() any { return new(DeploymentConfig) }},
		{"logbatch_array", LogBatchJSON, func() any { return new(LogBatch) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := tt.decode()
			if err := json.Unmarshal(tt.json, dst); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			out, err := json.Marshal(dst)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(out) != string(tt.json) {
				t.Errorf("round trip changed the document\n got: %s\nwant: %s",
					truncate(out), truncate(tt.json))
			}
		})
	}
}

// maxDepth reports the deepest nesting of objects and arrays in the document,
// counting the outermost object or array as depth 1.
func maxDepth(t *testing.T, data []byte) int {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(data)))
	depth, max := 0, 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return max
		}
		switch d, ok := tok.(json.Delim); {
		case !ok:
		case d == '{' || d == '[':
			depth++
			if depth > max {
				max = depth
			}
		case d == '}' || d == ']':
			depth--
		}
	}
}

// maxArrayLen reports the length of the longest array in the document.
func maxArrayLen(t *testing.T, data []byte) int {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(data)))
	// counts is a stack: one entry per open array, holding elements seen so far.
	// Objects push a sentinel of -1 so their members are not counted as elements.
	var counts []int
	max := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return max
		}
		d, isDelim := tok.(json.Delim)
		// Any token that is not a closing delimiter, and that sits directly
		// inside an array, is one element of that array.
		if n := len(counts); n > 0 && counts[n-1] >= 0 {
			if !isDelim || d == '{' || d == '[' {
				counts[n-1]++
			}
		}
		if isDelim {
			switch d {
			case '[':
				counts = append(counts, 0)
			case '{':
				counts = append(counts, -1)
			case ']', '}':
				if n := len(counts); n > 0 {
					if counts[n-1] > max {
						max = counts[n-1]
					}
					counts = counts[:n-1]
				}
			}
		}
	}
}

// truncate keeps failure output readable when a 100 KB log batch does not match.
func truncate(b []byte) string {
	const limit = 240
	if len(b) <= limit {
		return string(b)
	}
	return string(b[:limit]) + "... (" + itoa(len(b)-limit) + " more bytes)"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
