package code

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDiscover(t *testing.T) {
	root := initCode(t)
	outside := t.TempDir()
	nested := filepath.Join(root, "nested")
	makeFile(t, filepath.Join(nested, ".erga", "task"), "task")

	t.Run("containing worktree", func(t *testing.T) {
		ref := reference(t, nested, "")
		if ref.Path != ".." || ref.Dirty {
			t.Fatalf("reference = %+v, want relative path .. and clean code", ref)
		}
	})
	t.Run("configured path relative to erga", func(t *testing.T) {
		ref := reference(t, nested, "..")
		if ref.Path != ".." {
			t.Fatalf("path = %q, want ..", ref.Path)
		}
	})
	t.Run("configured worktree outside erga", func(t *testing.T) {
		other := filepath.Join(outside, "code")
		git(t, outside, "init", "-b", "main", other)
		ref := reference(t, outside, other)
		if ref.Path != "code" {
			t.Fatalf("path = %q, want code", ref.Path)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		repo, err := Discover(t.Context(), outside, "")
		if repo != nil || err != nil {
			t.Fatalf("discover = %v, %v, want no repository", repo, err)
		}
	})
	t.Run("bare repository", func(t *testing.T) {
		bare := filepath.Join(outside, "bare")
		git(t, outside, "init", "--bare", bare)
		repo, err := Discover(t.Context(), bare, "")
		if repo != nil || err != nil {
			t.Fatalf("discover = %v, %v, want no repository", repo, err)
		}
	})
	t.Run("missing configured directory", func(t *testing.T) {
		if _, err := Discover(t.Context(), root, "missing"); err == nil {
			t.Fatal("discover succeeded for missing directory")
		}
	})
}

func TestGitUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	repo, err := Discover(t.Context(), t.TempDir(), "")
	if repo != nil || !errors.Is(err, ErrGitUnavailable) {
		t.Fatalf("discover = %v, %v, want ErrGitUnavailable", repo, err)
	}
}

func TestReferenceStates(t *testing.T) {
	for _, state := range []struct {
		name, branch string
		dirty        bool
	}{
		{name: "clean", branch: "main"},
		{name: "unstaged", branch: "main", dirty: true},
		{name: "staged", branch: "main", dirty: true},
		{name: "untracked", branch: "main", dirty: true},
		{name: "unborn", branch: "main"},
		{name: "detached"},
	} {
		t.Run(state.name, func(t *testing.T) {
			root := initCode(t)
			var head, first string
			if state.name != "unborn" {
				first = commitFile(t, root)
				git(t, root, "commit", "--allow-empty", "-m", "second")
				head = git(t, root, "rev-parse", "HEAD")
			}
			switch state.name {
			case "unstaged":
				makeFile(t, filepath.Join(root, "tracked"), "new content")
			case "staged":
				makeFile(t, filepath.Join(root, "tracked"), "new content")
				git(t, root, "add", "tracked")
			case "untracked":
				makeFile(t, filepath.Join(root, "untracked"), "new file")
			case "detached":
				git(t, root, "checkout", "--detach", head)
			}
			makeFile(t, filepath.Join(root, ".erga", "task"), "task")
			indexPath := filepath.Join(root, ".git", "index")
			before := readIndex(t, indexPath)
			ref := reference(t, root, "")
			after := readIndex(t, indexPath)
			if !bytes.Equal(before, after) {
				t.Fatal("reading a reference changed the Git index")
			}
			if ref.Commit != head || ref.Branch != state.branch || ref.Dirty != state.dirty ||
				ref.Recoverable() != !state.dirty || ref.Path != "." {
				t.Fatalf("reference = %+v, want commit %q, branch %q, dirty %t and path .", ref, head, state.branch, state.dirty)
			}
			var roots []string
			if first != "" {
				roots = []string{first}
			}
			if !reflect.DeepEqual(ref.Roots, roots) || len(ref.Remotes) != 0 {
				t.Fatalf("roots = %v, want %v, and no remotes (got %v)", ref.Roots, roots, ref.Remotes)
			}
		})
	}
}

func TestReferenceRepositoryRoots(t *testing.T) {
	root := initCode(t)
	first := commitFile(t, root)
	second := git(t, root, "commit-tree", "HEAD^{tree}", "-m", "disconnected root")
	git(t, root, "branch", "disconnected", second)
	ref := reference(t, root, "")
	if len(ref.Roots) != 2 || !slices.Contains(ref.Roots, first) || !slices.Contains(ref.Roots, second) {
		t.Fatalf("roots = %v, want %s and %s", ref.Roots, first, second)
	}
	git(t, root, "commit", "--allow-empty", "-m", "shallow tip")
	shallow := filepath.Join(t.TempDir(), "shallow")
	git(t, root, "clone", "--no-local", "--depth=1", "--branch=main", root, shallow)
	if ref := reference(t, shallow, ""); len(ref.Roots) != 0 {
		t.Fatalf("shallow boundary reported as a root: %v", ref.Roots)
	}
}

