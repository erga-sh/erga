//go:build unix

package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
)

const hookProcessTest = "ERGA_TEST_CAPTURE_WORKER"

func TestHookWorkerSignalReleasesLock(t *testing.T) {
	repo, ref, _ := captureFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	deadline := strconv.FormatInt(time.Now().Add(2*time.Second).UnixNano(), 10)
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestHookWorkerChild$", "--", "fake", repo.Dir(), deadline)
	cmd.Env = append(os.Environ(), hookProcessTest+"="+ref.Source)
	cmd.Dir = repo.Root()
	cmd.Stdin = bytes.NewReader(append([]byte("{}"), hookLockGrant))
	detachCaptureWorker(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
ready:
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case err := <-done:
			t.Fatalf("worker exited before acquiring lock: %v", err)
		case <-ticker.C:
			if _, err := os.Stat(ref.Source + ".entered"); err == nil {
				break ready
			}
		}
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != int(hookTimeout) {
			t.Fatalf("worker did not cancel cooperatively: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := repo.Locked(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("worker left its lock behind: %v", err)
	}
	if infos, err := repo.ListSessions(t.Context()); err != nil || len(infos) != 0 {
		t.Fatalf("worker published a partial session: %v, %v", infos, err)
	}
}

func TestHookWorkerChild(_ *testing.T) {
	path := os.Getenv(hookProcessTest)
	if path == "" {
		return
	}
	fake := agenttest.Fake{ID: "fake",
		ResolveHookFunc: func(_ context.Context, _ string, _ []byte) (agent.SessionRef, error) {
			return agent.SessionRef{Key: "signal-test", Source: path, Project: filepath.Dir(path)}, nil
		},
		CaptureFunc: func(ctx context.Context, _ agent.SessionRef, _ string, _ io.Reader, dst io.Writer) error {
			if _, err := io.WriteString(dst, "partial capture"); err != nil {
				return err
			}
			if err := os.WriteFile(path+".entered", nil, 0600); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		},
	}
	os.Exit(int(runCaptureHookWorker(os.Args[3:], os.Stdin, func() (agent.Registry, error) {
		return agent.NewRegistry(fake)
	})))
}
