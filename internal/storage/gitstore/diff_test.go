package gitstore

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/erga-sh/erga/internal/storage"
)

func blobID(content string) storage.ID {
	return storage.ID(plumbing.ComputeHash(plumbing.BlobObject, []byte(content)).String())
}

func diffStates(t *testing.T, w *WorkTree, from, to storage.State) []storage.FileChange {
	t.Helper()
	changes, err := w.Diff(ctx, from, to)
	if err != nil {
		t.Fatalf("Diff(%s, %s): %v", from.Kind, to.Kind, err)
	}
	return changes
}

// summary renders changes as "kind path" lines.
func summary(changes []storage.FileChange) []string {
	out := []string{}
	for _, c := range changes {
		out = append(out, c.Change.String()+" "+c.Path)
	}
	return out
}

// diffScenario builds a history with every kind of change between each pair
// of states. base and head are commits; the index and the work tree then
// differ from head and from each other.
func diffScenario(t *testing.T) (w *WorkTree, base, head storage.Commit) {
	t.Helper()
	_, w = newRepo(t)
	writeFile(t, w, "task.md", "objective\n")
	writeFile(t, w, "gone.md", "deleted in head\n")
	writeFile(t, w, "swap", "a file that becomes a directory\n")
	writeFile(t, w, "dir/inner.md", "a directory that becomes a file\n")
	writeFile(t, w, "same.md", "never changes\n")
	base = commitAll(t, w, "base")

	writeFile(t, w, "task.md", "objective, refined\n")
	removeFile(t, w, "gone.md")
	writeFile(t, w, "new.md", "added in head\n")
	removeFile(t, w, "swap")
	writeFile(t, w, "swap/inner.md", "now inside a directory\n")
	removeFile(t, w, "dir/inner.md")
	removeFile(t, w, "dir")
	writeFile(t, w, "dir", "now a file\n")
	head = commitAll(t, w, "head")

	// staged: modify, add, delete
	writeFile(t, w, "task.md", "objective, staged\n")
	writeFile(t, w, "staged.md", "added in the index\n")
	removeFile(t, w, "new.md")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	// unstaged: modify, delete, file/directory swap, untracked
	writeFile(t, w, "task.md", "objective, edited\n")
	removeFile(t, w, "staged.md")
	removeFile(t, w, "dir")
	writeFile(t, w, "dir/back.md", "a directory again, untracked\n")
	writeFile(t, w, "untracked.md", "never staged\n")
	return w, base, head
}

func TestDiffBetweenStates(t *testing.T) {
	w, base, head := diffScenario(t)
	for _, tc := range []struct {
		name     string
		from, to storage.State
		want     []string
	}{
		{"commit to commit", commitState(base), commitState(head), []string{
			"added dir", "deleted dir/inner.md", "deleted gone.md", "added new.md",
			"deleted swap", "added swap/inner.md", "modified task.md",
		}},
		{"commit to commit, reversed", commitState(head), commitState(base), []string{
			"deleted dir", "added dir/inner.md", "added gone.md", "deleted new.md",
			"added swap", "deleted swap/inner.md", "modified task.md",
		}},
		{"commit to index", commitState(head), indexState, []string{
			"deleted new.md", "added staged.md", "modified task.md",
		}},
		{"index to work tree", indexState, workTreeState, []string{
			"deleted dir", "deleted staged.md", "modified task.md",
		}},
		{"commit to work tree", commitState(head), workTreeState, []string{
			"deleted dir", "deleted new.md", "modified task.md",
		}},
		{"older commit to work tree", commitState(base), workTreeState, []string{
			"deleted dir/inner.md", "deleted gone.md", "deleted swap", "added swap/inner.md", "modified task.md",
		}},
		{"empty to index", storage.State{Kind: storage.CommitState}, indexState, []string{
			"added dir", "added same.md", "added staged.md", "added swap/inner.md", "added task.md",
		}},
		{"index to index", indexState, indexState, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := summary(diffStates(t, w, tc.from, tc.to))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Diff =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestDiffReportsEntries(t *testing.T) {
	w, _, head := diffScenario(t)
	got := diffStates(t, w, commitState(head), workTreeState)
	want := []storage.FileChange{
		{Path: "dir", Change: storage.Deleted, Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("now a file\n")}},
		{Path: "new.md", Change: storage.Deleted, Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("added in head\n")}},
		{
			Path: "task.md", Change: storage.Modified,
			Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("objective, refined\n")},
			New: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("objective, edited\n")},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDiffReportsModeAndKindChanges(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "run.sh", "echo hi\n")
	writeFile(t, w, "link", "a file that becomes a symbolic link\n")
	base := commitAll(t, w, "base")
	removeFile(t, w, "link")
	symlink(t, w, "run.sh", "link")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(w.Path(), "run.sh"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got := diffStates(t, w, commitState(base), workTreeState)
	want := []storage.FileChange{{
		Path: "link", Change: storage.Modified,
		Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("a file that becomes a symbolic link\n")},
		New: storage.FileEntry{Mode: storage.ModeSymlink, ID: blobID("run.sh")},
	}}
	if runtime.GOOS != "windows" {
		want = append(want, storage.FileChange{
			Path: "run.sh", Change: storage.Modified,
			Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("echo hi\n")},
			New: storage.FileEntry{Mode: storage.ModeExecutable, ID: blobID("echo hi\n")},
		})
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff =\n%+v\nwant\n%+v", got, want)
	}

	// staged, the index agrees with the work tree
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := diffStates(t, w, indexState, workTreeState); len(got) != 0 {
		t.Errorf("Diff(index, work tree) after staging = %+v", got)
	}
	if got := diffStates(t, w, commitState(base), indexState); !reflect.DeepEqual(got, want) {
		t.Errorf("Diff(commit, index) =\n%+v\nwant\n%+v", got, want)
	}
}

