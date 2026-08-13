// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

package leaks

import (
	"errors"
	"sync"
	"time"
)

// inflight is a process-wide registry of requests waiting on a backend reply,
// keyed by correlation ID. A multiplexed transport needs one: the goroutine
// reading the socket has only a correlation ID to work with and has to find the
// channel to deliver the reply on. An operations endpoint renders the same map
// so on-call engineers can see what a stuck process is waiting for.
//
// Registries like this one are ordinary. This one is also the reason the leak
// below is invisible to the go1.27 goroutineleak profile: it is a package-level
// variable, so it is a GC root, so every response channel it still holds is
// marked, so every goroutine blocked on one of those channels is classified as
// maybe-runnable rather than leaked.
var inflight = struct {
	mu sync.Mutex
	m  map[string]chan Response
}{
	m: make(map[string]chan Response),
}

// Request is an outbound call to a backend.
type Request struct {
	CorrelationID string
	Method        string
	Path          string
}

// Response is what a backend hands back.
type Response struct {
	Status int
	Body   string
}

// ErrBackendUnavailable is what the transport reports when it cannot reach the
// backend at all.
var ErrBackendUnavailable = errors.New("dispatcher: backend unavailable")

// Dispatcher sends a request to a backend and waits for the reply on a
// per-request channel registered in inflight.
type Dispatcher struct {
	// Transport performs the actual call. Returning an error means no
	// Response was produced.
	Transport func(Request) (Response, error)

	// ForgetOnFailure controls whether the failure path drops the registry
	// entry as well as the success path does.
	//
	// Correct code drops it on both paths. Dropping it on the success path
	// only is the ordinary version of this bug, and it is the version the
	// profiler cannot see.
	ForgetOnFailure bool
}

// Do registers a reply channel under the request's correlation ID, hands the
// request to a call goroutine, and blocks until the reply arrives.
//
// The leak is in call below: its failure path returns without ever sending on
// reply, so Do blocks in `<-reply` for the life of the process. That happens on
// both settings of ForgetOnFailure. It is a genuine, permanent goroutine leak
// either way.
//
// What ForgetOnFailure changes is only reachability, and reachability is the
// whole of what go1.27's detector decides on:
//
//   - false: inflight.m still maps CorrelationID to reply. The map is rooted at
//     a package-level variable, so reply is marked, so isMaybeRunnable reports
//     the blocked goroutine as still potentially runnable, and the
//     goroutineleak profile does not list it.
//   - true: nothing outside the blocked goroutine's own frame references reply.
//     The detector does not scan the stacks of blocked goroutines, so reply is
//     unreachable and the goroutine is reported as leaked.
//
// Note what Do does NOT do: it does not defer the deregistration itself. A
// deferred cleanup in Do would never run, because Do never returns. Cleanup has
// to belong to a goroutine that finishes.
func (d *Dispatcher) Do(req Request) (Response, error) {
	reply := make(chan Response)

	inflight.mu.Lock()
	inflight.m[req.CorrelationID] = reply
	inflight.mu.Unlock()

	go d.call(req, reply)

	// BUG: no context, no deadline, no default case. If call never delivers,
	// this receive is permanent.
	return <-reply, nil
}

// call performs the round trip and delivers the reply.
func (d *Dispatcher) call(req Request, reply chan<- Response) {
	resp, err := d.Transport(req)
	if err != nil {
		if d.ForgetOnFailure {
			// The cleanup the success path below always does. It does not fix
			// the leak. It only makes the leak observable.
			forget(req.CorrelationID)
		}
		// BUG: the failure path returns without sending anything on reply and
		// without closing it. The caller waits forever. The fix is to send a
		// sentinel Response, or to give Do a context to select on.
		return
	}

	forget(req.CorrelationID)
	reply <- resp
}

// forget drops a correlation ID from the inflight registry.
func forget(correlationID string) {
	inflight.mu.Lock()
	defer inflight.mu.Unlock()
	delete(inflight.m, correlationID)
}

// InflightCount reports how many requests the registry believes are still
// waiting. The operations endpoint renders this, and the tests use it to prove
// which variant actually cleaned up.
func InflightCount() int {
	inflight.mu.Lock()
	defer inflight.mu.Unlock()
	return len(inflight.m)
}

// failingTransport always reports the backend as unreachable, which drives call
// down its buggy failure path.
func failingTransport(Request) (Response, error) {
	return Response{}, ErrBackendUnavailable
}

// LeakDispatcher runs the dispatcher with the failure path leaving the registry
// entry in place. The goroutine leaks and the profiler cannot see it.
func LeakDispatcher() {
	leakDispatcher(false)
}

// LeakDispatcherDeregistered runs the identical leak with the failure path
// dropping the registry entry. The profiler reports it.
func LeakDispatcherDeregistered() {
	leakDispatcher(true)
}

func leakDispatcher(forgetOnFailure bool) {
	d := &Dispatcher{Transport: failingTransport, ForgetOnFailure: forgetOnFailure}
	go func() {
		_, _ = d.Do(Request{
			CorrelationID: "req-" + time.Now().Format("150405.000000"),
			Method:        "GET",
			Path:          "/v1/accounts/4471",
		})
	}()
}
