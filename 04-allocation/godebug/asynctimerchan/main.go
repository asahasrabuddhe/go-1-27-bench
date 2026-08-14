//go:build ignore

// This file demonstrates Part Three of the companion brief: the removal
// of the asynctimerchan GODEBUG setting in go1.27rc1
// (internal/godebugs/table.go: Removed: 27, Old: "1" or "2", no opt-out).
//
// It carries the "ignore" build tag so `go build ./...` and `go test ./...`
// never pick it up (a crashing program must not break the test suite). Run
// it directly by naming the file, which go run honours even for
// ignore-tagged files:
//
//	cd 04-allocation/godebug/asynctimerchan
//	GOTOOLCHAIN=local go1.27rc1 run main.go
//	GOTOOLCHAIN=local GODEBUG=asynctimerchan=1 go1.27rc1 run main.go
//	GOTOOLCHAIN=local GODEBUG=asynctimerchan=2 go1.27rc1 run main.go
//
// asynctimerchan_test.go runs exactly these three invocations as
// subprocesses and asserts on their output, so the behaviour below is
// exercised by `go test ./...` even though this file itself is not
// compiled into the test binary.
package main

import (
	"fmt"
	"time"
)

func main() {
	t := time.NewTimer(10 * time.Millisecond)
	// As of Go 1.23, runtime.chancap special-cases timer channels to
	// always report a capacity of 0, even though the channel is
	// constructed internally as make(chan Time, 1) (see
	// $GOROOT/src/time/sleep.go and $GOROOT/src/runtime/chan.go's
	// chancap: "timer channels have a buffered implementation but
	// present to users as unbuffered, so that we can undo sends without
	// users noticing"). Setting GODEBUG=asynctimerchan=1 under go1.26.5
	// restores the pre-1.23 behaviour, where cap(t.C) genuinely reads 1.
	// In go1.27rc1 that restore path is gone entirely: the process is
	// fatal before this print statement ever runs.
	fmt.Printf("cap(t.C) = %d\n", cap(t.C))
	<-t.C
	fmt.Println("received tick")
}
