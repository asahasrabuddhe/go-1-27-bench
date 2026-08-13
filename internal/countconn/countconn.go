// Package countconn provides net.Conn and net.Listener wrappers that count
// the bytes crossing them.
//
// Two directories in this repository need to prove a claim about bytes on the
// wire rather than assert it:
//
//   - 05-mldsa measures how many bytes an ML-DSA TLS 1.3 handshake costs
//     against an ECDSA P-256 handshake.
//   - 06-net-http proves that an HTTP/1 client reused a connection, by showing
//     that a second request opened no new connection.
//
// Both needs are the same need, so the wrapper lives here once rather than
// being reimplemented in each directory.
package countconn

import (
	"net"
	"sync"
	"sync/atomic"
)

// Conn wraps a net.Conn and counts bytes read from and written to it.
//
// The counters are atomic because crypto/tls and net/http both read and write
// from separate goroutines during a handshake, so Read and Write can run
// concurrently on the same Conn.
type Conn struct {
	net.Conn

	read    atomic.Int64
	written atomic.Int64
}

// NewConn wraps c. The returned Conn counts every byte that crosses it from
// this point on; bytes already exchanged on c are not counted.
func NewConn(c net.Conn) *Conn {
	return &Conn{Conn: c}
}

func (c *Conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	// Count what was actually delivered. Read may return n > 0 alongside a
	// non-nil error, and those bytes did cross the wire, so they count.
	c.read.Add(int64(n))
	return n, err
}

func (c *Conn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.written.Add(int64(n))
	return n, err
}

// BytesRead returns the number of bytes read through this Conn so far.
func (c *Conn) BytesRead() int64 { return c.read.Load() }

// BytesWritten returns the number of bytes written through this Conn so far.
func (c *Conn) BytesWritten() int64 { return c.written.Load() }

// Total returns the sum of bytes read and written.
//
// For a handshake measurement taken from one side of the connection, this is
// the full cost of the handshake in both directions.
func (c *Conn) Total() int64 { return c.read.Load() + c.written.Load() }

// Reset zeroes both counters.
//
// This is how a caller separates handshake bytes from application bytes:
// complete the handshake, call Reset, then send the request.
func (c *Conn) Reset() {
	c.read.Store(0)
	c.written.Store(0)
}

// Listener wraps a net.Listener and records every connection it accepts.
//
// 06-net-http uses the accepted-connection count to prove connection reuse:
// if a client issues three requests and the Listener accepted one connection,
// the client reused it. Asserting reuse from client-side state would only test
// what the client believes, not what the server saw.
type Listener struct {
	net.Listener

	mu    sync.Mutex
	conns []*Conn
}

// NewListener wraps l.
func NewListener(l net.Listener) *Listener {
	return &Listener{Listener: l}
}

func (l *Listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	wrapped := NewConn(c)

	l.mu.Lock()
	l.conns = append(l.conns, wrapped)
	l.mu.Unlock()

	return wrapped, nil
}

// AcceptedCount returns how many connections this Listener has accepted.
func (l *Listener) AcceptedCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.conns)
}

// Conns returns a snapshot of the connections accepted so far.
//
// The returned slice is a copy, so the caller may range over it while the
// Listener continues accepting. The *Conn values are shared, and their
// counters stay live.
func (l *Listener) Conns() []*Conn {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*Conn(nil), l.conns...)
}

// TotalBytes returns the sum of bytes read and written across every
// connection this Listener has accepted.
func (l *Listener) TotalBytes() int64 {
	var total int64
	for _, c := range l.Conns() {
		total += c.Total()
	}
	return total
}
