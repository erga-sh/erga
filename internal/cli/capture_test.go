package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/session"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

const privateCaptureText = "sensitive adapter input"

func TestManualCapturePublication(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	ctx := t.Context()
	tree := repo.WorkTree()
	headBefore, err := tree.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	statusBefore, err := tree.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) (int, string, string) {
		return invokeFakeCapture(t, repo, adapter, args...)
	}

	code, stdout, stderr := call("--latest", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("capture: %d %q", code, stderr)
	}
	var first struct {
		ID, Revision string
		Changed      bool
	}
	if err := json.Unmarshal([]byte(stdout), &first); err != nil || !first.Changed || len(first.Revision) != 64 {
		t.Fatalf("capture output: %q, %v", stdout, err)
	}
	base := filepath.Join(repo.Dir(), "sessions", first.ID)
	normalized := filepath.Join(base, "normalized", first.Revision+".jsonl")
	if _, err := os.Stat(filepath.Join(base, "raw")); !os.IsNotExist(err) {
		t.Fatalf("expected no raw directory, got %v", err)
	}
	wantRaw, err := os.ReadFile(ref.Source)
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = call("--session", ref.VendorID, "--keep-raw")
	if code != 0 || stdout != "unchanged "+first.ID+"\n" || stderr != "" {
		t.Fatalf("repeat capture: %d %q %q", code, stdout, stderr)
	}
	rawFiles, err := filepath.Glob(filepath.Join(base, "raw", "*"))
	if err != nil || len(rawFiles) != 1 {
		t.Fatalf("raw files: %v, %v", rawFiles, err)
	}
	got, err := os.ReadFile(rawFiles[0])
	if err != nil || !bytes.Equal(got, wantRaw) {
		t.Fatalf("raw bytes differ: %v", err)
	}
	code, stdout, stderr = call("--latest")
	if code != 0 || stdout != "unchanged "+first.ID+"\n" || stderr != "" {
		t.Fatalf("repeat without raw: %d %q %q", code, stdout, stderr)
	}
	if _, err := os.Stat(rawFiles[0]); err != nil {
		t.Fatal(err)
	}

	adapter.CaptureFunc = func(_ context.Context, _ agent.SessionRef, _ string, _ io.Reader, dst io.Writer) error {
		_, err := io.WriteString(dst, privateCaptureText)
		return errors.Join(err, errors.New(privateCaptureText))
	}
	code, stdout, _ = call("--latest", "--keep-raw", "--json")
	if code != 1 || stdout != "" {
		t.Fatalf("partial capture: %d %q", code, stdout)
	}
	infos, err := repo.ListSessions(context.Background())
	if err != nil || len(infos) != 1 || infos[0].ID != first.ID || infos[0].Revision != first.Revision {
		t.Fatalf("catalog changed after failure: %+v, %v", infos, err)
	}
	data, err := repo.WorkTree().ReadFile(context.Background(), storage.State{Kind: storage.WorkTreeState}, "task.json")
	if err != nil {
		t.Fatal(err)
	}
	current, err := task.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := repo.PendingSessions(context.Background(), current.ID)
	if err != nil || len(pending) != 1 || pending[0].ID != first.ID || pending[0].Revision != first.Revision {
		t.Fatalf("pending capture changed after repeat or failure: %+v, %v", pending, err)
	}
	headAfter, err := tree.Head(ctx)
	if err != nil || headAfter != headBefore {
		t.Fatalf("capture changed HEAD: %v, %v", headAfter, err)
	}
	statusAfter, err := tree.Status(ctx)
	if err != nil || !slices.Equal(statusAfter, statusBefore) {
		t.Fatalf("capture changed work tree or index status: %v, %v", statusAfter, err)
	}
	original, err := os.ReadFile(ref.Source)
	if err != nil || !bytes.Equal(original, wantRaw) {
		t.Fatalf("capture changed vendor original: %v", err)
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{base: 0700, normalized: 0600, rawFiles[0]: 0600} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != mode {
				t.Errorf("%s: mode %o, want %o", path, info.Mode().Perm(), mode)
			}
		}
	}
}

