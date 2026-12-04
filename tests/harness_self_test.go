package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// tests of the harness itself.

// TestHarnessFailures checks that an exit code is a result, while a program
// that cannot start, times out, or is terminated is a harness failure. it
// runs this test binary as a helper program (see runHelper).
func TestHarnessFailures(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		helper  string
		timeout time.Duration
		code    int
		failure string // substring of the harness failure; empty means none
	}{
		{"exit code is a result", self, "exit3", 0, 3, ""},
		{"program that does not start", filepath.Join(t.TempDir(), "missing"), "", 0, 0, "cannot start"},
		{"timeout", self, "hang", 200 * time.Millisecond, 0, "did not exit within"},
		{"terminated", self, "kill", 0, 0, "did not exit normally"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.helper == "kill" && runtime.GOOS == "windows" {
				t.Skip("on Windows, a terminated process reports exit code 1")
			}
			opts := options{env: []string{helperEnv + "=" + tt.helper}, timeout: tt.timeout}
			var r result
			p, err := launch(t, tt.path, opts, nil)
			if err == nil {
				r, err = p.finish()
			}
			switch {
			case tt.failure == "" && err != nil:
				t.Fatalf("harness failure %q, want exit code %d", err, tt.code)
			case tt.failure != "" && err == nil:
				t.Fatalf("exit code %d, want a harness failure containing %q", r.code, tt.failure)
			case tt.failure != "" && !strings.Contains(err.Error(), tt.failure):
				t.Fatalf("harness failure %q, want it to contain %q", err, tt.failure)
			case tt.failure == "" && r.code != tt.code:
				t.Fatalf("exit code = %d, want %d", r.code, tt.code)
			}
		})
	}
}

// TestHarnessLateWait checks that a process that exits within its timeout is
// not reported as timed out when the test collects its result after the
// timeout, as happens when a test starts several processes and waits for
// them in order.
func TestHarnessLateWait(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	opts := options{env: []string{helperEnv + "=exit3"}, timeout: 2 * time.Second}
	p, err := launch(t, self, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	<-p.ctx.Done()
	r, err := p.finish()
	if err != nil {
		t.Fatalf("harness failure %q, want exit code 3", err)
	}
	if r.code != 3 {
		t.Fatalf("exit code = %d, want 3", r.code)
	}
}

func TestDecodeJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		stdout string
		ok     bool
	}{
		{"{\"a\": 1}\n", true},
		{" [1, 2] \n", true},
		{"", false},
		{"{\"a\": 1", false},
		{"progress: 50%\n{\"a\": 1}\n", false},
		{"{\"a\": 1}\nwarning: slow\n", false},
		{"{\"a\": 1}\n{\"a\": 2}\n", false},
	}
	for _, tt := range tests {
		var v any
		err := decodeJSON(tt.stdout, &v)
		if (err == nil) != tt.ok {
			t.Errorf("decodeJSON(%q) error = %v, want ok = %v", tt.stdout, err, tt.ok)
		}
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
	for _, want := range []string{"HOME=" + home, "NO_COLOR=1"} {
		found := false
		for _, kv := range env {
			found = found || kv == want
		}
		if !found {
			t.Errorf("environment does not contain %q", want)
		}
	}
}
