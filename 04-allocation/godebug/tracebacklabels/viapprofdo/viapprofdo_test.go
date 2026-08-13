// Package viapprofdo asserts on the discrepancy documented at the top of
// main.go: a panic raised inside runtime/pprof.Do produces a crash
// traceback with NO goroutine labels in go1.27rc1, even under the
// go.mod-driven default that makes tracebacklabels show labels for a
// goroutine labelled with SetGoroutineLabels directly (see
// ../tracebacklabels_test.go's TestLabelsShownByDefault, which uses the
// exact same label values and passes).
package viapprofdo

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

// TestPprofDoDeferErasesLabelsBeforeCrash is the load-bearing assertion
// for the finding described in main.go: even with the new go1.27rc1
// default that turns tracebacklabels on, a panic inside pprof.Do shows no
// labels, because pprof.Do's own deferred restore runs before the crash
// traceback is printed.
func TestPprofDoDeferErasesLabelsBeforeCrash(t *testing.T) {
	toolchain := go127(t)
	cmd := exec.Command(toolchain, "run", "main.go")
	cmd.Env = buildEnv()

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		t.Fatalf("expected main.go to panic (non-zero exit), got none")
	}

	got := stderr.String()
	if !strings.Contains(got, "panic: simulated failure inside pprof.Do") {
		t.Errorf("stderr missing expected panic message:\n%s", got)
	}
	if strings.Contains(got, "{handler:") || strings.Contains(got, "request_id") {
		t.Errorf("expected no labels in the traceback (pprof.Do's defer should have erased them), but found some:\n%s", got)
	}
	if !strings.Contains(got, "goroutine 1 [running]:") {
		t.Errorf("expected a plain, un-labelled goroutine header line, got:\n%s", got)
	}
}