func TestReferenceIgnoresAuxiliaryRoots(t *testing.T) {
	root := initCode(t)
	first := commitFile(t, root)
	makeFile(t, filepath.Join(root, "untracked"), "work in progress")
	git(t, root, "stash", "push", "--include-untracked")
	git(t, root, "notes", "add", "-m", "note")
	if ref := reference(t, root, ""); !slices.Equal(ref.Roots, []string{first}) {
		t.Fatalf("roots = %v, want only %s", ref.Roots, first)
	}
}

func TestReferenceIncludesDetachedRoot(t *testing.T) {
	root := initCode(t)
	first := commitFile(t, root)
	detached := git(t, root, "commit-tree", "HEAD^{tree}", "-m", "unreferenced root")
	git(t, root, "checkout", "--detach", detached)
	ref := reference(t, root, "")
	if len(ref.Roots) != 2 || !slices.Contains(ref.Roots, first) || !slices.Contains(ref.Roots, detached) {
		t.Fatalf("roots = %v, want %s and %s", ref.Roots, first, detached)
	}
}

func TestReferenceSanitizesRemotes(t *testing.T) {
	root := initCode(t)
	git(t, root, "remote", "add", "origin", "https://fixture-user:fixture-password@example.invalid/org/repo.git?token=fixture-query#fixture-fragment")
	git(t, root, "remote", "set-url", "--push", "origin", "git@example.invalid:org/repo.git")
	git(t, root, "remote", "add", "backup", "ssh://fixture-user@[::1]:2222/team/repo.git")
	git(t, root, "remote", "add", "malformed", "https://fixture-user:fixture-password@bad%host/team/repo.git")
	git(t, root, "remote", "add", "helper", "ext::fixture-password")
	git(t, root, "config", "--add", "remote.backup.url", "git://example.invalid/team/repo.git")

	ref := reference(t, root, "")
	want := []string{
		"git://example.invalid/team/repo.git",
		"https://example.invalid/org/repo.git",
		"example.invalid:org/repo.git",
		"ssh://[::1]:2222/team/repo.git",
	}
	if len(ref.Remotes) != len(want) {
		t.Fatalf("got %d sanitized remotes, want %d", len(ref.Remotes), len(want))
	}
	for _, remote := range ref.Remotes {
		if strings.Contains(remote, "fixture-") || strings.Contains(remote, "@") {
			t.Fatal("code reference contains a remote credential")
		}
	}
	for _, remote := range want {
		if !slices.Contains(ref.Remotes, remote) {
			t.Errorf("missing sanitized remote %q", remote)
		}
	}
}

func TestReferenceIgnoresGitEnvironment(t *testing.T) {
	root := initCode(t)
	commitFile(t, root)
	foreign := initCode(t)
	config := filepath.Join(t.TempDir(), "global.config")
	makeFile(t, config, "[remote \"unexpected\"]\nurl = https://unexpected.invalid\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
	t.Setenv("GIT_WORK_TREE", foreign)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "status.showUntrackedFiles")
	t.Setenv("GIT_CONFIG_VALUE_0", "no")

	makeFile(t, filepath.Join(root, "untracked"), "untracked file")
	ref := reference(t, root, "")
	if ref.Commit == "" || !ref.Dirty || len(ref.Remotes) != 0 {
		t.Fatalf("reference = %+v, want the actual worktree and no global remotes", ref)
	}
}

