// Package tracebacklabels drives main.go (an ignore-tagged, deliberately
// panicking program) as a subprocess under go1.27rc1, capturing its real
// crash traceback and asserting on it, without ever compiling a crashing
// program into this package's own test binary.
//
// This exercises Part Four of the companion brief: tracebacklabels is
// Changed: 27 in internal/godebugs/table.go, Old: "0", Opaque: true.
package tracebacklabels

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func go127(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("go1.27rc1")
	if err != nil {
		t.Skipf("go1.27rc1 not found on PATH, skipping: %v", err)
	}
	return path
}

func runHelper(t *testing.T, toolchain, file string, extraEnv ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := exec.Command(toolchain, "run", file)
	cmd.Env = buildEnv(extraEnv...)

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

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

// TestLabelsShownByDefault runs main.go under go1.27rc1 with no GODEBUG
// override. This directory sits inside the root module, whose go.mod
// declares `go 1.27`, so the new (Changed: 27) default applies and the
// panic's traceback header line must carry the goroutine's labels.
//
// main.go sets its labels with pprof.SetGoroutineLabels directly rather
// than pprof.Do, specifically so no deferred restore clears them before
// the crash prints; see the "viapprofdo" subpackage for the contrasting
// case where pprof.Do's own defer erases the labels before they can
// appear.
func TestLabelsShownByDefault(t *testing.T) {
	toolchain := go127(t)
	_, stderr, err := runHelper(t, toolchain, "main.go")
	if err == nil {
		t.Fatalf("expected main.go to panic (non-zero exit), got none")
	}
	if !strings.Contains(stderr, "panic: simulated failure inside a labelled goroutine") {
		t.Errorf("stderr missing expected panic message:\n%s", stderr)
	}
	const wantLabels = `{handler: checkout, request_id: "abc-123"}`
	if !strings.Contains(stderr, wantLabels) {
		t.Errorf("stderr does not contain labels in the traceback header.\nwant substring: %s\ngot:\n%s", wantLabels, stderr)
	}
}

// TestLabelsSuppressedByGodebugZero sets GODEBUG=tracebacklabels=0
// explicitly, restoring the pre-1.27 (Old: "0") behaviour even though
// this module's go.mod would otherwise default to showing labels. The
// panic message and stack must be identical to the default run; only the
// goroutine header line's label suffix should be missing.
func TestLabelsSuppressedByGodebugZero(t *testing.T) {
	toolchain := go127(t)
	_, stderr, err := runHelper(t, toolchain, "main.go", "GODEBUG=tracebacklabels=0")
	if err == nil {
		t.Fatalf("expected main.go to panic (non-zero exit), got none")
	}
	if !strings.Contains(stderr, "panic: simulated failure inside a labelled goroutine") {
		t.Errorf("stderr missing expected panic message:\n%s", stderr)
	}
	if strings.Contains(stderr, "{handler:") {
		t.Errorf("expected labels to be suppressed by GODEBUG=tracebacklabels=0, but they appeared:\n%s", stderr)
	}
	if !strings.Contains(stderr, "goroutine 1 [running]:") {
		t.Errorf("expected an un-labelled goroutine header line, got:\n%s", stderr)
	}
}
