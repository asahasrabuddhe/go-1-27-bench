package main

import (
	"testing"
	"time"
)

// TestAggregate checks per-service aggregation across a realistic small
// batch: two services, a mix of levels, and one duration outlier, which
// exercises the running-average update path rather than a single sample.
func TestAggregate(t *testing.T) {
	records := []record{
		{ts: time.Now(), level: "INFO", service: "checkout", msg: "order placed", durationMS: 40},
		{ts: time.Now(), level: "INFO", service: "checkout", msg: "order placed", durationMS: 60},
		{ts: time.Now(), level: "ERROR", service: "checkout", msg: "payment failed", durationMS: 500},
		{ts: time.Now(), level: "INFO", service: "inventory", msg: "stock reserved", durationMS: 10},
	}

	got := aggregate(records)

	checkout, ok := got["checkout"]
	if !ok {
		t.Fatalf("aggregate: missing entry for service %q", "checkout")
	}
	if checkout.count != 3 {
		t.Errorf("checkout.count = %d, want 3", checkout.count)
	}
	if checkout.errorCount != 1 {
		t.Errorf("checkout.errorCount = %d, want 1", checkout.errorCount)
	}
	wantTotal := int64(40 + 60 + 500)
	if checkout.totalDurationMS != wantTotal {
		t.Errorf("checkout.totalDurationMS = %d, want %d", checkout.totalDurationMS, wantTotal)
	}

	inventory, ok := got["inventory"]
	if !ok {
		t.Fatalf("aggregate: missing entry for service %q", "inventory")
	}
	if inventory.count != 1 {
		t.Errorf("inventory.count = %d, want 1", inventory.count)
	}
	if inventory.errorCount != 0 {
		t.Errorf("inventory.errorCount = %d, want 0", inventory.errorCount)
	}
}

// TestAggregateEmpty makes sure an empty batch produces an empty report
// rather than a nil-map panic, which matters because main() calls
// aggregate on whatever survived line parsing, including zero lines.
func TestAggregateEmpty(t *testing.T) {
	got := aggregate(nil)
	if len(got) != 0 {
		t.Fatalf("aggregate(nil): len = %d, want 0", len(got))
	}
}

// TestAverageDurationMS checks the derived average, including the
// zero-count case, which must not divide by zero.
func TestAverageDurationMS(t *testing.T) {
	s := &serviceStats{count: 4, totalDurationMS: 200}
	if got, want := s.averageDurationMS(), 50.0; got != want {
		t.Errorf("averageDurationMS() = %v, want %v", got, want)
	}

	zero := &serviceStats{}
	if got, want := zero.averageDurationMS(), 0.0; got != want {
		t.Errorf("averageDurationMS() on zero count = %v, want %v", got, want)
	}
}
