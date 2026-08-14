package compare

// newFrame allocates a fresh buffer of size bytes.
//
// This is the shape of allocation a connection handler makes once per
// inbound wire frame, for example:
//
//	frameLen := readLengthPrefix(conn)
//	buf := newFrame(frameLen)
//	if _, err := io.ReadFull(conn, buf); err != nil {
//	    return err
//	}
//
// It is intentionally the simplest possible allocation: one make call,
// nothing else on the heap. That makes it the cleanest probe for the
// allocator's small-object fast path, which is what
// GOEXPERIMENT=nosizespecializedmalloc turns off in go1.27rc1.
func newFrame(size int) []byte {
	return make([]byte, size)
}
