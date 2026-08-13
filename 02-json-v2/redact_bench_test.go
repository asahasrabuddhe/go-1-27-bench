package jsonv2demo

import (
	"encoding/json/jsontext"
	"io"
	"testing"
)

// The redaction benchmarks. Both approaches redact the same five pointers in
// the same webhook and produce a document with the same secrets removed. The
// only thing that differs is whether the document is materialised on the way
// through.
//
// Benchmark names, for looking up in results/:
//
//	BenchmarkRedact/jsontext_stream/64_items
//	BenchmarkRedact/jsontext_stream/512_items
//	BenchmarkRedact/map_round_trip/64_items
//	BenchmarkRedact/map_round_trip/512_items
//	BenchmarkRedactToDiscard/jsontext_stream/512_items
//
// These run under go1.27rc1 only, because jsontext does not exist in go1.26.5.
// They are not a cross-version comparison: they compare two ways of writing the
// same thing on one toolchain. Read allocs/op and B/op from them, not ns/op.

// redactSizes are the two payload sizes the benchmarks run. The pair exists so
// the allocation counts can be read as a slope rather than a single point:
// streaming should stay flat in the document's size, the map round trip should
// not.
var redactSizes = []struct {
	name  string
	items int
}{
	{"64_items", 64},
	{"512_items", 512},
}

// BenchmarkRedact measures both redaction strategies over both payload sizes.
func BenchmarkRedact(b *testing.B) {
	b.Run("jsontext_stream", func(b *testing.B) {
		for _, size := range redactSizes {
			b.Run(size.name, func(b *testing.B) {
				in := mustMarshal(NewPaymentEvent(size.items))
				r := Redactor{Replacements: SensitiveFields()}
				// One call outside the loop, so a broken redactor reports as a
				// benchmark failure rather than as an implausibly good result.
				if _, err := r.RedactBytes(in); err != nil {
					b.Fatalf("RedactBytes: %v", err)
				}
				b.SetBytes(int64(len(in)))
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					out, err := r.RedactBytes(in)
					if err != nil {
						b.Fatal(err)
					}
					sink = len(out)
				}
			})
		}
	})

	b.Run("map_round_trip", func(b *testing.B) {
		for _, size := range redactSizes {
			b.Run(size.name, func(b *testing.B) {
				in := mustMarshal(NewPaymentEvent(size.items))
				fields := SensitiveFields()
				if _, err := RedactViaMap(in, fields); err != nil {
					b.Fatalf("RedactViaMap: %v", err)
				}
				b.SetBytes(int64(len(in)))
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					out, err := RedactViaMap(in, fields)
					if err != nil {
						b.Fatal(err)
					}
					sink = len(out)
				}
			})
		}
	})
}

// BenchmarkRedactToDiscard removes the output buffer from the measurement by
// writing to io.Discard. What is left is the token walk itself: the floor the
// streaming approach can reach when the caller already has somewhere to put the
// bytes, which is the shape of a log pipeline writing to a socket.
func BenchmarkRedactToDiscard(b *testing.B) {
	b.Run("jsontext_stream", func(b *testing.B) {
		for _, size := range redactSizes[1:] {
			b.Run(size.name, func(b *testing.B) {
				in := mustMarshal(NewPaymentEvent(size.items))
				r := Redactor{Replacements: SensitiveFields()}
				if err := r.Redact(io.Discard, byteReader(in)); err != nil {
					b.Fatalf("Redact: %v", err)
				}
				b.SetBytes(int64(len(in)))
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					if err := r.Redact(io.Discard, byteReader(in)); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	})
}

// The two pointer-building benchmarks below explain the shape of the redactor.
//
// The walk visits every value position in the document and has to know the JSON
// pointer of each one. Building that pointer with jsontext.Pointer.AppendToken
// is the readable way and allocates a string every time. Appending into a
// reused buffer does not. On the 512-item webhook that is the difference
// between roughly eight thousand allocations and one hundred, so the redactor
// keeps a buffer and the standard library call is used only as a test oracle.
//
//	BenchmarkPointerAppendToken
//	BenchmarkAppendPointerToken

// BenchmarkPointerAppendToken measures the standard library call the redactor
// deliberately does not use on the hot path.
func BenchmarkPointerAppendToken(b *testing.B) {
	var at jsontext.Pointer = "/payment_method/card"
	b.ReportAllocs()
	for b.Loop() {
		sinkPointer = at.AppendToken("number")
	}
}

// BenchmarkAppendPointerToken measures the buffer version that replaced it.
func BenchmarkAppendPointerToken(b *testing.B) {
	buf := make([]byte, 0, 128)
	b.ReportAllocs()
	for b.Loop() {
		buf = append(buf[:0], "/payment_method/card"...)
		buf = appendPointerToken(buf, "number")
		sink = len(buf)
	}
}

// Sinks, so the compiler cannot delete the work.
var (
	sink        int
	sinkPointer jsontext.Pointer
)
