package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
)

func TestHookCaptureDeadline(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	t.Chdir(repo.Root())
	adapter.Response = "{}\n"
	adapter.ResolveHookFunc = func(_ context.Context, _ string, _ []byte) (agent.SessionRef, error) {
		return ref, nil
	}
	registry, err := agent.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	err = repo.Locked(ctx, func(context.Context) error {
		out, diagnostic, elapsed := invokeHookTest(registry,
			func(ctx context.Context, _, _ string, payload []byte) hookResult {
				return captureHook(ctx, adapter, repo, payload)
			})
		t.Logf("hook caller returned under lock contention in %s", elapsed)
		if out != "{}\n" || !strings.Contains(diagnostic, "locked") || elapsed >= 200*time.Millisecond {
			t.Errorf("contended hook: %q %q in %s", out, diagnostic, elapsed)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	unwind := make(chan struct{})
	release := sync.OnceFunc(func() { close(unwind) })
	defer release()
	finished := make(chan hookResult, 1)
	workerDeadline := make(chan time.Time, 1)
	workerCancelled := make(chan time.Time, 1)
	normalize := adapter.CaptureFunc
	adapter.CaptureFunc = func(ctx context.Context, ref agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
		close(entered)
		deadline, _ := ctx.Deadline()
		workerDeadline <- deadline
		<-ctx.Done()
		workerCancelled <- time.Now()
		// The caller must return before we finish releasing the write lock.
		<-unwind
		return normalize(ctx, ref, id, src, dst)
	}
	out, diagnostic, elapsed := invokeHookTest(registry,
		func(ctx context.Context, _, _ string, payload []byte) hookResult {
			r := captureHook(ctx, adapter, repo, payload)
			finished <- r
			return r
		})
	t.Logf("hook caller returned while the adapter still held the lock in %s", elapsed)
	if out != "{}\n" || !strings.Contains(diagnostic, "timed out") || elapsed >= 200*time.Millisecond {
		t.Errorf("slow hook: %q %q in %s", out, diagnostic, elapsed)
	}
	select {
	case <-entered:
	default:
		t.Fatal("adapter never entered capture")
	}
	select {
	case observed := <-workerCancelled:
		deadline := <-workerDeadline
		if observed.Before(deadline) {
			t.Errorf("worker canceled before its deadline: %s", observed.Sub(deadline))
		}
		t.Logf("worker observed cancellation %s after its 150 ms deadline", observed.Sub(deadline))
	default:
		t.Fatal("worker had not observed cancellation when the caller returned")
	}
	select {
	case <-finished:
		t.Fatal("caller waited for worker cleanup")
	default:
	}
	release()
	select {
	case result := <-finished:
		if result != hookTimeout {
			t.Errorf("worker status = %v, want timeout", result)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not unwind")
	}
	if err := repo.Locked(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("worker left its lock behind: %v", err)
	}
	infos, err := repo.ListSessions(ctx)
	if err != nil || len(infos) != 0 {
		t.Fatalf("timed-out worker published a session: %v, %v", infos, err)
	}
}

func TestHookCaptureResultsAndPrivacy(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	t.Chdir(repo.Root())
	adapter.Response = "{}\n"
	resolve := func(_ context.Context, _ string, _ []byte) (agent.SessionRef, error) { return ref, nil }
	adapter.ResolveHookFunc = resolve
	registry, err := agent.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, input, diagnostic string
	}{
		{"success", "{}", ""},
		{"repeat", "{}", ""},
		{"malformed", privateCaptureText, "malformed hook payload"},
		{"oversized", strings.Repeat("x", 64<<10+1), "64 KiB"},
		{"adapter error", "{}", "could not resolve"},
		{"wrong project", "{}", "project association"},
		{"capture error", "{}", "could not capture"},
		{"source limit", "{}", "session source exceeds 64 MiB"},
		{"output limit", "{}", "normalized session output exceeds 64 MiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake := adapter
			switch test.name {
			case "adapter error":
				fake.ResolveHookFunc = func(context.Context, string, []byte) (agent.SessionRef, error) {
					return agent.SessionRef{}, errors.New(privateCaptureText)
				}
			case "capture error":
				fake.CaptureFunc = func(_ context.Context, _ agent.SessionRef, _ string, _ io.Reader, dst io.Writer) error {
					_, err := io.WriteString(dst, privateCaptureText)
					return errors.Join(err, errors.New(privateCaptureText))
				}
			case "source limit":
				oversized := ref
				oversized.Source = ref.Source + "-oversized"
				f, err := os.Create(oversized.Source)
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(f.Truncate(hookCaptureLimit+1), f.Close()); err != nil {
					t.Fatal(err)
				}
				fake.ResolveHookFunc = func(context.Context, string, []byte) (agent.SessionRef, error) {
					return oversized, nil
				}
			case "output limit":
				fake.CaptureFunc = func(_ context.Context, _ agent.SessionRef, _ string, _ io.Reader, dst io.Writer) error {
					_, _ = dst.Write(make([]byte, hookCaptureLimit+1))
					return nil // The output guard must remember the failure.
				}
			case "wrong project":
				outside := t.TempDir()
				fake.ResolveHookFunc = func(context.Context, string, []byte) (agent.SessionRef, error) {
					outsideRef := ref
					outsideRef.Project = outside
					return outsideRef, nil
				}
			}
			// Exercise results and redaction without coupling these assertions
			// to runner speed. TestHookCaptureDeadline covers the time budgets.
			updates := make(chan hookUpdate, 2)
			update := doCaptureHook(t.Context(), []string{"capture", "--hook", "fake"},
				strings.NewReader(test.input), registry, updates,
				func(ctx context.Context, _, _ string, payload []byte) hookResult {
					return captureHook(ctx, fake, repo, payload)
				})
			close(updates)
			var state hookUpdate
			for next := range updates {
				state = next
			}
			var output, diagnostic bytes.Buffer
			printCaptureHook(&output, &diagnostic, state.response, update.result)
			stdout, stderr := output.String(), diagnostic.String()
			if stdout != "{}\n" || strings.Contains(stdout+stderr, privateCaptureText) ||
				(test.diagnostic == "" && stderr != "") || !strings.Contains(stderr, test.diagnostic) {
				t.Fatalf("unexpected hook output %q, diagnostic %q", stdout, stderr)
			}
		})
	}
	infos, err := repo.ListSessions(t.Context())
	if err != nil || len(infos) != 1 {
		t.Fatalf("hook did not preserve exactly one session: %v, %v", infos, err)
	}
}

func TestHookBadArgumentsKeepAdapterResponse(t *testing.T) {
	repo, _, adapter := captureFixture(t)
	t.Chdir(repo.Root())
	adapter.Response = "{}\n"
	registry, err := agent.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"capture", "--hook", "fake", "--keep-raw"},
		{"capture", "--unrecognized", "--hook=fake"},
		{"capture", "--hook", "fake", "--session", privateCaptureText},
	} {
		var stdout, stderr bytes.Buffer
		runCaptureHook(time.Now(), args, strings.NewReader("{}"), &stdout, &stderr, registry,
			func(context.Context, string, string, []byte) hookResult {
				t.Error("invalid hook invocation started the worker")
				return hookWorkerFailed
			})
		if stdout.String() != "{}\n" || stderr.String() != "erga: invalid hook arguments\n" {
			t.Fatalf("invalid hook output: %q, diagnostic: %q", stdout.String(), stderr.String())
		}
	}
}

