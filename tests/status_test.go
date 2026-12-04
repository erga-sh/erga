package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func newStatusFixture(t *testing.T, withCode bool) commitFixture {
	t.Helper()
	root := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required for comparison")
	}
	f := commitFixture{
		opts: options{dir: root}, git: git,
		work: filepath.Join(root, ".erga", "work"), store: filepath.Join(root, ".erga", "store"),
	}
	if withCode {
		f.gitCommand(t, exec.Command(git, "init", "--initial-branch=source"))
	}
	r := ergaWith(t, f.opts, "init", "--title", "status fixture")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	return f
}

func (f commitFixture) wantGitStatus(t *testing.T) {
	t.Helper()
	cmd := exec.Command(f.git, "--git-dir="+f.store, "--work-tree="+f.work, "status", "--short")
	cmd.Env = environ(t.TempDir(), []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_INDEX_FILE=" + filepath.Join(f.opts.dir, ".erga", "index"),
		"GIT_OPTIONAL_LOCKS=0",
	})
	cmd.Dir = f.work
	want, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, want)
	}
	r := ergaWith(t, f.opts, "status", "--short")
	r.wantCode(t, 0)
	r.wantStderr(t)
	if r.stdout != string(want) {
		r.errorf(t, "short status = %q, Git gives %q", r.stdout, want)
	}
}

func statusJSON(t *testing.T, opts options, warnings ...string) map[string]any {
	t.Helper()
	r := ergaWith(t, opts, "status", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t, warnings...)
	var got map[string]any
	r.wantJSON(t, &got)
	return got
}

func wantStatusField(t *testing.T, got map[string]any, field string, want any) {
	t.Helper()
	if value, ok := got[field]; !ok || !reflect.DeepEqual(value, want) {
		t.Errorf("status field %s = %#v (present %t), want %#v", field, value, ok, want)
	}
}

