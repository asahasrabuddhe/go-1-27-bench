package compare

import (
	"strconv"
	"testing"
)

// sink keeps every allocated buffer and message reachable for the
// duration of the benchmark run. Without it the compiler can prove the
// allocation in each loop iteration is dead and either skip the
// allocation entirely or let escape analysis keep it on the stack, which
// would make the benchmark measure nothing.
var (
	sinkFrame   []byte
	sinkMessage *message
)

// BenchmarkAllocSweep is the allocation size sweep called for in the
// companion brief: 8, 16, 24, 32, 48, 64, 80, 96, 128, 160, 192, 256
// bytes, run with -benchmem so allocs/op and B/op are reported alongside
// (worthless, contention-sensitive) ns/op.
//
// This benchmark allocates a single []byte per iteration and nothing
// else, so it is the most direct probe of the allocator's small-object
// path. Compare its allocs/op and B/op across:
//
//	GOTOOLCHAIN=local go1.26.5 test -run='^$' -bench=. -benchmem ./...
//	GOTOOLCHAIN=local go1.27rc1 test -run='^$' -bench=. -benchmem ./...
//	GOTOOLCHAIN=local GOEXPERIMENT=nosizespecializedmalloc go1.27rc1 test -run='^$' -bench=. -benchmem ./...
//
// allocs/op is expected to read exactly 1 for every size in the sweep on
// all three: the sweep never changes the *number* of allocations, only
// what the allocator does internally to service each one. Any timing
// difference lives in ns/op, which this repository deliberately does not
// record in Phase A. See NOTES.md.
func BenchmarkAllocSweep(b *testing.B) {
	for _, size := range sweepSizes {
		b.Run(sizeName(size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkFrame = newFrame(size)
			}
		})
	}
}

// BenchmarkDecodeMessageSweep runs the same size sweep through
// decodeMessage instead of newFrame, so the results directory also
// carries a two-allocation-per-op shape (the *message plus its payload)
// next to the single-allocation newFrame shape. allocs/op is expected to
// read exactly 2 for every size across all three toolchain variants.
func BenchmarkDecodeMessageSweep(b *testing.B) {
	for _, size := range sweepSizes {
		b.Run(sizeName(size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkMessage = decodeMessage(uint64(i), kindEvent, size)
			}
		})
	}
}

// sizeName renders a sweep size as a benchmark sub-name, e.g. 24 -> "24B".
// Kept as a named helper so every b.Run call in this file names its
// subtests identically to the sub-tests in frame_test.go and
// message_test.go, which makes matching a benchmark name in results/
// back to its correctness test unambiguous.
func sizeName(size int) string {
	return strconv.Itoa(size) + "B"
}
