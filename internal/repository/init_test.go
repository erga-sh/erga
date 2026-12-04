package repository

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

func TestInit(t *testing.T) {
	root := filepath.Join(t.TempDir(), "first-task")
	repo, err := Init(t.Context(), root, InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".erga")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{"config.json", "index", "sessions", "store", "work"}; !reflect.DeepEqual(names, want) {
		t.Errorf("repository layout = %v, want %v", names, want)
	}
	head, err := repo.WorkTree().Head(t.Context())
	if err != nil || head.Branch != storage.Branch("main") || head.Commit != "" {
		t.Errorf("HEAD = %+v, %v, want unborn main", head, err)
	}
	files, err := repo.WorkTree().Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantStatus := []storage.FileStatus{
		{Path: "task.json", Unstaged: storage.Untracked},
		{Path: "task.md", Unstaged: storage.Untracked},
	}
	if !reflect.DeepEqual(files, wantStatus) {
		t.Errorf("work tree status = %+v, want %+v", files, wantStatus)
	}
	taskJSON := filepath.Join(dir, "work", "task.json")
	before := readFile(t, taskJSON)
	first, err := task.Parse(before)
	if err != nil || first.Title != "first-task" || first.Status != task.Open {
		t.Errorf("first task = %+v, %v, want an open task titled first-task", first, err)
	}
	if got := string(readFile(t, filepath.Join(dir, "work", "task.md"))); got != task.MarkdownTemplate {
		t.Errorf("task.md = %q, want the task template", got)
	}
	if got := strings.TrimSpace(string(readFile(t, filepath.Join(dir, "config.json")))); got != "{}" {
		t.Errorf("config.json = %q, want an empty object", got)
	}
	if _, err := Init(t.Context(), root, InitOptions{}); !errors.Is(err, fs.ErrExist) {
		t.Errorf("second init = %v, want file exists", err)
	}
	if got := readFile(t, taskJSON); !bytes.Equal(got, before) {
		t.Errorf("task.json changed after the second init: got %s, want %s", got, before)
	}

	nested := filepath.Join(root, "nested")
	title := "independent task"
	nestedRepo, err := Init(t.Context(), nested, InitOptions{Title: &title})
	if err != nil {
		t.Fatal(err)
	}
	second, err := task.Parse(readFile(t, filepath.Join(nestedRepo.WorkTree().Path(), "task.json")))
	if err != nil || second.Title != title || second.ID == first.ID {
		t.Errorf("nested task = %+v, %v, want title %q and its own ID", second, err, title)
	}
	found, err := Discover(t.Context(), nested, "", false)
	if err != nil || found.Dir() != nestedRepo.Dir() {
		t.Errorf("Discover(%q) = %v, %v, want the nested repository", nested, found, err)
	}
}

func TestInitPrivateModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses default user permissions")
	}
	repo, err := Init(t.Context(), t.TempDir(), InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	err = repo.Locked(t.Context(), func(context.Context) error {
		return filepath.WalkDir(repo.Dir(), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			want := fs.FileMode(0o600)
			if entry.IsDir() {
				want = 0o700
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s permissions = %03o, want %03o", path, got, want)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitConcurrent(t *testing.T) {
	root := t.TempDir()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := Init(t.Context(), root, InitOptions{NoExclude: true})
			results <- err
		}()
	}
	var succeeded, existed int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, fs.ErrExist):
			existed++
		default:
			t.Errorf("init = %v", err)
		}
	}
	if succeeded != 1 || existed != 1 {
		t.Errorf("initializations = %d success, %d already exists, want one of each", succeeded, existed)
	}
	if _, err := Discover(t.Context(), root, "", false); err != nil {
		t.Errorf("open winning repository: %v", err)
	}
}

func TestInitGitExclude(t *testing.T) {
	for _, tc := range []struct {
		name      string
		noExclude bool
		locked    bool
	}{
		{name: "adds exclude"},
		{name: "disabled", noExclude: true},
		{name: "rolls back when exclude fails", locked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			runGit(t, root, "init")
			exclude := filepath.Join(root, ".git", "info", "exclude")
			if err := os.MkdirAll(filepath.Dir(exclude), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(exclude, []byte("existing-rule\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.locked {
				if err := os.WriteFile(exclude+".lock", nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Init(t.Context(), root, InitOptions{NoExclude: tc.noExclude})
			if tc.locked {
				if err == nil || !strings.Contains(err.Error(), "git exclude") {
					t.Fatalf("init = %v, want git exclude error", err)
				}
				if _, err := os.Lstat(filepath.Join(root, ".erga")); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf(".erga after failed init = %v, want no directory", err)
				}
				if err := os.Remove(exclude + ".lock"); err != nil {
					t.Fatal(err)
				}
				if _, err := Init(t.Context(), root, InitOptions{}); err != nil {
					t.Fatalf("retry after failed init: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			want := "existing-rule\n"
			if !tc.noExclude {
				want += ".erga/\n"
			}
			if got := string(readFile(t, exclude)); got != want {
				t.Errorf("Git exclude = %q, want %q", got, want)
			}
		})
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if errors.Is(err, exec.ErrNotFound) && os.Getenv("ERGA_REQUIRE_GIT") == "" {
		t.Skip("git executable not available")
	}
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), git, append([]string{"-C", dir}, args...)...)
	cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
