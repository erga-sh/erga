package tests

import "testing"

func TestCaptureManualCLI(t *testing.T) {
	t.Parallel()
	opts := options{dir: t.TempDir()}
	r := ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--json")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "no erga repository found")
	r = ergaWith(t, opts, "capture", "--agent", "unknown", "--latest")
	r.wantCode(t, 2)
	r.wantStdout(t)
	r.wantStderr(t, "unknown adapter")
	r = ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--session", "run")
	r.wantCode(t, 2)
	r.wantStdout(t)
	r.wantStderr(t, "usage: erga capture")
	initForConfig(t, opts)
	r = ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--json")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "does not support capture")
}
