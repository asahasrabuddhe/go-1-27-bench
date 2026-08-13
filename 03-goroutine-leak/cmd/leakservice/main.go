// Copyright 2026 Ajitem Sahasrabuddhe. Companion code for
// https://ajitem.com/blog/go-1-27-goroutine-leak-profile

// Command leakservice serves the goroutine leak profile over HTTP so it can be
// pulled with curl or go tool pprof.
//
//	GOTOOLCHAIN=local go1.27rc1 run ./03-goroutine-leak/cmd/leakservice
//	curl -s 'http://localhost:6060/demo/leak'
//	curl -s 'http://localhost:6060/debug/pprof/goroutineleak?debug=2'
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/asahasrabuddhe/go-1-27-bench/03-goroutine-leak/service"
)

func main() {
	addr := flag.String("addr", "localhost:6060", "listen address")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := service.NewServer(*addr)

	go func() {
		log.Printf("listening on http://%s", *addr)
		log.Printf("seed a leak:  curl -s 'http://%s/demo/leak'", *addr)
		log.Printf("read profile: curl -s 'http://%s/debug/pprof/goroutineleak?debug=2'", *addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serving: %v", err)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