func invokeHookTest(registry agent.Registry, worker func(context.Context, string, string, []byte) hookResult) (string, string, time.Duration) {
	var stdout, stderr bytes.Buffer
	started := time.Now()
	runCaptureHook(started, []string{"capture", "--hook", "fake"},
		strings.NewReader("{}"), &stdout, &stderr, registry, worker)
	return stdout.String(), stderr.String(), time.Since(started)
}

func TestHookUnopenableRepositoryKeepsAdapterResponse(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	// A marker whose store cannot open gives a deterministic error even
	// when the test user can bypass filesystem permissions.
	if err := os.WriteFile(filepath.Join(project, ".erga"), []byte(privateCaptureText), 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := agent.NewRegistry(agenttest.Fake{ID: "fake", Response: "{}\n"})
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, _ := invokeHookTest(registry, func(context.Context, string, string, []byte) hookResult {
		t.Error("unopenable repository started the worker")
		return hookWorkerFailed
	})
	if stdout != "{}\n" || stderr != "erga: could not verify the hook repository\n" {
		t.Fatalf("unopenable repository: stdout %q, stderr %q", stdout, stderr)
	}
}

func TestHookEmptyErgaDirectoryStaysSilent(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	if err := os.Mkdir(filepath.Join(project, ".erga"), 0o700); err != nil {
		t.Fatal(err)
	}
	registry, err := agent.NewRegistry(agenttest.Fake{ID: "fake", Response: "{}\n"})
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, _ := invokeHookTest(registry, func(context.Context, string, string, []byte) hookResult {
		t.Error("empty .erga directory started the worker")
		return hookWorkerFailed
	})
	if stdout != "" || stderr != "" {
		t.Fatalf("empty .erga: stdout %q, stderr %q", stdout, stderr)
	}
}

func TestHookDamagedStore(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	ergaDir := filepath.Join(project, ".erga")
	if err := os.MkdirAll(filepath.Join(ergaDir, "store"), 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := agent.NewRegistry(agenttest.Fake{ID: "fake", Response: "{}\n"})
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, elapsed := invokeHookTest(registry, func(context.Context, string, string, []byte) hookResult {
		t.Error("damaged repository started the worker")
		return hookWorkerFailed
	})
	if stdout != "{}\n" || stderr != "erga: could not verify the hook repository\n" {
		t.Errorf("damaged store output: %q, diagnostic: %q", stdout, stderr)
	}
	if elapsed >= 200*time.Millisecond {
		t.Errorf("damaged store hook returned in %s, want under 200 ms", elapsed)
	}
	if _, err := os.Lstat(filepath.Join(ergaDir, "sessions")); !os.IsNotExist(err) {
		t.Errorf("hook should leave the sessions directory absent, stat error = %v", err)
	}
}
