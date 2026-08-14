// Package compare hosts the allocation size sweep used to compare Go
// 1.26.5 against go1.27rc1, with and without GOEXPERIMENT=nosizespecializedmalloc.
//
// This file is tested first: newFrame is the allocation primitive the
// benchmarks in alloc_test.go exercise, so its correctness is pinned down
// here before any benchmark touches it.
package compare

import (
	"bytes"
	"strconv"
	"testing"
)

// sweepSizes is the allocation size sweep called for in the companion
// brief: 8, 16, 24, 32, 48, 64, 80, 96, 128, 160, 192, 256 bytes. It is
// shared between the correctness tests and the benchmarks so the two never
// drift apart.
var sweepSizes = []int{8, 16, 24, 32, 48, 64, 80, 96, 128, 160, 192, 256}

// TestNewFrame checks that newFrame, the buffer allocator the sweep
// benchmark drives, returns a buffer of exactly the requested size for
// every size in the sweep, and that the buffer is genuinely writable and
// independent of any other buffer newFrame has returned. This mirrors the
// real use of newFrame: allocating a fresh buffer per inbound wire frame,
// for example inside io.ReadFull(conn, newFrame(frameLen)).
func TestNewFrame(t *testing.T) {
	for _, size := range sweepSizes {
		size := size
		t.Run(strconv.Itoa(size)+"B", func(t *testing.T) {
			buf := newFrame(size)
			if len(buf) != size {
				t.Fatalf("newFrame(%d): len = %d, want %d", size, len(buf), size)
			}
			if cap(buf) < size {
				t.Fatalf("newFrame(%d): cap = %d, want >= %d", size, cap(buf), size)
			}
			// Fill the buffer with a distinct pattern and verify every
			// byte took the write, so we know this is a real, addressable
			// allocation rather than a length-zero alias into something
			// shared.
			for i := range buf {
				buf[i] = byte(i)
			}
			for i, b := range buf {
				if b != byte(i) {
					t.Fatalf("newFrame(%d): byte %d = %d, want %d", size, i, b, byte(i))
				}
			}
		})
	}
}

// TestNewFrameIndependent verifies that two frames allocated back to back
// do not alias. A size-specialized allocator packs same-size objects into
// shared spans; that packing must never let a write to one frame bleed
// into another.
func TestNewFrameIndependent(t *testing.T) {
	for _, size := range sweepSizes {
		size := size
		t.Run(strconv.Itoa(size)+"B", func(t *testing.T) {
			a := newFrame(size)
			b := newFrame(size)
			for i := range a {
				a[i] = 0xAA
			}
			for i := range b {
				b[i] = 0xBB
			}
			if !bytes.Equal(a, bytes.Repeat([]byte{0xAA}, size)) {
				t.Fatalf("frame a corrupted after writing frame b (size %d)", size)
			}
			if !bytes.Equal(b, bytes.Repeat([]byte{0xBB}, size)) {
				t.Fatalf("frame b corrupted after writing frame a (size %d)", size)
			}
		})
	}
}
