package tests

import (
	"os"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"version"}, {"--version"}} {
		r := erga(t, args...)
		r.wantCode(t, 0)
		r.wantStdout(t, "erga dev\n")
		r.wantNoStderr(t)
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"help"}, {"--help"}} {
		r := erga(t, args...)
		r.wantCode(t, 0)
		r.wantStdoutContains(t, "usage: erga ")
		r.wantStdoutContains(t, "\n  help ")
		r.wantStdoutContains(t, "\n  version ")
		r.wantNoStderr(t)
	}
}

func TestHelpForCommand(t *testing.T) {
	t.Parallel()
	r := erga(t, "help", "version")
	r.wantCode(t, 0)
	r.wantStdoutContains(t, "usage: erga version")
	r.wantNoStderr(t)
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	t.Parallel()
	r := erga(t, "nope")
	r.wantCode(t, 2)
	r.wantStdout(t, "")
	r.wantStderrContains(t, `"nope" is not an erga command`)
}

// TestDoesNotReadStandardInput runs erga with standard input connected to a
// pipe that is never closed. a command that waited for input would hang and
// fail with the harness timeout instead of exiting.
func TestDoesNotReadStandardInput(t *testing.T) {
	t.Parallel()
	stdin, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = w.Close()
	})
	r := ergaWith(t, options{stdin: stdin}, "version")
	r.wantCode(t, 0)
	r.wantStdout(t, "erga dev\n")
}

func TestConcurrentProcesses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const n = 8
	procs := make([]*process, n)
	for i := range procs {
		procs[i] = start(t, options{dir: dir}, "version")
	}
	for _, p := range procs {
		r := p.wait(t)
		r.wantCode(t, 0)
		r.wantStdout(t, "erga dev\n")
		r.wantNoStderr(t)
	}
}

func TestEnvironmentIsIsolated(t *testing.T) {
	t.Setenv("ERGA_DIR", "/should/not/leak")
	home := t.TempDir()
	env := environ(home, []string{"NO_COLOR=1"})
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(strings.ToUpper(key), "ERGA_") {
			t.Errorf("environment contains %q, want no ERGA_ variables from the test process", kv)
		}
	}
	if !hasEntry(env, "HOME="+home) {
		t.Errorf("environment does not set HOME to %q", home)
	}
	if !hasEntry(env, "NO_COLOR=1") {
		t.Errorf("environment does not contain the extra entry NO_COLOR=1")
	}
}

func hasEntry(env []string, entry string) bool {
	for _, kv := range env {
		if kv == entry {
			return true
		}
	}
	return false
}