func TestDiffTreatsPathsThroughSymlinksAsDeleted(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "docs/task.md", "task\n")
	writeFile(t, w, "real/task.md", "task\n")
	commitAll(t, w, "base")
	// replace the directory with a link to an identical one: Git does not
	// look through it, and neither may erga
	if err := os.RemoveAll(filepath.Join(w.Path(), "docs")); err != nil {
		t.Fatal(err)
	}
	symlink(t, w, "real", "docs")

	got := summary(diffStates(t, w, indexState, workTreeState))
	if want := []string{"deleted docs/task.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %v, want %v", got, want)
	}
}

func TestDiffRejectsInvalidStates(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "task.md", "task\n")
	c := commitAll(t, w, "base")
	for _, s := range []storage.State{
		{Kind: storage.CommitState, Commit: "not-an-id"},
		{Kind: storage.CommitState, Commit: c.Tree},
		{Kind: storage.StateKind(42)},
	} {
		if _, err := w.Diff(ctx, s, indexState); err == nil {
			t.Errorf("Diff(%+v, index) succeeded", s)
		}
		if _, err := w.Diff(ctx, indexState, s); err == nil {
			t.Errorf("Diff(index, %+v) succeeded", s)
		}
	}
}

// TestDiffMatchesGit compares each Diff with git diff --raw on the same
// store, index, and work tree: paths, kinds, modes, and ids.
func TestDiffMatchesGit(t *testing.T) {
	w, base, head := diffScenario(t)
	gitPath(t)
	r := w.repo
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(r.dir, indexFile)}
	git := func(args ...string) string {
		all := append([]string{"--git-dir", r.StorePath(), "--work-tree", w.Path(), "diff", "--raw", "--no-abbrev", "--no-renames"}, args...)
		return runGit(t, env, all...)
	}
	b, h := string(base.ID), string(head.ID)
	for _, tc := range []struct {
		from, to storage.State
		args     []string
	}{
		{commitState(base), commitState(head), []string{b, h}},
		{commitState(head), commitState(base), []string{h, b}},
		{commitState(head), indexState, []string{"--cached", h}},
		{indexState, commitState(head), []string{"--cached", "-R", h}},
		{indexState, workTreeState, nil},
		{commitState(head), workTreeState, []string{h}},
		{commitState(base), workTreeState, []string{b}},
	} {
		got := raw(diffStates(t, w, tc.from, tc.to), tc.to.Kind == storage.WorkTreeState)
		want := git(tc.args...)
		if tc.to.Kind == storage.WorkTreeState {
			want = hideWorkTreeIDs(want)
		}
		if got != want {
			t.Errorf("Diff(%s, %s) differs from git diff --raw %s:\n%s\nwant\n%s", tc.from.Kind, tc.to.Kind, strings.Join(tc.args, " "), got, want)
		}
	}
}

// raw renders changes as git diff --raw --no-abbrev does. git does not
// compute the ids of work tree files, so with hideNew they are left out.
func raw(changes []storage.FileChange, hideNew bool) string {
	var sb strings.Builder
	zero := strings.Repeat("0", 40)
	for _, c := range changes {
		oldID, newID := string(c.Old.ID), string(c.New.ID)
		if oldID == "" {
			oldID = zero
		}
		if newID == "" || hideNew {
			newID = zero
		}
		status := map[storage.Change]string{storage.Added: "A", storage.Deleted: "D", storage.Modified: "M"}[c.Change]
		if c.Change == storage.Modified && c.Old.Mode&0o170000 != c.New.Mode&0o170000 {
			status = "T"
		}
		fmt.Fprintf(&sb, ":%06o %06o %s %s %s\t%s\n", c.Old.Mode, c.New.Mode, oldID, newID, status, c.Path)
	}
	return sb.String()
}

func hideWorkTreeIDs(s string) string {
	lines := strings.SplitAfter(s, "\n")
	for i, l := range lines {
		f := strings.SplitN(l, " ", 5)
		if len(f) == 5 {
			f[3] = strings.Repeat("0", 40)
			lines[i] = strings.Join(f, " ")
		}
	}
	return strings.Join(lines, "")
}
