package tests

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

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
