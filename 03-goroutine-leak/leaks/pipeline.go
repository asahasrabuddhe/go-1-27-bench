// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

// Package leaks holds three shaped-like-production concurrency bugs used to
// exercise the goroutineleak profile added in go1.27.
//
// Two of them the profiler reports. One it does not, and that one is the point
// of the package: the detector works on reachability, so a goroutine blocked
// forever on a primitive that a global still references is invisible to it.
//
// Nothing here is safe to call from a long-lived process. Every entry point
// leaks goroutines on purpose and is meant to run inside cmd/leakfixture,
// which writes a profile and exits.
package leaks

import "fmt"

// Record is one row pulled off an upstream feed.
type Record struct {
	ID      string
	Payload string
}

// Result is what a worker produces for a Record.
type Result struct {
	ID  string
	Err error
}

// Pipeline validates a batch of records across a fixed pool of workers.
//
// The shape is the common one: a jobs channel fanning out to N workers, a
// results channel fanning back in, and a single consumer draining results.
type Pipeline struct {
	// Workers is the size of the validation pool.
	Workers int
}

// Run validates every record and returns the number that passed.
//
// The bug: Run abandons the results loop the moment a worker reports an error
// and returns immediately. The jobs channel is never closed, and no one ever
// receives from results again. Every worker still holding a result blocks
// forever in `results <- ...`, and the feeder blocks forever in `jobs <- ...`.
//
// Once Run's own goroutine has returned, no runnable stack and no global holds
// either channel. Both channels are unreachable, so go1.27's leak detector
// classifies the blocked workers as leaked.
func (p *Pipeline) Run(records []Record) (int, error) {
	jobs := make(chan Record)
	results := make(chan Result)

	for i := 0; i < p.Workers; i++ {
		go func() {
			for rec := range jobs {
				results <- validate(rec)
			}
		}()
	}

	go func() {
		// Closing jobs here is correct, but this goroutine never gets to run
		// the close: it blocks on a send long before the loop finishes.
		defer close(jobs)
		for _, rec := range records {
			jobs <- rec
		}
	}()

	var passed int
	for range records {
		res := <-results
		if res.Err != nil {
			// BUG: returning here strands every worker that has a result to
			// hand back. The fix is to cancel the workers (a done channel or a
			// context) and drain results before returning.
			return passed, fmt.Errorf("validating %s: %w", res.ID, res.Err)
		}
		passed++
	}
	return passed, nil
}

// validate is a stand-in for the real per-record work.
func validate(rec Record) Result {
	if rec.Payload == "" {
		return Result{ID: rec.ID, Err: errEmptyPayload}
	}
	return Result{ID: rec.ID}
}

type payloadError string

func (e payloadError) Error() string { return string(e) }

const errEmptyPayload = payloadError("empty payload")

// LeakPipeline runs the pipeline against a batch whose first record is
// invalid, which trips the early return on the very first result.
//
// The call runs on its own goroutine so that when it returns, its stack (and
// with it the last reference to both channels) disappears. Calling it inline
// from the profiling goroutine would leave the channels reachable from a
// runnable stack, and nothing would be reported.
func LeakPipeline() {
	const batch = 8

	records := make([]Record, batch)
	for i := range records {
		records[i] = Record{ID: fmt.Sprintf("rec-%02d", i)}
		// Every payload is empty, so the first result to arrive is an error
		// and the consumer bails out immediately.
	}

	p := &Pipeline{Workers: batch}
	go func() {
		_, _ = p.Run(records)
	}()
}
