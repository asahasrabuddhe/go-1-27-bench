// sizeprog is the "same realistic program" the companion brief asks for in
// Part Two: a small logfmt-style log aggregator, built unmodified by
// go1.26.5, go1.27rc1, and go1.27rc1 with GOEXPERIMENT=nosizespecializedmalloc,
// so the three resulting binary sizes are directly comparable. It lives
// inside the compare module (go 1.26) so all three toolchains can build it
// from identical source.
package main

import (
	"testing"
	"time"
)

// TestParseLine is table-driven and covers the line shapes the program is
// meant to handle: a well-formed line, a line with a quoted message
// containing spaces, a line with fields out of the expected order, and
// malformed input that must be rejected rather than silently accepted.
func TestParseLine(t *testing.T) {
	cases := []struct {
		name    string
		line    string
		want    record
		wantErr bool
	}{
		{
			name: "well formed",
			line: `ts=2026-08-13T10:00:00Z level=INFO service=checkout msg="order placed" duration_ms=42`,
			want: record{
				ts:         time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC),
				level:      "INFO",
				service:    "checkout",
				msg:        "order placed",
				durationMS: 42,
			},
		},
		{
			name: "quoted message with internal spaces and equals sign",
			line: `ts=2026-08-13T10:00:01Z level=ERROR service=payments msg="card declined: insufficient funds" duration_ms=118`,
			want: record{
				ts:         time.Date(2026, 8, 13, 10, 0, 1, 0, time.UTC),
				level:      "ERROR",
				service:    "payments",
				msg:        "card declined: insufficient funds",
				durationMS: 118,
			},
		},
		{
			name: "fields out of order",
			line: `duration_ms=7 level=WARN msg="retry scheduled" ts=2026-08-13T10:00:02Z service=inventory`,
			want: record{
				ts:         time.Date(2026, 8, 13, 10, 0, 2, 0, time.UTC),
				level:      "WARN",
				service:    "inventory",
				msg:        "retry scheduled",
				durationMS: 7,
			},
		},
		{
			name:    "missing service field is rejected",
			line:    `ts=2026-08-13T10:00:03Z level=INFO msg="no service field" duration_ms=1`,
			wantErr: true,
		},
		{
			name:    "malformed duration is rejected",
			line:    `ts=2026-08-13T10:00:04Z level=INFO service=checkout msg="bad duration" duration_ms=not-a-number`,
			wantErr: true,
		},
		{
			name:    "empty line is rejected",
			line:    ``,
			wantErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseLine(c.line)
			if c.wantErr {
				if err == nil {
					t.Fatalf("parseLine(%q): expected error, got none", c.line)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseLine(%q): unexpected error: %v", c.line, err)
			}
			if !got.ts.Equal(c.want.ts) {
				t.Errorf("ts = %v, want %v", got.ts, c.want.ts)
			}
			if got.level != c.want.level {
				t.Errorf("level = %q, want %q", got.level, c.want.level)
			}
			if got.service != c.want.service {
				t.Errorf("service = %q, want %q", got.service, c.want.service)
			}
			if got.msg != c.want.msg {
				t.Errorf("msg = %q, want %q", got.msg, c.want.msg)
			}
			if got.durationMS != c.want.durationMS {
				t.Errorf("durationMS = %d, want %d", got.durationMS, c.want.durationMS)
			}
		})
	}
}
