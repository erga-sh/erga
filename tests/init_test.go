package tests

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	opts := options{dir: root}
	r := ergaWith(t, opts, "init")
	r.wantCode(t, 0)
	r.wantStdout(t)
	if _, err := exec.LookPath("git"); err == nil {
		r.wantStderr(t)
	} else {
		r.wantStderr(t, "warning: skipping Git exclusion")
	}

	dir := filepath.Join(root, ".erga")
	work := filepath.Join(dir, "work")
	if got := taskTitle(t, work); got != filepath.Base(root) {
		t.Errorf("title = %q, want %q", got, filepath.Base(root))
	}
	entries, err := os.ReadDir(work)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name() != "task.json" || entries[1].Name() != "task.md" {
		t.Errorf("work tree entries = %v, want task.json and task.md", entries)
	}

	before := initSnapshot(t, dir)
	r = ergaWith(t, opts, "init", "--title", "replacement")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "repository already exists")
	if !maps.Equal(before, initSnapshot(t, dir)) {
		t.Error("repeat init changed the repository")
	}
}

func TestInitWithoutGit(t *testing.T) {
	t.Parallel()
	opts := options{env: []string{"PATH=" + t.TempDir()}}
	r := ergaWith(t, opts, "init")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t, "warning: skipping Git exclusion")
	r = ergaWith(t, opts, "init", "--no-exclude")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
}

func TestInitInGitWorkTree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		noExclude bool
	}{
		{name: "add exclusion"},
		{name: "skip exclusion", noExclude: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			gitRun(t, root, "init", "--template=")
			exclude := filepath.Join(root, ".git", "info", "exclude")
			if err := os.MkdirAll(filepath.Dir(exclude), 0o700); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, exclude, "# existing rules\n")
			ignore := filepath.Join(root, ".gitignore")
			writeFixture(t, ignore, "*.tmp\n")
			gitRun(t, root, "add", ".gitignore")

			args := []string{"-C", root, "init", "nested", "--title", "a separate task"}
			if tc.noExclude {
				args = append(args, "--no-exclude")
			}
			r := ergaWith(t, options{env: []string{"ERGA_DIR=unused"}}, args...)
			r.wantCode(t, 0)
			r.wantStdout(t)
			r.wantStderr(t)
			if got := taskTitle(t, filepath.Join(root, "nested", ".erga", "work")); got != "a separate task" {
				t.Errorf("title = %q, want a separate task", got)
			}
			want := "# existing rules\n"
			if !tc.noExclude {
				want += ".erga/\n"
				gitRun(t, root, "check-ignore", "nested/.erga/work/task.md")
			}
			if got := strings.ReplaceAll(readFixture(t, exclude), "\r\n", "\n"); got != want {
				t.Errorf("exclude = %q, want %q", got, want)
			}
			if got := readFixture(t, ignore); got != "*.tmp\n" {
				t.Errorf(".gitignore changed to %q", got)
			}
		})
	}
}

func taskTitle(t *testing.T, work string) string {
	t.Helper()
	var task struct{ Title string }
	if err := json.Unmarshal([]byte(readFixture(t, filepath.Join(work, "task.json"))), &task); err != nil {
		t.Fatal(err)
	}
	return task.Title
}

func initSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string)
	err := fs.WalkDir(os.DirFS(dir), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			path += "/"
			snapshot[path] = ""
		} else {
			snapshot[path] = readFixture(t, filepath.Join(dir, filepath.FromSlash(path)))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
