package compare

// messageKind labels the kind of message decodeMessage produced. It exists
// so the benchmark and its tests exercise a struct with more than one
// field of interest, rather than a single-field wrapper around []byte.
type messageKind uint8

const (
	kindEvent messageKind = iota
	kindHeartbeat
)

// message is a small, fixed-layout struct paired with a variable-size
// payload: the shape of object a typical RPC or pub/sub client decodes
// once per inbound message.
type message struct {
	seq     uint64
	kind    messageKind
	payload []byte
}

// decodeMessage allocates a *message with a payload of the given size.
//
// Unlike newFrame, this allocates twice per call: the message struct
// itself (which escapes because it is returned by pointer) and its
// payload slice. That is deliberate. A frame buffer alone is the cleanest
// probe for the allocator's size-class fast path; a decoded message is
// closer to what real handler code actually allocates, so the sweep
// carries both shapes rather than only the synthetic one.
func decodeMessage(seq uint64, kind messageKind, payloadSize int) *message {
	return &message{
		seq:     seq,
		kind:    kind,
		payload: make([]byte, payloadSize),
	}
}
