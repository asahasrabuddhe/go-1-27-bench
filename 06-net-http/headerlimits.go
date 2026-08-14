package nethttp

import (
	"net/http"
	"net/http/httptest"
)

// ---------------------------------------------------------------------------
// The finding
//
// This directory's brief asked for a server rejecting a request via a field
// called MaxHeaderValueCount. That field does not exist anywhere in
// go1.27rc1: grepping the entire GOROOT for the literal string
// "MaxHeaderValueCount" returns nothing, it is not in api/go1.27.txt, and it
// is not in net/http, net/textproto, or the bundled net/http/internal/http2.
// See NOTES.md for the exact commands run to establish that.
//
// What actually limits request headers in go1.27rc1, unchanged from long
// before this release, is [http.Server.MaxHeaderBytes]: a total BYTE budget
// across the request line and every header key and value combined, not a
// count of values. It is enforced in the http.Server's connection reader
// (src/net/http/server.go, initialReadLimitSize, wired to a LimitReader
// around the buffered reader used to parse the request), and a request that
// exceeds it never reaches a handler: the connection reader returns
// errTooLarge, and the server writes a fixed "431 Request Header Fields Too
// Large" response and closes the connection
// (src/net/http/server.go:2059).
// ---------------------------------------------------------------------------

// HeaderLimitGateway is a running HTTP/1 test server with a deliberately
// small [http.Server.MaxHeaderBytes] budget, standing in for an API gateway
// that caps header size to stop a misbehaving or hostile client from tying up
// server memory with an oversized header set (a runaway trace-context header
// injected by a chain of proxies is a realistic way for this to happen by
// accident, not just under attack).
type HeaderLimitGateway struct {
	Server *httptest.Server
}

// StartHeaderLimitGateway starts an HTTP/1 test server whose MaxHeaderBytes
// is capped at maxHeaderBytes, serving handler for any request that gets past
// that budget.
func StartHeaderLimitGateway(maxHeaderBytes int, handler http.Handler) *HeaderLimitGateway {
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.MaxHeaderBytes = maxHeaderBytes
	srv.Start()
	return &HeaderLimitGateway{Server: srv}
}

// Close shuts the gateway down.
func (g *HeaderLimitGateway) Close() { g.Server.Close() }

// URL is the base URL clients should dial.
func (g *HeaderLimitGateway) URL() string { return g.Server.URL }

// AcceptedHandler is the handler [StartHeaderLimitGateway] runs for any
// request that made it past the MaxHeaderBytes budget. It exists to prove the
// negative as well as the positive: a within-budget request must actually
// reach the handler and get a normal response, not merely avoid a 431.
var AcceptedHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Handler-Reached", "true")
	w.WriteHeader(http.StatusOK)
})
