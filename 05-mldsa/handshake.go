package pqsign

import (
	"context"
	"crypto"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/internal/countconn"
)

// verifyTime is a fixed point inside every generated certificate's validity
// window (see CertNotBefore and CertNotAfter in certs.go). The handshake
// client pins its clock to this instant rather than trusting time.Now, so a
// handshake here does not depend on the wall clock of the machine running the
// test relative to the certificates' pinned validity window.
var verifyTime = CertNotBefore.Add(24 * time.Hour)

// recordingSigner wraps a crypto.Signer and records how it was called during
// the handshake: how many times, with what hash function (0 means direct
// signing, the ML-DSA case), and over how many bytes. This is what lets
// TestHandshakeNegotiatesMLDSA prove the server's key was actually used to
// produce the CertificateVerify signature, not merely offered.
type recordingSigner struct {
	crypto.Signer

	calls atomic.Int64

	mu         sync.Mutex
	lastHash   crypto.Hash
	lastMsgLen int
	lastSigLen int
}

func (s *recordingSigner) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	s.calls.Add(1)
	sig, err := s.Signer.Sign(rand, digest, opts)

	s.mu.Lock()
	s.lastHash = opts.HashFunc()
	s.lastMsgLen = len(digest)
	if err == nil {
		s.lastSigLen = len(sig)
	}
	s.mu.Unlock()

	return sig, err
}

func (s *recordingSigner) snapshot() (hash crypto.Hash, msgLen, sigLen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastHash, s.lastMsgLen, s.lastSigLen
}

// HandshakeResult is everything one call to RunHandshake, RunHandshakeWith or
// RunHandshakeAtVersion observed about a single TLS 1.3 handshake.
type HandshakeResult struct {
	// Version is the negotiated TLS version, read from ConnectionState.
	Version uint16
	// CipherSuite is the negotiated AEAD suite, read from ConnectionState.
	CipherSuite uint16
	// CurveID is the negotiated key exchange group, read from ConnectionState.
	CurveID tls.CurveID

	// NegotiatedSignatureScheme is the scheme selected for CertificateVerify.
	// crypto/tls does not put this on ConnectionState, so it is derived: it
	// equals ServerAllowed[0], which is sound only because the server was
	// constrained to a single scheme and the handshake completed, so nothing
	// else could have been chosen. It is left zero when the server was
	// allowed more than one scheme.
	NegotiatedSignatureScheme tls.SignatureScheme
	// ClientOffered is the signature_algorithms list the client sent, read
	// from the ClientHelloInfo the server's GetCertificate callback received.
	ClientOffered []tls.SignatureScheme
	// ServerAllowed is the list the server's certificate was constrained to.
	ServerAllowed []tls.SignatureScheme

	// SignerCalls is how many times the server's private key was asked to
	// sign. A successful handshake should ask exactly once, for
	// CertificateVerify.
	SignerCalls int
	// SignerHashFunc is the crypto.Hash passed to the key's Sign method on its
	// last call. Zero means direct signing: the full message, not a digest.
	SignerHashFunc crypto.Hash
	// SignerMessageLen is the length in bytes of what was actually handed to
	// Sign on its last call.
	SignerMessageLen int
	// SignatureBytes is the length of the signature Sign produced.
	SignatureBytes int

	// PeerCertificates is how many certificates the client received, read
	// from ConnectionState.
	PeerCertificates int
	// LeafDERBytes is the DER size of the leaf certificate alone.
	LeafDERBytes int
	// ServedChainBytes is the DER size of leaf plus intermediate, the
	// Certificate message payload before TLS record framing.
	ServedChainBytes int

	// BytesWritten, BytesRead and BytesTotal are measured with
	// internal/countconn on the client's raw TCP connection, reset right
	// after the handshake completes. They cover the handshake only: the
	// ClientHello through Finished, nothing sent afterwards.
	BytesWritten int64
	BytesRead    int64
	BytesTotal   int64
	// AppBytesTotal is measured the same way, after countconn.Conn.Reset, over
	// one small application-data round trip following the handshake. It shows
	// that the handshake cost, not steady-state traffic, is where ML-DSA's
	// size difference against ECDSA lives.
	AppBytesTotal int64
}

// RunHandshake runs a TLS 1.3 handshake over loopback TCP with chain's leaf
// certificate, constraining the server to the single signature scheme
// chain.Kind implies.
func RunHandshake(chain *Chain) (*HandshakeResult, error) {
	return runHandshake(chain, []tls.SignatureScheme{chain.Kind.SignatureScheme()}, tls.VersionTLS13, tls.VersionTLS13)
}

// RunHandshakeWith runs the same handshake but constrains the server's
// certificate to an arbitrary signature scheme list, allowing a test to force
// a scheme the key cannot actually produce and observe the resulting failure.
func RunHandshakeWith(chain *Chain, allow []tls.SignatureScheme) (*HandshakeResult, error) {
	return runHandshake(chain, allow, tls.VersionTLS13, tls.VersionTLS13)
}

