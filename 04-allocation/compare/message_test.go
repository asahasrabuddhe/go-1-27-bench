package compare

import (
	"strconv"
	"testing"
)

// TestDecodeMessage pins down decodeMessage, the second allocation shape
// the sweep exercises: a small fixed-layout struct with a variable-size
// payload, which is what a typical RPC or pub/sub client allocates once
// per inbound message. Unlike newFrame this allocates twice per call (the
// *message and its payload slice), which is deliberate: real decode loops
// rarely allocate a bare buffer and nothing else.
func TestDecodeMessage(t *testing.T) {
	for _, size := range sweepSizes {
		size := size
		t.Run(strconv.Itoa(size)+"B", func(t *testing.T) {
			msg := decodeMessage(42, kindEvent, size)
			if msg == nil {
				t.Fatalf("decodeMessage(_, _, %d) returned nil", size)
			}
			if msg.seq != 42 {
				t.Fatalf("msg.seq = %d, want 42", msg.seq)
			}
			if msg.kind != kindEvent {
				t.Fatalf("msg.kind = %d, want %d", msg.kind, kindEvent)
			}
			if len(msg.payload) != size {
				t.Fatalf("len(msg.payload) = %d, want %d", len(msg.payload), size)
			}
		})
	}
}

// TestDecodeMessageSequenceIndependent checks that messages decoded back
// to back keep independent sequence numbers and payloads, the same
// non-aliasing property TestNewFrameIndependent checks for raw buffers.
func TestDecodeMessageSequenceIndependent(t *testing.T) {
	first := decodeMessage(1, kindEvent, 32)
	second := decodeMessage(2, kindHeartbeat, 32)

	first.payload[0] = 0x01
	second.payload[0] = 0x02

	if first.seq != 1 || second.seq != 2 {
		t.Fatalf("sequence numbers got mixed up: first=%d second=%d", first.seq, second.seq)
	}
	if first.kind != kindEvent || second.kind != kindHeartbeat {
		t.Fatalf("kinds got mixed up: first=%d second=%d", first.kind, second.kind)
	}
	if first.payload[0] != 0x01 {
		t.Fatalf("first.payload[0] = %#x, want 0x01 (overwritten by second)", first.payload[0])
	}
	if second.payload[0] != 0x02 {
		t.Fatalf("second.payload[0] = %#x, want 0x02", second.payload[0])
	}
}
