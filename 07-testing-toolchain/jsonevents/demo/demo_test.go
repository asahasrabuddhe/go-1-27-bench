package demo

import "testing"

// TestClamp is table-driven and includes one deliberately wrong expectation.
// The point of this file is not the test itself, which is trivial, but the
// go test -json event stream it produces: a passing subtest emits plain
// "output" events with no OutputType, and the failing subtest emits one
// framed by markErrBegin/markErrEnd in testing.go, which test2json converts
// into an "output" event carrying OutputType: "error". Without a failure
// there is nothing for OutputType to ever be set to, so the deliberate wrong
// expectation stays in the table on purpose.
func TestClamp(t *testing.T) {
	tests := []struct {
		name      string
		v, lo, hi int
		want      int
	}{
		{name: "within range", v: 5, lo: 0, hi: 10, want: 5},
		{name: "below range", v: -3, lo: 0, hi: 10, want: 0},
		{name: "above range", v: 15, lo: 0, hi: 10, want: 10},
		{name: "deliberately wrong expectation, kept to force an error OutputType event", v: 5, lo: 0, hi: 10, want: 999},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clamp(tt.v, tt.lo, tt.hi); got != tt.want {
				t.Errorf("Clamp(%d, %d, %d) = %d, want %d", tt.v, tt.lo, tt.hi, got, tt.want)
			}
		})
	}
}
