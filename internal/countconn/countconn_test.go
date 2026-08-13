package countconn_test

import (
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/asahasrabuddhe/go-1-27-bench/internal/countconn"
)

// TestConnCounts drives a real net.Pipe through a set of exchanges and checks
// that the counters match the bytes actually moved.
func TestConnCounts(t *testing.T) {
	tests := []struct {
		name        string
		clientSends [][]byte
		serverSends [][]byte
		wantWritten int64
		wantRead    int64
	}{
		{
			name:        "single request no response",
			clientSends: [][]byte{[]byte("GET /health HTTP/1.1\r\n\r\n")},
			wantWritten: 24,
		},
		{
			name:        "request and response",
			clientSends: [][]byte{[]byte("PING")},
			serverSends: [][]byte{[]byte("PONG")},
			wantWritten: 4,
			wantRead:    4,
		},
		{
			name: "multiple writes accumulate",
			clientSends: [][]byte{
				[]byte("chunk-one"),
				[]byte("chunk-two"),
				[]byte("chunk-three"),
			},
			wantWritten: 29,
		},
		{
			name:        "empty write counts nothing",
			clientSends: [][]byte{{}},
			wantWritten: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clientRaw, serverRaw := net.Pipe()
			client := countconn.NewConn(clientRaw)

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer serverRaw.Close()

				// Drain everything the client sends.
				for range tc.clientSends {
					buf := make([]byte, 4096)
					if _, err := serverRaw.Read(buf); err != nil {
						return
					}
				}
				for _, msg := range tc.serverSends {
					if _, err := serverRaw.Write(msg); err != nil {
						return
					}
				}
			}()

			for _, msg := range tc.clientSends {
				if len(msg) == 0 {
					// net.Pipe blocks on a zero-length write until the peer
					// reads, and the peer loop above expects one read per
					// send, so write it directly and skip the pipe round trip.
					if _, err := client.Write(msg); err != nil {
						t.Fatalf("write: %v", err)
					}
					continue
				}
				if _, err := client.Write(msg); err != nil {
					t.Fatalf("write %q: %v", msg, err)
				}
			}

			for range tc.serverSends {
				buf := make([]byte, 4096)
				if _, err := client.Read(buf); err != nil && !errors.Is(err, io.EOF) {
					t.Fatalf("read: %v", err)
				}
			}

			client.Close()
			wg.Wait()

			if got := client.BytesWritten(); got != tc.wantWritten {
				t.Errorf("BytesWritten() = %d, want %d", got, tc.wantWritten)
			}
			if got := client.BytesRead(); got != tc.wantRead {
				t.Errorf("BytesRead() = %d, want %d", got, tc.wantRead)
			}
			if got, want := client.Total(), tc.wantWritten+tc.wantRead; got != want {
				t.Errorf("Total() = %d, want %d", got, want)
			}
		})
	}
}

// TestConnReset checks that Reset zeroes the counters, which is how callers
// separate handshake bytes from application bytes.
func TestConnReset(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	defer clientRaw.Close()
	defer serverRaw.Close()

	client := countconn.NewConn(clientRaw)

	go func() {
		buf := make([]byte, 64)
		serverRaw.Read(buf)
	}()

	if _, err := client.Write([]byte("handshake")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := client.BytesWritten(); got != 9 {
		t.Fatalf("before Reset: BytesWritten() = %d, want 9", got)
	}

	client.Reset()

	if got := client.Total(); got != 0 {
		t.Errorf("after Reset: Total() = %d, want 0", got)
	}
}

// TestListenerCountsConnections is the check that 06-net-http relies on to
// prove connection reuse from the server side.
func TestListenerCountsConnections(t *testing.T) {
	tests := []struct {
		name      string
		dialTimes int
	}{
		{name: "one connection", dialTimes: 1},
		{name: "three connections", dialTimes: 3},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			l := countconn.NewListener(raw)
			defer l.Close()

			accepted := make(chan struct{}, tc.dialTimes)
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					accepted <- struct{}{}
					// Hold the connection open; closing here would race the
					// counter reads below.
					defer c.Close()
				}
			}()

			var dialed []net.Conn
			for i := 0; i < tc.dialTimes; i++ {
				c, err := net.Dial("tcp", l.Addr().String())
				if err != nil {
					t.Fatalf("dial %d: %v", i, err)
				}
				dialed = append(dialed, c)
			}
			defer func() {
				for _, c := range dialed {
					c.Close()
				}
			}()

			for i := 0; i < tc.dialTimes; i++ {
				<-accepted
			}

			if got := l.AcceptedCount(); got != tc.dialTimes {
				t.Errorf("AcceptedCount() = %d, want %d", got, tc.dialTimes)
			}
			if got := len(l.Conns()); got != tc.dialTimes {
				t.Errorf("len(Conns()) = %d, want %d", got, tc.dialTimes)
			}
		})
	}
}
