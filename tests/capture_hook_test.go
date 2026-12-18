package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A hosted Windows runner can exhaust the hook budget even for a small input.
// The success fixtures still require publication, so retry only that timeout.
func hookCaptureFixture(t *testing.T, dir string) func(func() result) result {
	t.Helper()
	var attempts, retries int
	var elapsed time.Duration
	t.Cleanup(func() {
		t.Logf("hook capture summary: %d attempts, %d retries, %s in hook invocations", attempts, retries, elapsed)
	})
	return func(capture func() result) result {
		t.Helper()
		const maxAttempts = 5
		for attempt := 1; ; attempt++ {
			attempts++
			if attempt > 1 {
				retries++
			}
			started := time.Now()
			r := capture()
			duration := time.Since(started)
			elapsed += duration
			t.Logf("%s attempt %d returned in %s", strings.Join(r.args, " "), attempt, duration)
			if runtime.GOOS != "windows" || r.code != 0 ||
				strings.TrimSpace(r.stderr) != "erga: hook capture timed out" {
				return r
			}
			t.Logf("hook capture attempt %d timed out; waiting for the worker to release the lock", attempt)
			// The caller can return while the worker still holds the lock.
			deadline := time.Now().Add(time.Second)
			for {
				_, err := os.Stat(filepath.Join(dir, ".erga", "lock"))
				if os.IsNotExist(err) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if time.Now().After(deadline) {
					t.Fatal("hook worker still holds the repository lock after timeout")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if attempt == maxAttempts {
				return r
			}
		}
	}
}

func TestCaptureHookCLI(t *testing.T) {
	t.Parallel()
	outside := options{dir: t.TempDir()}
	r := ergaWith(t, outside, "capture", "--hook", "generic")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)

	inside := options{dir: t.TempDir(), stdin: "{}"}
	initForConfig(t, inside)
	for _, test := range []struct {
		args       []string
		diagnostic string
	}{
		{[]string{"--hook"}, "invalid hook arguments"},
		{[]string{"--hook", "generic", "--json"}, "invalid hook arguments"},
		{[]string{"--hook", "unknown"}, "unknown adapter"},
		{[]string{"--hook", "generic"}, "does not support capture"},
	} {
		started := time.Now()
		r := ergaWith(t, inside, append([]string{"capture"}, test.args...)...)
		r.wantCode(t, 0)
		r.wantStdout(t)
		r.wantStderr(t, test.diagnostic)
		if elapsed := time.Since(started); elapsed >= 200*time.Millisecond {
			t.Errorf("%v returned in %s, want under 200 ms", test.args, elapsed)
		}
	}
}

func TestCaptureHookEmptyErgaDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".erga"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := ergaWith(t, options{dir: dir, stdin: "{}"}, "capture", "--hook", "generic")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
}

func TestCaptureHookRepositoryOverride(t *testing.T) {
	one := options{dir: t.TempDir(), stdin: "{}"}
	two := options{dir: t.TempDir()}
	initForConfig(t, one)
	initForConfig(t, two)

	r := ergaWith(t, one, "-C", two.dir, "capture", "--hook", "generic")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t, "would redirect capture")
	one.env = []string{"ERGA_DIR=" + filepath.Join(two.dir, ".erga")}
	r = ergaWith(t, one, "capture", "--hook", "generic")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t, "would redirect capture")

	outside := options{dir: t.TempDir(), env: one.env, stdin: "{}"}
	r = ergaWith(t, outside, "capture", "--hook", "generic")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
}

func TestCaptureHookBlockedInput(t *testing.T) {
	opts := options{dir: t.TempDir()}
	initForConfig(t, opts)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
	opts.stdinFile = reader
	started := time.Now()
	r := ergaWith(t, opts, "capture", "--hook", "generic")
	elapsed := time.Since(started)
	t.Logf("blocked stdin hook returned in %s", elapsed)
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t, "timed out")
	if elapsed >= 200*time.Millisecond {
		t.Errorf("blocked stdin held hook caller for %s", elapsed)
	}

	opts.dir = t.TempDir()
	started = time.Now()
	r = ergaWith(t, opts, "capture", "--hook", "generic")
	elapsed = time.Since(started)
	t.Logf("outside-repository hook returned in %s", elapsed)
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	if elapsed >= 150*time.Millisecond {
		t.Errorf("outside-repository hook waited on stdin for %s", elapsed)
	}
}