// RunHandshakeAtVersion pins both sides of the handshake to a single TLS
// version, so a test can show that an ML-DSA certificate cannot authenticate
// a connection below TLS 1.3.
func RunHandshakeAtVersion(chain *Chain, version uint16) (*HandshakeResult, error) {
	return runHandshake(chain, []tls.SignatureScheme{chain.Kind.SignatureScheme()}, version, version)
}

func runHandshake(chain *Chain, allow []tls.SignatureScheme, minVersion, maxVersion uint16) (*HandshakeResult, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("pqsign: listen: %w", err)
	}
	// The shared countconn.Listener is used on the server side so the same
	// wrapper this repository standardises on for connection-count and
	// byte-count proofs is exercised here too, even though this directory's
	// measured byte counts are taken from the client side. See NOTES.md for
	// why the client side is the one recorded.
	cln := countconn.NewListener(ln)
	defer cln.Close()

	signer := &recordingSigner{Signer: chain.LeafKey}
	serverCert := tls.Certificate{
		Certificate:                  chain.ServedChainDER(),
		PrivateKey:                   signer,
		Leaf:                         chain.Leaf,
		SupportedSignatureAlgorithms: allow,
	}

	var offeredMu sync.Mutex
	var clientOffered []tls.SignatureScheme

	serverConfig := &tls.Config{
		MinVersion: minVersion,
		MaxVersion: maxVersion,
		Time:       func() time.Time { return verifyTime },
		GetCertificate: func(chi *tls.ClientHelloInfo) (*tls.Certificate, error) {
			offeredMu.Lock()
			clientOffered = append([]tls.SignatureScheme(nil), chi.SignatureSchemes...)
			offeredMu.Unlock()
			return &serverCert, nil
		},
	}

	serverErrCh := make(chan error, 1)
	go func() {
		conn, err := cln.Accept()
		if err != nil {
			serverErrCh <- fmt.Errorf("accept: %w", err)
			return
		}
		defer conn.Close()

		tlsConn := tls.Server(conn, serverConfig)
		if err := tlsConn.HandshakeContext(context.Background()); err != nil {
			serverErrCh <- fmt.Errorf("server handshake: %w", err)
			return
		}

		// Echo one small application message so AppBytesTotal reflects real
		// post-handshake traffic rather than nothing at all.
		buf := make([]byte, 64)
		n, err := tlsConn.Read(buf)
		if err != nil && !errors.Is(err, io.EOF) {
			serverErrCh <- fmt.Errorf("server read: %w", err)
			return
		}
		if n > 0 {
			if _, err := tlsConn.Write(buf[:n]); err != nil {
				serverErrCh <- fmt.Errorf("server write: %w", err)
				return
			}
		}
		serverErrCh <- nil
	}()

	rawConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return nil, fmt.Errorf("pqsign: dial: %w", err)
	}
	cconn := countconn.NewConn(rawConn)

	clientConfig := &tls.Config{
		RootCAs:    chain.RootPool(),
		ServerName: "localhost",
		MinVersion: minVersion,
		MaxVersion: maxVersion,
		Time:       func() time.Time { return verifyTime },
	}

	tlsClient := tls.Client(cconn, clientConfig)
	if err := tlsClient.HandshakeContext(context.Background()); err != nil {
		rawConn.Close()
		<-serverErrCh // avoid leaking the server goroutine
		return nil, err
	}

	cs := tlsClient.ConnectionState()

	handshakeWritten := cconn.BytesWritten()
	handshakeRead := cconn.BytesRead()
	handshakeTotal := cconn.Total()

	cconn.Reset()

	ping := []byte("ping-pq-handshake-probe")
	if _, err := tlsClient.Write(ping); err != nil {
		tlsClient.Close()
		return nil, fmt.Errorf("pqsign: client write: %w", err)
	}
	pong := make([]byte, len(ping))
	if _, err := io.ReadFull(tlsClient, pong); err != nil {
		tlsClient.Close()
		return nil, fmt.Errorf("pqsign: client read: %w", err)
	}
	appTotal := cconn.Total()

	tlsClient.Close()
	if err := <-serverErrCh; err != nil {
		return nil, fmt.Errorf("pqsign: %w", err)
	}

	offeredMu.Lock()
	offered := clientOffered
	offeredMu.Unlock()

	hash, msgLen, sigLen := signer.snapshot()

	var negotiated tls.SignatureScheme
	if len(allow) == 1 {
		negotiated = allow[0]
	}

	return &HandshakeResult{
		Version:                   cs.Version,
		CipherSuite:               cs.CipherSuite,
		CurveID:                   cs.CurveID,
		NegotiatedSignatureScheme: negotiated,
		ClientOffered:             offered,
		ServerAllowed:             allow,
		SignerCalls:               int(signer.calls.Load()),
		SignerHashFunc:            hash,
		SignerMessageLen:          msgLen,
		SignatureBytes:            sigLen,
		PeerCertificates:          len(cs.PeerCertificates),
		LeafDERBytes:              len(chain.LeafDER),
		ServedChainBytes:          chain.ServedChainSize(),
		BytesWritten:              handshakeWritten,
		BytesRead:                 handshakeRead,
		BytesTotal:                handshakeTotal,
		AppBytesTotal:             appTotal,
	}, nil
}