func TestReferenceDoesNotRunLocalHelpers(t *testing.T) {
	root := initCode(t)
	makeFile(t, filepath.Join(root, ".gitattributes"), "tracked filter=probe\n")
	makeFile(t, filepath.Join(root, "tracked"), "first")
	git(t, root, "add", ".")
	git(t, root, "commit", "-m", "initial")
	git(t, root, "config", "filter.probe.clean", "echo ran > filter-ran && cat")
	git(t, root, "config", "core.fsmonitor", "./.git/monitor-hook")
	makeFile(t, filepath.Join(root, ".git", "monitor-hook"), "#!/bin/sh\necho ran > monitor-ran\n")
	if err := os.Chmod(filepath.Join(root, ".git", "monitor-hook"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A same-size edit forces Git to compare the file with the index.
	makeFile(t, filepath.Join(root, "tracked"), "other")
	if ref := reference(t, root, ""); !ref.Dirty {
		t.Fatal("reference missed a worktree edit")
	}
	for _, name := range []string{"filter-ran", "monitor-ran"} {
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Git ran a configured helper or could not check its output: %v", err)
		}
	}
}

func TestExcludeErgaLinkedWorktree(t *testing.T) {
	root := initCode(t)
	head := commitFile(t, root)
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, root, "worktree", "add", "-b", "linked", linked)
	exclude := filepath.Join(root, ".git", "info", "exclude")
	makeFile(t, exclude, "# existing rule without final newline")
	makeFile(t, filepath.Join(linked, ".erga", "task"), "task")
	repo := discover(t, linked, "")
	ref, err := repo.Reference(t.Context())
	if err != nil || ref.Dirty || ref.Commit != head || ref.Branch != "linked" {
		t.Fatalf("linked reference = %+v, %v", ref, err)
	}
	for range 2 {
		if err := repo.ExcludeErga(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(exclude)
	if err != nil || string(got) != "# existing rule without final newline\n.erga/\n" {
		t.Fatalf("exclude = %q, %v", got, err)
	}
	if status := git(t, linked, "status", "--porcelain"); status != "" {
		t.Fatalf("unignored linked worktree state: %q", status)
	}
}

func TestReferenceIgnoresTrackedErgaFiles(t *testing.T) {
	root := initCode(t)
	commitFile(t, root)
	makeFile(t, filepath.Join(root, ".erga", "task"), "task")
	git(t, root, "add", "-f", ".erga/task")
	if ref := reference(t, root, ""); ref.Dirty {
		t.Fatal("staged .erga file made code dirty")
	}
}

func TestExcludeDoesNotFollowSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation may require elevated privileges on Windows")
	}
	for _, name := range []string{"exclude", "info"} {
		t.Run(name, func(t *testing.T) {
			root := initCode(t)
			info := filepath.Join(root, ".git", "info")
			tracked := filepath.Join(root, "tracked", "exclude")
			makeFile(t, tracked, "tracked data")
			git(t, root, "add", "tracked")
			git(t, root, "commit", "-m", "initial")
			link, target := filepath.Join(info, "exclude"), tracked
			if name == "info" {
				link, target = info, filepath.Dir(tracked)
			}
			if err := os.RemoveAll(link); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if err := discover(t, root, "").ExcludeErga(t.Context()); err == nil {
				t.Fatal("exclude followed a symlink")
			}
			got, err := os.ReadFile(tracked)
			if err != nil || string(got) != "tracked data" {
				t.Fatalf("tracked file = %q, %v", got, err)
			}
		})
	}
}

func TestExcludeLeavesTrackedGitMetadataAlone(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-b", "main", "--separate-git-dir", filepath.Join(root, "metadata"))
	exclude := filepath.Join(root, "metadata", "info", "exclude")
	makeFile(t, exclude, "tracked data")
	git(t, root, "add", "metadata/info/exclude")
	if err := discover(t, root, "").ExcludeErga(t.Context()); err == nil {
		t.Fatal("exclude path is tracked but write succeeded")
	}
	got, err := os.ReadFile(exclude)
	if err != nil || string(got) != "tracked data" {
		t.Fatalf("tracked file = %q, %v", got, err)
	}
}

func readIndex(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return data
}

func initCode(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init", "-b", "main")
	return root
}

func commitFile(t *testing.T, root string) string {
	t.Helper()
	makeFile(t, filepath.Join(root, "tracked"), "first")
	git(t, root, "add", "tracked")
	git(t, root, "commit", "-m", "initial")
	return git(t, root, "rev-parse", "HEAD")
}

func makeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func discover(t *testing.T, root, override string) *Repository {
	t.Helper()
	repo, err := Discover(t.Context(), root, override)
	if err != nil || repo == nil {
		t.Fatalf("discover = %v, %v", repo, err)
	}
	return repo
}

func reference(t *testing.T, root, override string) Reference {
	t.Helper()
	ref, err := discover(t, root, override).Reference(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("ERGA_REQUIRE_GIT") == "1" {
			t.Fatalf("git executable required (ERGA_REQUIRE_GIT=1): %v", err)
		}
		t.Skip("git executable not found")
	}
	cmd := exec.CommandContext(t.Context(), path, args...)
	cmd.Dir = root
	cmd.Env = []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", args[0], err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}