func TestManualCaptureSelectionAndAssociation(t *testing.T) {
	t.Run("no current task", func(t *testing.T) {
		repo, _, adapter := captureFixture(t)
		if err := os.Remove(filepath.Join(repo.Dir(), "work", "task.json")); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
		if code != 1 || stdout != "" || !strings.Contains(stderr, "current task") {
			t.Fatalf("got %d %q %q", code, stdout, stderr)
		}
	})
	for _, name := range []string{"missing id", "ambiguous id", "outside project", "nested repository", "source outside project", "oversized source"} {
		t.Run(name, func(t *testing.T) {
			repo, ref, adapter := captureFixture(t)
			refs := []agent.SessionRef{ref}
			args := []string{"--session", ref.VendorID}
			switch name {
			case "missing id":
				args[1] = "absent"
			case "ambiguous id":
				duplicate := ref
				duplicate.Key += "-duplicate"
				refs = append(refs, duplicate)
			case "outside project":
				refs[0].Project = t.TempDir()
			case "nested repository":
				child := filepath.Join(repo.Root(), "nested")
				if _, err := repository.Init(context.Background(), child, repository.InitOptions{NoExclude: true}); err != nil {
					t.Fatal(err)
				}
				refs[0].Project = child
			case "source outside project":
				refs[0].Source = filepath.Join(t.TempDir(), "outside.jsonl")
				if err := os.WriteFile(refs[0].Source, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "oversized source":
				if err := os.Truncate(ref.Source, (512<<20)+1); err != nil {
					t.Fatal(err)
				}
			}
			adapter.SessionsFunc = func(context.Context, string) ([]agent.SessionRef, error) { return refs, nil }
			adapter.CaptureFunc = func(context.Context, agent.SessionRef, string, io.Reader, io.Writer) error {
				t.Fatal("invalid source reached the adapter")
				return nil
			}
			code, stdout, stderr := invokeFakeCapture(t, repo, adapter, args...)
			if code != 1 || stdout != "" || stderr == "" {
				t.Fatalf("got %d %q %q", code, stdout, stderr)
			}
			if name == "oversized source" && !strings.Contains(stderr, "512 MiB") {
				t.Fatalf("missing size limit in %q", stderr)
			}
		})
	}
}

func TestManualCaptureLatestAssociation(t *testing.T) {
	for _, name := range []string{"git unavailable", "foreign project"} {
		t.Run(name, func(t *testing.T) {
			repo, older, adapter := captureFixture(t)
			newer := older
			newer.Key, newer.VendorID = "newer", "newer-run"
			newer.StartedAt = older.StartedAt.Add(time.Hour)
			newer.Project = t.TempDir()
			if name == "git unavailable" {
				newer.Project = filepath.Join(repo.Root(), "private-project")
				if err := os.MkdirAll(filepath.Join(newer.Project, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", t.TempDir())
			}
			adapter.SessionsFunc = func(context.Context, string) ([]agent.SessionRef, error) {
				return []agent.SessionRef{newer, older}, nil
			}
			code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
			infos, err := repo.ListSessions(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if name == "git unavailable" {
				if code != ExitFailure || stdout != "" ||
					stderr != "erga: could not verify session project association\n" || len(infos) != 0 {
					t.Fatalf("got %d %q %q, with %d sessions", code, stdout, stderr, len(infos))
				}
			} else if code != ExitOK || !strings.HasPrefix(stdout, "captured ") || stderr != "" || len(infos) != 1 {
				t.Fatalf("got %d %q %q, with %d sessions", code, stdout, stderr, len(infos))
			}
		})
	}
}

func captureFixture(t *testing.T) (*repository.Repository, agent.SessionRef, agenttest.Fake) {
	t.Helper()
	repo, err := repository.Init(context.Background(), t.TempDir(), repository.InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	ref := agent.SessionRef{Key: "key", VendorID: "example-run", Project: repo.Root(), Source: filepath.Join(repo.Root(), "transcript.jsonl")}
	if err := os.WriteFile(ref.Source, []byte(privateCaptureText+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	adapter := agenttest.Fake{ID: "fake",
		SessionsFunc: func(_ context.Context, project string) ([]agent.SessionRef, error) {
			if project != repo.Root() {
				t.Fatalf("project = %q, want %q", project, repo.Root())
			}
			return []agent.SessionRef{ref}, nil
		},
		CaptureFunc: func(_ context.Context, ref agent.SessionRef, id string, source io.Reader, dst io.Writer) error {
			text, err := io.ReadAll(source)
			if err != nil {
				return err
			}
			encoder := session.NewEncoder(dst)
			if err := encoder.WriteHeader(session.Header{ID: id, Agent: "fake", VendorFormat: "test/1", Project: ref.Project}); err != nil {
				return err
			}
			return encoder.WriteEvent(session.Event{Kind: session.Message, Seq: 1, Role: "user", Text: string(text)})
		},
	}
	return repo, ref, adapter
}

func invokeFakeCapture(t *testing.T, repo *repository.Repository, adapter agenttest.Fake, args ...string) (int, string, string) {
	t.Helper()
	registry, err := agent.NewRegistry(adapter)
	if err != nil {
		t.Fatal(err)
	}
	var output, diagnostic bytes.Buffer
	in := invocation{dir: repo.Root(), stdout: &output, stderr: &diagnostic}
	err = runCaptureWithAdapters(in, append([]string{"--agent", adapter.Name()}, args...), registry)
	code := reportError(&diagnostic, "capture", err)
	if strings.Contains(output.String()+diagnostic.String(), privateCaptureText) {
		t.Fatal("capture disclosed private transcript text")
	}
	return code, output.String(), diagnostic.String()
}

func TestManualCaptureRejectsTruncatedSnapshot(t *testing.T) {
	repo, _, adapter := captureFixture(t)
	normalize := adapter.CaptureFunc
	adapter.CaptureFunc = func(ctx context.Context, ref agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
		if err := os.Truncate(ref.Source, 0); err != nil {
			t.Fatal(err)
		}
		return normalize(ctx, ref, id, src, dst)
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest", "--keep-raw")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "source changed") {
		t.Fatalf("got %d %q %q", code, stdout, stderr)
	}
	infos, err := repo.ListSessions(context.Background())
	if err != nil || len(infos) != 0 {
		t.Fatalf("partial session found: %+v, %v", infos, err)
	}
}

func TestManualCaptureReadsOnlyInitialPrefix(t *testing.T) {
	repo, _, adapter := captureFixture(t)
	normalize := adapter.CaptureFunc
	adapter.CaptureFunc = func(ctx context.Context, ref agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
		f, err := os.OpenFile(ref.Source, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString("appended after snapshot\n")
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
		return normalize(ctx, ref, id, src, dst)
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 || !strings.HasPrefix(stdout, "captured ") || stderr != "" {
		t.Fatalf("got %d %q %q", code, stdout, stderr)
	}
	id := strings.TrimSpace(strings.TrimPrefix(stdout, "captured "))
	err := repo.ReadSession(context.Background(), id, "", func(_ repository.SessionInfo, dec *session.Decoder) error {
		if dec == nil {
			return errors.New("missing normalized capture")
		}
		event, err := dec.ReadEvent()
		if err == nil && event.Text != privateCaptureText+"\r\n" {
			t.Error("captured bytes appended after the snapshot")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestManualCaptureSweepsUnderLock(t *testing.T) {
	ctx := context.Background()
	repo, _, adapter := captureFixture(t)
	code, _, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 {
		t.Fatal(stderr)
	}

	orphan := filepath.Join(repo.Dir(), "sessions", ".tmp-interrupted")
	if err := os.WriteFile(orphan, []byte(privateCaptureText), 0600); err != nil {
		t.Fatal(err)
	}
	err := repo.Locked(ctx, func(context.Context) error {
		code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
		if code != 1 || stdout != "" || !strings.Contains(stderr, "locked") {
			t.Errorf("contended capture: %d %q %q", code, stdout, stderr)
		}
		if _, err := os.Stat(orphan); err != nil {
			t.Error("contended capture touched orphan")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 || !strings.HasPrefix(stdout, "unchanged ") || stderr != "" {
		t.Fatalf("retry: %d %q %q", code, stdout, stderr)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("capture did not sweep orphan: %v", err)
	}
}

func TestManualCaptureGitAssociation(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required for work tree fixtures")
	}
	repo, ref, adapter := captureFixture(t)
	project := t.TempDir()
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), git, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit(project, "init")
	project, err = filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetConfig(t.Context(), "code.path", project); err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(project, "subdir")
	ref.Project = subdir
	if err := os.Mkdir(subdir, 0700); err != nil {
		t.Fatal(err)
	}
	adapter.SessionsFunc = func(_ context.Context, got string) ([]agent.SessionRef, error) {
		if got != project {
			t.Fatalf("adapter project %q, want %q", got, project)
		}
		return []agent.SessionRef{ref}, nil
	}
	adapter.DetectFunc = func(context.Context) (agent.Detection, error) {
		return agent.Detection{Installed: true, SessionStore: repo.Root()}, nil
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 || !strings.HasPrefix(stdout, "captured ") || stderr != "" {
		t.Fatalf("configured project capture: %d %q %q", code, stdout, stderr)
	}
	runGit(subdir, "init")
	code, stdout, stderr = invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "project association") {
		t.Fatalf("nested work tree capture: %d %q %q", code, stdout, stderr)
	}
}

func TestManualCaptureRetainsUnreadSourceTail(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	const complete, tail = "complete record\n", "incomplete tail"
	if err := os.WriteFile(ref.Source, []byte(complete+tail), 0600); err != nil {
		t.Fatal(err)
	}
	normalize := adapter.CaptureFunc
	adapter.CaptureFunc = func(ctx context.Context, ref agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
		return normalize(ctx, ref, id, io.LimitReader(src, int64(len(complete))), dst)
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest", "--keep-raw")
	if code != 0 || !strings.HasPrefix(stdout, "captured ") || stderr != "" {
		t.Fatalf("got %d %q %q", code, stdout, stderr)
	}
	id := strings.TrimSpace(strings.TrimPrefix(stdout, "captured "))
	files, err := filepath.Glob(filepath.Join(repo.Dir(), "sessions", id, "raw", "*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("raw files: %v, %v", files, err)
	}
	raw, err := os.ReadFile(files[0])
	if err != nil || string(raw) != complete+tail {
		t.Fatalf("raw retention omitted part of the selected prefix: %v", err)
	}
}

func TestManualCaptureStreamsLargeSource(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	const size = 72 << 20 // Larger than the hook limit and valid in manual mode.
	if err := os.Truncate(ref.Source, size); err != nil {
		t.Fatal(err)
	}
	adapter.CaptureFunc = func(_ context.Context, ref agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
		n, err := io.Copy(io.Discard, src)
		if err != nil {
			return err
		}
		if n != size {
			t.Errorf("streamed %d bytes, want %d", n, size)
		}
		return session.NewEncoder(dst).WriteHeader(session.Header{
			ID: id, Agent: "fake", VendorFormat: "test/1", Project: ref.Project,
		})
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 || !strings.HasPrefix(stdout, "captured ") || stderr != "" {
		t.Fatalf("got %d %q %q", code, stdout, stderr)
	}
}

func TestManualCaptureSymlinks(t *testing.T) {
	repo, ref, adapter := captureFixture(t)
	projectAlias := filepath.Join(t.TempDir(), "project")
	if err := os.Symlink(repo.Root(), projectAlias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	ref.Project = projectAlias
	ref.Source = filepath.Join(projectAlias, filepath.Base(ref.Source))
	adapter.SessionsFunc = func(context.Context, string) ([]agent.SessionRef, error) {
		return []agent.SessionRef{ref}, nil
	}
	code, stdout, stderr := invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 0 || !strings.HasPrefix(stdout, "captured ") || stderr != "" {
		t.Fatalf("project alias capture: %d %q %q", code, stdout, stderr)
	}
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, []byte(privateCaptureText), 0600); err != nil {
		t.Fatal(err)
	}
	ref.Source = filepath.Join(repo.Root(), "source-link.jsonl")
	if err := os.Symlink(outside, ref.Source); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = invokeFakeCapture(t, repo, adapter, "--latest")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "session source") {
		t.Fatalf("source escape: %d %q %q", code, stdout, stderr)
	}
}
