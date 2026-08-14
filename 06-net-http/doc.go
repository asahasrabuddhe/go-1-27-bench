// Package nethttp holds the net/http examples for the Go 1.27 series.
//
// Three things are demonstrated here, each against go1.27rc1:
//
//  1. RFC 9218 client priority on an HTTP/2 server, and the same server with
//     [net/http.Server.DisableClientPriority] set. See priority.go.
//  2. The HTTP/1 transport draining an unread response body when the caller
//     closes it, which lets the connection go back into the idle pool. Reuse is
//     proved server-side with a counting listener, not asserted client-side.
//     See drain.go.
//  3. What actually limits request headers in go1.27rc1. See headerlimits.go.
//
// Item 3 does not go the way the brief for this directory expected. There is no
// MaxHeaderValueCount anywhere in the go1.27rc1 distribution. NOTES.md records
// the search that established that, and headerlimits_test.go asserts it so the
// claim stays honest if the field ever lands.
package nethttp