func TestStatusFresh(t *testing.T) {
	f := newStatusFixture(t, false)
	f.wantGitStatus(t)
	got := statusJSON(t, f.opts)
	data, err := os.ReadFile(filepath.Join(f.work, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	var task map[string]any
	if err := json.Unmarshal(data, &task); err != nil {
		t.Fatal(err)
	}
	wantStatusField(t, got, "branch", "main")
	wantStatusField(t, got, "commit", nil)
	wantStatusField(t, got, "task", map[string]any{"id": task["id"], "title": "status fixture", "status": "open"})
	wantStatusField(t, got, "changes", []any{
		map[string]any{"path": "task.json", "staged": "unmodified", "unstaged": "untracked"},
		map[string]any{"path": "task.md", "staged": "unmodified", "unstaged": "untracked"},
	})
	wantStatusField(t, got, "git_available", true)
	wantStatusField(t, got, "code", nil)

	r := ergaWith(t, f.opts, "status")
	r.wantCode(t, 0)
	r.wantStdout(t, "branch: main", task["id"].(string), "status fixture", "open", "untracked", "no code repository")
	r.wantStderr(t)
}

func TestStatusEmptyWorkTree(t *testing.T) {
	f := newStatusFixture(t, false)
	for _, name := range []string{"task.json", "task.md"} {
		if err := os.Remove(filepath.Join(f.work, name)); err != nil {
			t.Fatal(err)
		}
	}
	f.wantGitStatus(t)
	got := statusJSON(t, f.opts, "warning", "task.json")
	wantStatusField(t, got, "branch", "main")
	wantStatusField(t, got, "commit", nil)
	wantStatusField(t, got, "task", nil)
	wantStatusField(t, got, "changes", []any{})
}

func TestStatusChangesAndDetachedHead(t *testing.T) {
	f := newStatusFixture(t, false)
	f.write(t, "data.bin", "\x00original\xff")
	f.write(t, "removed", "remove")
	f.add(t, "-A")
	f.commit(t, "base").wantCode(t, 0)
	head := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	f.runGit(t, "update-ref", "--no-deref", "HEAD", head)
	f.wantGitStatus(t)
	wantStatusField(t, statusJSON(t, f.opts), "changes", []any{})

	f.write(t, "data.bin", "\x00staged\xfe")
	if err := os.Remove(filepath.Join(f.work, "removed")); err != nil {
		t.Fatal(err)
	}
	f.add(t, "data.bin", "removed")
	f.write(t, "data.bin", "\x00unstaged\xfd")
	f.write(t, "removed", "recreated")
	if err := os.Mkdir(filepath.Join(f.work, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(t, "nested/loose", "untracked")
	f.write(t, "z ü.txt", "untracked")

	f.wantGitStatus(t)
	got := statusJSON(t, f.opts)
	wantStatusField(t, got, "branch", nil)
	wantStatusField(t, got, "commit", head)
	wantStatusField(t, got, "changes", []any{
		map[string]any{"path": "data.bin", "staged": "modified", "unstaged": "modified"},
		map[string]any{"path": "nested/loose", "staged": "unmodified", "unstaged": "untracked"},
		map[string]any{"path": "removed", "staged": "deleted", "unstaged": "untracked"},
		map[string]any{"path": "z ü.txt", "staged": "unmodified", "unstaged": "untracked"},
	})
	r := ergaWith(t, f.opts, "status")
	r.wantCode(t, 0)
	r.wantStdout(t, "detached", head, "staged", "unstaged", "data.bin")
	r.wantStderr(t)
}

func TestStatusFileMode(t *testing.T) {
	f := newStatusFixture(t, false)
	if runtime.GOOS != "windows" {
		f.runGit(t, "config", "core.filemode", "true")
	}
	f.write(t, "script", "# script")
	f.add(t, "-A")
	f.commit(t, "base").wantCode(t, 0)
	for _, mode := range []os.FileMode{0o611, 0o711} {
		if err := os.Chmod(filepath.Join(f.work, "script"), mode); err != nil {
			t.Fatal(err)
		}
		f.wantGitStatus(t)
		got := statusJSON(t, f.opts)
		want := []any{}
		if runtime.GOOS != "windows" && mode&0o100 != 0 {
			want = append(want, map[string]any{"path": "script", "staged": "unmodified", "unstaged": "modified"})
		}
		wantStatusField(t, got, "changes", want)
	}
	f.add(t, "script")
	f.wantGitStatus(t)
	want := []any{}
	if runtime.GOOS != "windows" {
		want = append(want, map[string]any{"path": "script", "staged": "modified", "unstaged": "unmodified"})
	}
	wantStatusField(t, statusJSON(t, f.opts), "changes", want)
}

func TestStatusCodeReference(t *testing.T) {
	f := newStatusFixture(t, true)
	check := func(commit any, dirty, recoverable, available bool) {
		t.Helper()
		got := statusJSON(t, f.opts)
		roots := []any{}
		if commit != nil {
			roots = append(roots, commit)
		}
		wantStatusField(t, got, "git_available", true)
		wantStatusField(t, got, "code", map[string]any{
			"branch": "source", "commit": commit, "snapshot": nil, "path": ".", "remotes": []any{}, "roots": roots,
			"dirty": dirty, "recoverable": recoverable, "available": available,
		})
	}
	check(nil, false, true, false)
	f.gitCommand(t, exec.Command(f.git, "-c", "user.name=Code Author", "-c", "user.email=code@example.com",
		"commit", "--allow-empty", "-m", "source"))
	head := strings.TrimSpace(f.gitCommand(t, exec.Command(f.git, "rev-parse", "HEAD")))
	check(head, false, true, true)
	r := ergaWith(t, f.opts, "status")
	r.wantCode(t, 0)
	r.wantStdout(t, "source", head, "(recoverable, available)")
	r.wantStderr(t)

	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, "dirty.bin"), []byte{0, 0xff})
	check(head, true, false, true)
	r = ergaWith(t, f.opts, "status")
	r.wantCode(t, 0)
	r.wantStdout(t, "uncommitted changes", "(not recoverable, available)")
	r.wantStderr(t)
}

func TestStatusWithoutGit(t *testing.T) {
	opts := options{dir: t.TempDir(), env: []string{"PATH=" + t.TempDir()}}
	r := ergaWith(t, opts, "init", "--no-exclude")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	got := statusJSON(t, opts, "git executable not available")
	wantStatusField(t, got, "git_available", false)
	wantStatusField(t, got, "code", nil)
	r = ergaWith(t, opts, "status", "--short")
	r.wantCode(t, 0)
	r.wantStdout(t, "?? task.json\n?? task.md\n")
	r.wantStderr(t)
}

func TestStatusUsage(t *testing.T) {
	for _, args := range [][]string{{"status", "--short", "--json"}, {"status", "extra"}} {
		r := erga(t, args...)
		r.wantCode(t, 2)
		r.wantStdout(t)
		r.wantStderr(t, "usage:")
	}
	r := erga(t, "status")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "repository")
}

func TestStatusStagedRename(t *testing.T) {
	t.Run("nonempty file", func(t *testing.T) {
		f := newStatusFixture(t, false)
		f.write(t, "old name", "original contents")
		f.add(t, "-A")
		f.commit(t, "base").wantCode(t, 0)
		if err := os.Rename(filepath.Join(f.work, "old name"), filepath.Join(f.work, "new name")); err != nil {
			t.Fatal(err)
		}
		f.add(t, "-A")
		f.wantGitStatus(t)
		wantStatusField(t, statusJSON(t, f.opts), "changes", []any{
			map[string]any{"path": "new name", "old_path": "old name", "staged": "renamed", "unstaged": "unmodified"},
		})
	})

	t.Run("empty files", func(t *testing.T) {
		f := newStatusFixture(t, false)
		f.write(t, "a", "")
		f.add(t, "-A")
		f.commit(t, "base").wantCode(t, 0)
		if err := os.Remove(filepath.Join(f.work, "a")); err != nil {
			t.Fatal(err)
		}
		f.write(t, "b", "")
		f.add(t, "-A")
		f.wantGitStatus(t)
	})
}

func TestStatusTypeChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks can require extra privileges on Windows")
	}
	f := newStatusFixture(t, false)
	f.write(t, "target", "contents")
	f.write(t, "link", "target")
	f.add(t, "-A")
	f.commit(t, "base").wantCode(t, 0)
	if err := os.Remove(filepath.Join(f.work, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", filepath.Join(f.work, "link")); err != nil {
		t.Fatal(err)
	}
	f.wantGitStatus(t)
	wantStatusField(t, statusJSON(t, f.opts), "changes", []any{
		map[string]any{"path": "link", "staged": "unmodified", "unstaged": "type_changed"},
	})
}

func TestStatusMissingTask(t *testing.T) {
	f := newStatusFixture(t, false)
	f.add(t, "-A")
	f.commit(t, "base").wantCode(t, 0)
	if err := os.Remove(filepath.Join(f.work, "task.json")); err != nil {
		t.Fatal(err)
	}
	f.wantGitStatus(t)
	got := statusJSON(t, f.opts, "warning", "task.json")
	wantStatusField(t, got, "task", nil)
	wantStatusField(t, got, "changes", []any{
		map[string]any{"path": "task.json", "staged": "unmodified", "unstaged": "deleted"},
	})
}
