package compare

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

// The benchmarks in this file are the ones `make bench-json` runs, once under
// go1.26.5 and once under go1.27rc1. Every one of them calls only the v1
// encoding/json API. The point is not that the API changed, it did not: the
// point is that the implementation behind it did, and these measure whether
// that shows up for code that was never touched.
//
// Benchmark names, for looking up in results/:
//
//	BenchmarkMarshal/status_flat
//	BenchmarkMarshal/config_nested
//	BenchmarkMarshal/logbatch_array
//	BenchmarkUnmarshalStruct/status_flat
//	BenchmarkUnmarshalStruct/config_nested
//	BenchmarkUnmarshalStruct/logbatch_array
//	BenchmarkUnmarshalAny/status_flat
//	BenchmarkUnmarshalAny/config_nested
//	BenchmarkUnmarshalAny/logbatch_array
//	BenchmarkEncoderStream/logbatch_array
//	BenchmarkDecoderStream/logbatch_array

// marshalCase pairs a shape name with a value to encode.
type marshalCase struct {
	name  string
	value any
}

// marshalCases is built per benchmark run rather than at package level, because
// the values are pointers into freshly built payloads and a benchmark should
// not share mutable state with its neighbours.
func marshalCases() []marshalCase {
	status := NewServiceStatus()
	config := NewDeploymentConfig()
	batch := NewLogBatch(LogBatchEntries)
	return []marshalCase{
		{"status_flat", status},
		{"config_nested", config},
		{"logbatch_array", batch},
	}
}

// BenchmarkMarshal measures json.Marshal across the three payload shapes.
func BenchmarkMarshal(b *testing.B) {
	for _, tc := range marshalCases() {
		b.Run(tc.name, func(b *testing.B) {
			// Encode once outside the loop so a failure is reported as a
			// benchmark error rather than as a suspiciously fast result.
			if _, err := json.Marshal(tc.value); err != nil {
				b.Fatalf("Marshal: %v", err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				out, err := json.Marshal(tc.value)
				if err != nil {
					b.Fatal(err)
				}
				// Keep the result live so the compiler cannot elide the call.
				sink = len(out)
			}
		})
	}
}

// unmarshalCase pairs a shape name with encoded bytes and a factory for the
// destination type. The factory allocates a fresh destination each iteration,
// which is what real decoding code does.
type unmarshalCase struct {
	name string
	data []byte
	dst  func() any
}

func unmarshalCases() []unmarshalCase {
	return []unmarshalCase{
		{"status_flat", StatusJSON, func() any { return new(ServiceStatus) }},
		{"config_nested", ConfigJSON, func() any { return new(DeploymentConfig) }},
		{"logbatch_array", LogBatchJSON, func() any { return new(LogBatch) }},
	}
}

// BenchmarkUnmarshalStruct decodes into concrete Go structs, the path most
// production code takes.
func BenchmarkUnmarshalStruct(b *testing.B) {
	for _, tc := range unmarshalCases() {
		b.Run(tc.name, func(b *testing.B) {
			if err := json.Unmarshal(tc.data, tc.dst()); err != nil {
				b.Fatalf("Unmarshal: %v", err)
			}
			b.SetBytes(int64(len(tc.data)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				dst := tc.dst()
				if err := json.Unmarshal(tc.data, dst); err != nil {
					b.Fatal(err)
				}
				sinkAny = dst
			}
		})
	}
}

// BenchmarkUnmarshalAny decodes into `any`, which produces map[string]any and
// []any all the way down. This is the allocation-heaviest decode path and the
// one most middleware and generic proxies use, so it is worth measuring
// separately from the struct path.
func BenchmarkUnmarshalAny(b *testing.B) {
	for _, tc := range unmarshalCases() {
		b.Run(tc.name, func(b *testing.B) {
			var probe any
			if err := json.Unmarshal(tc.data, &probe); err != nil {
				b.Fatalf("Unmarshal: %v", err)
			}
			b.SetBytes(int64(len(tc.data)))
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				var dst any
				if err := json.Unmarshal(tc.data, &dst); err != nil {
					b.Fatal(err)
				}
				sinkAny = dst
			}
		})
	}
}

// streamDocuments is how many log batches the streaming benchmarks push through
// one Encoder or Decoder. Reusing a single coder across several documents is
// the case the v2 engine is built around, so it deserves its own measurement
// rather than being folded into the one-shot Marshal numbers.
const streamDocuments = 8

// BenchmarkEncoderStream writes several documents through one json.Encoder into
// a reused buffer, so the measurement is the encoder rather than allocation of
// the output slice.
func BenchmarkEncoderStream(b *testing.B) {
	batch := NewLogBatch(LogBatchEntries)
	b.Run("logbatch_array", func(b *testing.B) {
		var buf bytes.Buffer
		buf.Grow(len(LogBatchJSON)*streamDocuments + 64)
		b.SetBytes(int64(len(LogBatchJSON)) * streamDocuments)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			buf.Reset()
			enc := json.NewEncoder(&buf)
			for range streamDocuments {
				if err := enc.Encode(batch); err != nil {
					b.Fatal(err)
				}
			}
			sink = buf.Len()
		}
	})
}

// BenchmarkDecoderStream reads several concatenated documents through one
// json.Decoder, the shape of a newline-delimited ingest endpoint.
func BenchmarkDecoderStream(b *testing.B) {
	stream := RepeatedLogBatchJSON(streamDocuments)
	b.Run("logbatch_array", func(b *testing.B) {
		b.SetBytes(int64(len(stream)))
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			dec := json.NewDecoder(bytes.NewReader(stream))
			for {
				var batch LogBatch
				err := dec.Decode(&batch)
				if err == io.EOF {
					break
				}
				if err != nil {
					b.Fatal(err)
				}
				sink = len(batch.Entries)
			}
		}
	})
}

// Sinks. Assigning results to package-level variables stops the compiler from
// proving the work is dead and deleting it, which would turn every benchmark
// into a measurement of an empty loop.
var (
	sink    int
	sinkAny any
)
