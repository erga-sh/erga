//go:build unix

package tests

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestCaptureHookClosedOutputPipes(t *testing.T) {
	opts := options{dir: t.TempDir()}
	initForConfig(t, opts)

	closedPipe := func() *os.File {
		t.Helper()
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = writer.Close() })
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		return writer
	}

	ctx, cancel := context.WithTimeout(t.Context(), defaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ergaPath, "capture", "--hook", "generic")
	cmd.Dir = opts.dir
	cmd.Env = environ(t.TempDir(), nil)
	cmd.Stdout, cmd.Stderr = closedPipe(), closedPipe()
	started := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook with closed output pipes failed: %v", errors.Join(err, ctx.Err()))
	}
	if elapsed := time.Since(started); elapsed >= 200*time.Millisecond {
		t.Errorf("hook with closed output pipes took %s, want under 200 ms", elapsed)
	}
}
