// Package asynctimerchan drives main.go (an ignore-tagged, deliberately
// standalone program) as a subprocess under go1.27rc1, so `go test ./...`
// can assert on real, freshly-captured output without ever compiling a
// crashing program into the test binary itself.
//
// This exercises Part Three of the companion brief: asynctimerchan is
// Removed: 27 in internal/godebugs/table.go, with Old: "1" or "2" and no
// opt-out. Setting it to either old value under go1.27rc1 must abort the
// process at startup with a fatal error, before main() runs.
package asynctimerchan

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// go127 locates the pinned go1.27rc1 toolchain by name, exactly as the
// root Makefile does. If it is not on PATH (a different machine, a
// stripped-down CI image) the test skips rather than failing, since this
// directory's whole point is to probe a specific toolchain's behaviour.
func go127(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("go1.27rc1")
	if err != nil {
		t.Skipf("go1.27rc1 not found on PATH, skipping: %v", err)
	}
	return path
}

// runHelper runs main.go under the given toolchain binary with
// GOTOOLCHAIN=local plus any extra environment variables, and returns its
// captured stdout, stderr and exit error.
func runHelper(t *testing.T, toolchain string, extraEnv ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := exec.Command(toolchain, "run", "main.go")
	cmd.Env = buildEnv(extraEnv...)

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

// buildEnv starts from the current process environment (so PATH, HOME
// and the go build cache location survive), strips any existing
// GOTOOLCHAIN or GODEBUG so the ones this test sets cannot collide with
// whatever the outer shell happened to export, then appends
// GOTOOLCHAIN=local and the given extra settings.
func buildEnv(extra ...string) []string {
	env := make([]string, 0, len(os.Environ())+len(extra)+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "GOTOOLCHAIN=") || strings.HasPrefix(kv, "GODEBUG=") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "GOTOOLCHAIN=local")
	env = append(env, extra...)
	return env
}

// TestUnbufferedByDefault runs main.go with no GODEBUG override at all,
// under go1.27rc1. It must exit cleanly, and its own output must show
// cap(t.C) == 0: the timer channel presents as unbuffered, which has been
// true since Go 1.23 and remains true in go1.27rc1 now that the
// asynctimerchan escape hatch back to the pre-1.23 buffered channel is
// gone.
func TestUnbufferedByDefault(t *testing.T) {
	toolchain := go127(t)
	stdout, stderr, err := runHelper(t, toolchain)
	if err != nil {
		t.Fatalf("main.go exited with error: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "cap(t.C) = 0") {
		t.Errorf("stdout does not report an unbuffered timer channel:\n%s", stdout)
	}
	if !strings.Contains(stdout, "received tick") {
		t.Errorf("stdout does not show the timer firing:\n%s", stdout)
	}
}

// TestRemovedGodebugOldValueIsFatal is table-driven over the two old
// values the godebug table records for asynctimerchan ("1" and "2"). Both
// must abort the process before main() prints anything, with the exact
// fatal error the runtime is documented to emit for a removed GODEBUG set
// to its old value (runtime/proc.go: schedinit's invalidGODEBUG check).
func TestRemovedGodebugOldValueIsFatal(t *testing.T) {
	toolchain := go127(t)

	cases := []struct {
		name  string
		value string
	}{
		{name: "old value 1 (pre-1.23 async)", value: "1"},
		{name: "old value 2 (Go 1.23-1.26 opt-in async)", value: "2"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stdout, stderr, err := runHelper(t, toolchain, "GODEBUG=asynctimerchan="+c.value)
			if err == nil {
				t.Fatalf("expected a non-zero exit for GODEBUG=asynctimerchan=%s, got none; stdout:\n%s", c.value, stdout)
			}
			if stdout != "" {
				t.Errorf("expected no stdout (process must die before main() prints), got:\n%s", stdout)
			}
			want := `removed GODEBUG "asynctimerchan" set to old value "` + c.value + `" in environment (https://go.dev/doc/godebug#go-127)`
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not contain the expected fatal message.\nwant substring: %s\ngot stderr:\n%s", want, stderr)
			}
		})
	}
}
