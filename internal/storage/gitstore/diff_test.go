package gitstore

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	gogitstorage "github.com/go-git/go-git/v5/storage"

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

// TestGitModeFromOSUsesOwnerBit checks the Unix rule without touching the
// filesystem: the owner execute bit selects 100755, and 0654 and 0645 stay
// 100644.
func TestGitModeFromOSUsesOwnerBit(t *testing.T) {
	for _, tc := range []struct {
		mode os.FileMode
		want storage.FileMode
	}{
		{0o644, storage.ModeRegular},
		{0o654, storage.ModeRegular},
		{0o645, storage.ModeRegular},
		{0o655, storage.ModeRegular},
		{0o744, storage.ModeExecutable},
		{0o755, storage.ModeExecutable},
		{0o700, storage.ModeExecutable},
	} {
		if got := gitModeFromOS(tc.mode); got != tc.want {
			t.Errorf("gitModeFromOS(%04o) = %o, want %o", tc.mode, got, tc.want)
		}
	}
}

// TestWorkTreeModeUsesOwnerExecuteBit checks that status, staging, and diff
// agree with Git. 0654 and 0645 are not a mode change. 0744 is 100755. An
// index mode of 100755 with work-tree mode 0655 changes back to 100644.
func TestWorkTreeModeUsesOwnerExecuteBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not carry Unix execute bits; the index decides the mode")
	}
	_, w := newRepo(t)
	writeFile(t, w, "group.sh", "echo group\n")
	writeFile(t, w, "other.sh", "echo other\n")
	writeFile(t, w, "owner.sh", "echo owner\n")
	writeFile(t, w, "kept.sh", "echo kept\n")
	chmod := func(name string, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(filepath.Join(w.Path(), name), mode); err != nil {
			t.Fatal(err)
		}
	}
	chmod("kept.sh", 0o755)
	base := commitAll(t, w, "base")

	chmod("group.sh", 0o654)
	chmod("other.sh", 0o645)
	chmod("owner.sh", 0o744)
	chmod("kept.sh", 0o655)

	st := statusMap(t, w)
	for _, name := range []string{"group.sh", "other.sh"} {
		if s, ok := st[name]; ok {
			t.Errorf("status reports %s after a non-owner execute bit: %+v", name, s)
		}
	}
	for _, name := range []string{"owner.sh", "kept.sh"} {
		if st[name].Unstaged != storage.Modified {
			t.Errorf("status of %s = %+v, want unstaged modified", name, st[name])
		}
	}

	got := diffStates(t, w, indexState, workTreeState)
	want := []storage.FileChange{
		{
			Path: "kept.sh", Change: storage.Modified,
			Old: storage.FileEntry{Mode: storage.ModeExecutable, ID: blobID("echo kept\n")},
			New: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("echo kept\n")},
		},
		{
			Path: "owner.sh", Change: storage.Modified,
			Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("echo owner\n")},
			New: storage.FileEntry{Mode: storage.ModeExecutable, ID: blobID("echo owner\n")},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff(index, work tree) =\n%+v\nwant\n%+v", got, want)
	}

	gitPath(t)
	r := w.repo
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(r.dir, indexFile)}
	gitDiff := func() string {
		t.Helper()
		return runGit(t, env, "--git-dir", r.StorePath(), "--work-tree", w.Path(), "diff", "--raw", "--no-abbrev", "--no-renames")
	}
	if got, want := raw(diffStates(t, w, indexState, workTreeState), true), hideWorkTreeIDs(gitDiff()); got != want {
		t.Errorf("Diff differs from git diff --raw:\n%s\nwant\n%s", got, want)
	}

	if err := w.Stage(ctx, "group.sh", "other.sh", "owner.sh", "kept.sh"); err != nil {
		t.Fatal(err)
	}
	idx, err := w.git.Storer.Index()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range idx.Entries {
		switch e.Name {
		case "group.sh", "other.sh", "kept.sh":
			if e.Mode != filemode.Regular {
				t.Errorf("staged %s mode = %o, want 100644", e.Name, e.Mode)
			}
		case "owner.sh":
			if e.Mode != filemode.Executable {
				t.Errorf("staged owner.sh mode = %o, want 100755", e.Mode)
			}
		}
	}
	if got := diffStates(t, w, indexState, workTreeState); len(got) != 0 {
		t.Errorf("Diff after staging = %+v, want none", got)
	}
	st = statusMap(t, w)
	for _, name := range []string{"group.sh", "other.sh"} {
		if s, ok := st[name]; ok {
			t.Errorf("status reports %s after staging: %+v", name, s)
		}
	}
	for _, name := range []string{"owner.sh", "kept.sh"} {
		if got := st[name]; got.Staged != storage.Modified || got.Unstaged != storage.Unmodified {
			t.Errorf("status of %s after staging = %+v, want staged modified, unstaged unmodified", name, got)
		}
	}
	if want := gitDiff(); want != "" {
		t.Errorf("git diff after staging =\n%s", want)
	}
	cached := runGit(t, env, "--git-dir", r.StorePath(), "--work-tree", w.Path(), "diff", "--cached", "--raw", "--no-abbrev", "--no-renames")
	if got, want := raw(diffStates(t, w, commitState(base), indexState), false), cached; got != want {
		t.Errorf("Diff(commit, index) differs from git diff --cached --raw:\n%s\nwant\n%s", got, want)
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

func TestDiffRejectsTrackedSymlinksThatLeaveTheWorkTree(t *testing.T) {
	_, w := newRepo(t)
	outsideDir(t, w)
	writeFile(t, w, "task.md", "task\n")
	symlink(t, w, filepath.Join("..", "outside", "secret"), "link")
	c := commitAll(t, w, "base")

	// the work tree cannot be compared without reading the link
	for _, from := range []storage.State{commitState(c), indexState} {
		if _, err := w.Diff(ctx, from, workTreeState); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("Diff(%s, work tree) = %v, want ErrInvalidPath", from.Kind, err)
		}
	}
	// the commit and the index hold the link as text
	if got := diffStates(t, w, commitState(c), indexState); len(got) != 0 {
		t.Errorf("Diff(commit, index) = %+v", got)
	}
}

// countingStorer counts index reads.
type countingStorer struct {
	gogitstorage.Storer
	reads int
}

func (s *countingStorer) Index() (*index.Index, error) {
	s.reads++
	return s.Storer.Index()
}

// TestDiffReadsTheIndexOnce checks that both sides of a comparison see the
// same index: a file staged between two reads would otherwise show up as
// an unstaged addition.
func TestDiffReadsTheIndexOnce(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "task.md", "task\n")
	commitAll(t, w, "base")
	counter := &countingStorer{Storer: w.git.Storer}
	w.git.Storer = counter
	diffStates(t, w, indexState, workTreeState)
	if counter.reads != 1 {
		t.Errorf("Diff(index, work tree) read the index %d times, want 1", counter.reads)
	}
}

func TestDiffFailsOnMissingTrees(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "task\n")
	writeFile(t, w, "docs/plan.md", "plan\n")
	c := commitAll(t, w, "base")
	tree, err := r.commitTree(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := tree.FindEntry("docs")
	if err != nil {
		t.Fatal(err)
	}
	h := entry.Hash.String()
	if err := os.Remove(filepath.Join(r.StorePath(), "objects", h[:2], h[2:])); err != nil {
		t.Fatal(err)
	}

	if got, err := w.Diff(ctx, commitState(c), indexState); err == nil {
		t.Errorf("Diff with a missing tree = %+v, want an error", got)
	}
}

// rawCommit writes a commit with the given files, by path, directly to
// the store, so that it can hold names that a work tree here cannot.
func rawCommit(t *testing.T, r *Repo, files map[string]string) storage.State {
	t.Helper()
	store := func(o interface {
		Encode(plumbing.EncodedObject) error
	}) plumbing.Hash {
		obj := r.fs.NewEncodedObject()
		if err := o.Encode(obj); err != nil {
			t.Fatal(err)
		}
		h, err := r.fs.SetEncodedObject(obj)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	var tree func(files map[string]string) plumbing.Hash
	tree = func(files map[string]string) plumbing.Hash {
		dirs := map[string]map[string]string{}
		var entries []object.TreeEntry
		for path, content := range files {
			if dir, rest, ok := strings.Cut(path, "/"); ok {
				if dirs[dir] == nil {
					dirs[dir] = map[string]string{}
				}
				dirs[dir][rest] = content
				continue
			}
			blob := r.fs.NewEncodedObject()
			blob.SetType(plumbing.BlobObject)
			wr, err := blob.Writer()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := wr.Write([]byte(content)); err != nil {
				t.Fatal(err)
			}
			if err := wr.Close(); err != nil {
				t.Fatal(err)
			}
			h, err := r.fs.SetEncodedObject(blob)
			if err != nil {
				t.Fatal(err)
			}
			entries = append(entries, object.TreeEntry{Name: path, Mode: filemode.Regular, Hash: h})
		}
		for dir, sub := range dirs {
			entries = append(entries, object.TreeEntry{Name: dir, Mode: filemode.Dir, Hash: tree(sub)})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
		return store(&object.Tree{Entries: entries})
	}
	sig := object.Signature{Name: "git", Email: "git@example.com", When: testAuthor.When}
	commit := store(&object.Commit{Author: sig, Committer: sig, Message: "raw", TreeHash: tree(files)})
	return storage.State{Kind: storage.CommitState, Commit: storage.ID(commit.String())}
}

// TestDiffReadsNamesGitAccepts checks that stored paths can be listed and
// read on every system, including literal backslash names, Windows drive-like
// and UNC-like names, colons, tabs, and Windows device names.
func TestDiffReadsNamesGitAccepts(t *testing.T) {
	r, w := newRepo(t)
	files := map[string]string{
		`..\secret`:           "dotdot backslash filename\n",
		`C:\x`:                "drive-like filename\n",
		`\\host\share`:        "unc-like filename\n",
		`\notes`:              "leading backslash filename\n",
		"a:b.md":              "colon at the root\n",
		`a\b`:                 "backslash filename\n",
		"aux.go":              "device name with an extension\n",
		"c:/task.md":          "colon directory\n",
		"con.txt":             "device name with an extension\n",
		"dir/a:b.md":          "colon in a nested filename\n",
		`dir/child\..\secret`: "nested backslash filename\n",
		"dir/nul":             "reserved on Windows\n",
		"my\tdocs/a\tb.md":    "tabbed\n",
		"notes:2026.md":       "colon\n",
	}
	commit := rawCommit(t, r, files)
	idx := &index.Index{Version: 2}
	for path, content := range files {
		idx.Entries = append(idx.Entries, &index.Entry{
			Name: path,
			Hash: plumbing.ComputeHash(plumbing.BlobObject, []byte(content)),
			Mode: filemode.Regular,
		})
	}
	if err := w.git.Storer.SetIndex(idx); err != nil {
		t.Fatal(err)
	}

	want := []string{
		`added ..\secret`,
		`added C:\x`,
		`added \\host\share`,
		`added \notes`,
		"added a:b.md",
		`added a\b`,
		"added aux.go",
		"added c:/task.md",
		"added con.txt",
		"added dir/a:b.md",
		`added dir/child\..\secret`,
		"added dir/nul",
		"added my\tdocs/a\tb.md",
		"added notes:2026.md",
	}
	for _, state := range []storage.State{commit, indexState} {
		t.Run(state.Kind.String(), func(t *testing.T) {
			changes := diffStates(t, w, storage.State{Kind: storage.CommitState}, state)
			if got := summary(changes); !reflect.DeepEqual(got, want) {
				t.Errorf("Diff = %q, want %q", got, want)
			}
			for _, change := range changes {
				if got, content := readFile(t, w, state, change.Path), files[change.Path]; got != content {
					t.Errorf("ReadFile(%s, %q) = %q, want %q", state.Kind, change.Path, got, content)
				}
			}
		})
	}
}

func TestUnixStageCommitAndDiffWithBackslashAndColonNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows disallows backslashes and colons in work tree filenames")
	}
	_, w := newRepo(t)
	literalFiles := map[string]string{
		`C:\x`:       "drive-like\n",
		`\notes`:     "leading backslash\n",
		`a\b`:        "backslash\n",
		"a:b.md":     "colon\n",
		"c:/task.md": "colon dir\n",
	}
	for name, content := range literalFiles {
		writeFile(t, w, name, content)
	}
	writeFile(t, w, "task.md", "task\n")

	// Staging literal backslash and colon names individually works on Unix.
	if err := w.Stage(ctx, `a\b`, "a:b.md", `C:\x`, `\notes`, "c:/task.md"); err != nil {
		t.Fatalf("Stage literal names: %v", err)
	}
	for name, want := range literalFiles {
		if got := readFile(t, w, indexState, name); got != want {
			t.Errorf("ReadFile(index, %q) = %q, want %q", name, got, want)
		}
	}

	c := commitAll(t, w, "base")
	writeFile(t, w, "task.md", "task, edited\n")
	writeFile(t, w, `..\secret`, "untracked dotdot backslash\n")

	got := summary(diffStates(t, w, indexState, workTreeState))
	if want := []string{"modified task.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %q, want %q", got, want)
	}
	if got := readFile(t, w, workTreeState, `..\secret`); got != "untracked dotdot backslash\n" {
		t.Errorf("ReadFile(work tree, ..\\secret) = %q", got)
	}
	for name, want := range literalFiles {
		for _, state := range []storage.State{commitState(c), indexState, workTreeState} {
			if got := readFile(t, w, state, name); got != want {
				t.Errorf("ReadFile(%s, %q) = %q, want %q", state.Kind, name, got, want)
			}
		}
	}
}

// TestUnixCheckLocalPathKeepsNonUTF8Names checks that Unix work-tree checks
// keep a repository path whose name is not valid UTF-8, including a non-UTF-8
// directory component used for parent lookups.
func TestUnixCheckLocalPathKeepsNonUTF8Names(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows work tree paths must be valid UTF-8")
	}
	for _, name := range []string{"notes\xff.md", "dir\xff/plan.md"} {
		if err := checkPath(name); err != nil {
			t.Errorf("checkPath(%q) = %v", name, err)
		}
		local, err := checkLocalPath(name)
		if err != nil || local != name {
			t.Errorf("checkLocalPath(%q) = %q, %v, want the repository path", name, local, err)
		}
	}
}

// TestUnixDiffKeepsNonUTF8WorkTreeNames checks that a tracked name containing
// a non-UTF-8 byte stays readable and is not reported deleted. Parent lookups
// use the same path, so a non-UTF-8 directory component is included.
func TestUnixDiffKeepsNonUTF8WorkTreeNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows work tree paths must be valid UTF-8")
	}
	files := map[string]string{
		"notes\xff.md":    "root name\n",
		"dir\xff/plan.md": "nested name\n",
		"task.md":         "task\n",
	}
	r, w := newRepo(t)
	for path, content := range files {
		if err := tryWriteFile(w, path, content); err != nil {
			if nameRejected(err) {
				if t.Failed() {
					return
				}
				t.Skip("filesystem rejects non-UTF-8 names")
			}
			t.Fatal(err)
		}
	}
	commit := rawCommit(t, r, files)
	idx := &index.Index{Version: 2}
	for path, content := range files {
		idx.Entries = append(idx.Entries, &index.Entry{
			Name: path,
			Hash: plumbing.ComputeHash(plumbing.BlobObject, []byte(content)),
			Mode: filemode.Regular,
		})
	}
	if err := w.git.Storer.SetIndex(idx); err != nil {
		t.Fatal(err)
	}

	for _, state := range []storage.State{commit, indexState, workTreeState} {
		for name, want := range files {
			if got := readFile(t, w, state, name); got != want {
				t.Errorf("ReadFile(%s, %q) = %q, want %q", state.Kind, name, got, want)
			}
		}
	}
	if got := diffStates(t, w, indexState, workTreeState); len(got) != 0 {
		t.Errorf("Diff(index, work tree) = %+v, want none", got)
	}
	if got := diffStates(t, w, commit, workTreeState); len(got) != 0 {
		t.Errorf("Diff(commit, work tree) = %+v, want none", got)
	}

	writeFile(t, w, "task.md", "task, edited\n")
	got := summary(diffStates(t, w, indexState, workTreeState))
	if want := []string{"modified task.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %q, want %q", got, want)
	}
}

// tryWriteFile writes path in the work tree and returns an error when the
// filesystem rejects the name. path uses "/" and is not cleaned.
func tryWriteFile(w *WorkTree, path, content string) error {
	full := filepath.Join(w.Path(), filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(content), 0o644)
}

// nameRejected reports whether err is a filesystem refusing the file name,
// such as a non-UTF-8 name on APFS.
func nameRejected(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EILSEQ)
}

func TestWindowsWorkTreeRejectsUnmaterializableNames(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific work tree path restrictions")
	}
	for _, name := range []string{"notes\xff.md", "dir\xff/plan.md"} {
		if _, err := checkLocalPath(name); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("checkLocalPath(%q) = %v, want ErrInvalidPath", name, err)
		}
	}
	r, w := newRepo(t)
	unmaterializable := map[string]string{
		`C:\x`:                "drive-like\n",
		`\notes`:              "leading backslash\n",
		`..\secret`:           "dotdot backslash\n",
		`a\b`:                 "backslash\n",
		`dir/child\..\secret`: "nested backslash\n",
		`\\host\share\x`:      "unc-like\n",
		"c:/task.md":          "colon dir\n",
		"C:task.md":           "drive-relative colon\n",
		"a:b.md":              "colon\n",
		"task.md:stream":      "alternate data stream\n",
		"NUL":                 "reserved root\n",
		"AUX":                 "reserved root\n",
		"docs/CON":            "reserved nested\n",
		"dir/nul":             "reserved nested lower\n",
	}
	all := map[string]string{"task.md": "task\n"}
	for k, v := range unmaterializable {
		all[k] = v
	}
	commit := rawCommit(t, r, all)
	idx := &index.Index{Version: 2}
	for path, content := range all {
		idx.Entries = append(idx.Entries, &index.Entry{
			Name: path,
			Hash: plumbing.ComputeHash(plumbing.BlobObject, []byte(content)),
			Mode: filemode.Regular,
		})
	}
	if err := w.git.Storer.SetIndex(idx); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w, "task.md", "task, edited\n")

	for name, want := range unmaterializable {
		for _, state := range []storage.State{commit, indexState} {
			if got := readFile(t, w, state, name); got != want {
				t.Errorf("ReadFile(%s, %q) = %q, want %q", state.Kind, name, got, want)
			}
		}
		if _, err := checkLocalPath(name); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("checkLocalPath(%q) = %v, want ErrInvalidPath", name, err)
		}
		if b, err := w.ReadFile(ctx, workTreeState, name); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("ReadFile(work tree, %q) = %q, %v, want ErrInvalidPath", name, b, err)
		}
	}
	if got := diffStates(t, w, commit, indexState); len(got) != 0 {
		t.Errorf("Diff(commit, index) = %+v, want empty", got)
	}
	// Diff against the work tree skips unmaterializable names as absent there
	// and still reports unrelated work tree edits.
	got := summary(diffStates(t, w, indexState, workTreeState))
	var want []string
	for name := range unmaterializable {
		want = append(want, "deleted "+name)
	}
	want = append(want, "modified task.md")
	sort.Slice(want, func(i, j int) bool {
		return strings.SplitN(want[i], " ", 2)[1] < strings.SplitN(want[j], " ", 2)[1]
	})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff(index, work tree) = %q, want %q", got, want)
	}
}

// TestWindowsWorkTreeModeFollowsIndex checks that Windows takes the executable
// bit from the index. The work tree file itself is a regular file.
func TestWindowsWorkTreeModeFollowsIndex(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows takes the executable bit from the index")
	}
	_, w := newRepo(t)
	writeFile(t, w, "run.sh", "echo hi\n")
	c := commitAll(t, w, "base")
	idx, err := w.git.Storer.Index()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range idx.Entries {
		if e.Name == "run.sh" {
			e.Mode = filemode.Executable
		}
	}
	if err := w.git.Storer.SetIndex(idx); err != nil {
		t.Fatal(err)
	}
	if got := diffStates(t, w, indexState, workTreeState); len(got) != 0 {
		t.Errorf("Diff(index, work tree) = %+v, want none", got)
	}
	got := diffStates(t, w, commitState(c), workTreeState)
	want := []storage.FileChange{{
		Path: "run.sh", Change: storage.Modified,
		Old: storage.FileEntry{Mode: storage.ModeRegular, ID: blobID("echo hi\n")},
		New: storage.FileEntry{Mode: storage.ModeExecutable, ID: blobID("echo hi\n")},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Diff(commit, work tree) =\n%+v\nwant\n%+v", got, want)
	}
}

// TestDiffRejectsNamesThatAreNeverValid checks that stored paths that
// ReadFile rejects are also invalid in a comparison.
func TestDiffRejectsNamesThatAreNeverValid(t *testing.T) {
	r, w := newRepo(t)
	// "." and ".." components can appear in raw tree objects; empty segments
	// and NUL bytes cannot be encoded in a tree but can appear in an index.
	treeInvalid := []string{".", "..", "../secret", "dir/../x", "dir/./x"}
	for _, name := range treeInvalid {
		commit := rawCommit(t, r, map[string]string{name: "x\n"})
		if got, err := w.Diff(ctx, storage.State{Kind: storage.CommitState}, commit); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("Diff with commit path %q = %+v, %v, want ErrInvalidPath", name, got, err)
		}
	}
	indexInvalid := append(append([]string{}, treeInvalid...), "./task.md", "a//b", "/task.md", "task.md/", "//host/share", "nul\x00byte")
	for _, name := range indexInvalid {
		idx := &index.Index{Version: 2, Entries: []*index.Entry{{Name: name, Mode: filemode.Regular}}}
		if err := w.git.Storer.SetIndex(idx); err != nil {
			t.Fatal(err)
		}
		if got, err := w.Diff(ctx, storage.State{Kind: storage.CommitState}, indexState); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("Diff with index path %q = %+v, %v, want ErrInvalidPath", name, got, err)
		}
	}
}

// TestDiffKeepsInTreeLinksWhoseTargetIsGone checks that a link inside the
// work tree remains readable when its target's directory becomes a file.
func TestDiffKeepsInTreeLinksWhoseTargetIsGone(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "docs/task.md", "task\n")
	writeFile(t, w, "plan.md", "plan\n")
	symlink(t, w, filepath.Join("docs", "task.md"), "link")
	commitAll(t, w, "base")
	removeFile(t, w, "docs/task.md")
	removeFile(t, w, "docs")
	writeFile(t, w, "docs", "now a file\n")
	writeFile(t, w, "plan.md", "plan, edited\n")

	got := summary(diffStates(t, w, indexState, workTreeState))
	if want := []string{"deleted docs/task.md", "modified plan.md"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Diff = %v, want %v", got, want)
	}
	if got := readFile(t, w, workTreeState, "link"); got != filepath.Join("docs", "task.md") {
		t.Errorf("ReadFile(work tree, link) = %q", got)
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

func TestDiffBoundsRenameContent(t *testing.T) {
	_, w := newRepo(t)
	// The contents would be a near-perfect rename without a byte budget.
	shared := strings.Repeat("shared line\n", 3<<19)
	writeFile(t, w, "old/file.txt", shared+"old\n")
	base := commitAll(t, w, "base")
	removeFile(t, w, "old/file.txt")
	writeFile(t, w, "new/file.txt", shared+"new\n")
	head := commitAll(t, w, "head")

	got := summary(diffStates(t, w, commitState(base), commitState(head)))
	if want := []string{"added new/file.txt", "deleted old/file.txt"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("diff = %v, want %v", got, want)
	}
}

func TestDiffRenameLimitKeepsExactAndBasenameMatches(t *testing.T) {
	_, w := newRepo(t)
	id := blobID("a shared blob")
	entry := storage.FileEntry{ID: id, Mode: storage.ModeRegular}
	const old = "shared 1\nshared 2\nshared 3\nold text\n"
	const edited = "shared 1\nshared 2\nshared 3\nnew text\n"
	writeFile(t, w, "old.txt", old)
	writeFile(t, w, "new.txt", edited)
	commitAll(t, w, "store basename candidates")
	// Neither unresolved ID exists in the object store. Exceeding the
	// search cap should avoid attempting to load either blob.
	const count = 1001
	var changes []storage.FileChange
	for i := range count {
		changes = append(changes,
			storage.FileChange{Path: fmt.Sprintf("new/added-%04d", i), Change: storage.Added, New: storage.FileEntry{ID: blobID("added"), Mode: storage.ModeRegular}},
			storage.FileChange{Path: fmt.Sprintf("old/deleted-%04d", i), Change: storage.Deleted, Old: storage.FileEntry{ID: blobID("deleted"), Mode: storage.ModeRegular}})
	}
	changes = append(changes,
		storage.FileChange{Path: "new/exact", Change: storage.Added, New: entry},
		storage.FileChange{Path: "old/exact", Change: storage.Deleted, Old: entry},
		storage.FileChange{Path: "new/moved", Change: storage.Added, New: storage.FileEntry{ID: blobID(edited), Mode: storage.ModeRegular}},
		storage.FileChange{Path: "old/moved", Change: storage.Deleted, Old: storage.FileEntry{ID: blobID(old), Mode: storage.ModeRegular}})
	got, err := w.detectRenames(ctx, indexState, indexState, changes)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2*count+2 {
		t.Fatalf("want two matches outside the exhaustive pass, got %d entries", len(got))
	}
	exact, basename := got[len(got)-2], got[len(got)-1]
	if exact.Change != storage.Renamed || exact.OldPath != "old/exact" || exact.Similarity != 100 {
		t.Errorf("exact match = %+v", exact)
	}
	if basename.Change != storage.Renamed || basename.OldPath != "old/moved" || basename.Similarity != 75 {
		t.Errorf("basename match = %+v", basename)
	}
}

func TestDiffBoundsRepeatedSimilarityScoring(t *testing.T) {
	_, w := newRepo(t)
	var old, unrelated strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&old, "shared item %04d\n", i)
		fmt.Fprintf(&unrelated, "unrelated item %04d\n", i)
	}
	for name, content := range map[string]string{
		"old": old.String(), "unrelated": unrelated.String(), "similar": old.String() + "edit\n",
	} {
		writeFile(t, w, name, content)
	}
	commitAll(t, w, "store candidate blobs")

	entry := func(content string) storage.FileEntry {
		return storage.FileEntry{ID: blobID(content), Mode: storage.ModeRegular}
	}
	src, miss, hit := entry(old.String()), entry(unrelated.String()), entry(old.String()+"edit\n")
	var changes []storage.FileChange
	for i := range 100 {
		changes = append(changes,
			storage.FileChange{Path: fmt.Sprintf("old-%03d", i), Change: storage.Deleted, Old: src},
			storage.FileChange{Path: fmt.Sprintf("unrelated-%03d", i), Change: storage.Added, New: miss})
	}
	// The late match is within the candidate and byte limits, but repeated
	// comparisons against the cached chunks exhaust the scoring budget.
	changes = append(changes, storage.FileChange{Path: "zz-similar", Change: storage.Added, New: hit})
	got, err := w.detectRenames(ctx, indexState, indexState, changes)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 201 || got[len(got)-1].Change != storage.Added {
		t.Fatalf("want additions and deletions after the scoring budget, got %d changes", len(got))
	}
}

func TestDiffPairsManyExactRenames(t *testing.T) {
	_, w := newRepo(t)
	entry := storage.FileEntry{ID: blobID("a shared blob"), Mode: storage.ModeRegular}
	const count = 10000
	changes := make([]storage.FileChange, 0, 2*count)
	for i := range count {
		changes = append(changes,
			storage.FileChange{Path: fmt.Sprintf("new/added-%05d", i), Change: storage.Added, New: entry},
			storage.FileChange{Path: fmt.Sprintf("old/deleted-%05d", i), Change: storage.Deleted, Old: entry})
	}
	got, err := w.detectRenames(ctx, indexState, indexState, changes)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != count {
		t.Fatalf("got %d changes, want %d exact renames", len(got), count)
	}
	for i, c := range got {
		if c.Change != storage.Renamed || c.Similarity != 100 || c.OldPath != fmt.Sprintf("old/deleted-%05d", i) {
			t.Fatalf("change %d = %+v, want the next exact source", i, c)
		}
	}
}

func TestDiffRejectsRenameBySizeBeforeReadingBlobBodies(t *testing.T) {
	r, w := newRepo(t)
	old := strings.Repeat("shared\n", 2048)
	large := old + strings.Repeat("extra\n", 8192)
	// Write readable loose object headers with corrupt body checksums.
	// The bodies are larger than the header reader’s buffer.
	for _, content := range []string{old, large} {
		id := string(blobID(content))
		dir := filepath.Join(r.StorePath(), "objects", id[:2])
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		writer := zlib.NewWriter(&data)
		_, writeErr := fmt.Fprintf(writer, "blob %d\x00%s", len(content), content)
		if err := errors.Join(writeErr, writer.Close()); err != nil {
			t.Fatal(err)
		}
		raw := data.Bytes()
		raw[len(raw)-1] ^= 0xff // Header is readable, but reading through EOF fails.
		if err := os.WriteFile(filepath.Join(dir, id[2:]), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	changes := []storage.FileChange{
		{Path: "new/file", Change: storage.Added, New: storage.FileEntry{ID: blobID(large), Mode: storage.ModeRegular}},
		{Path: "old/file", Change: storage.Deleted, Old: storage.FileEntry{ID: blobID(old), Mode: storage.ModeRegular}},
	}
	got, err := w.detectRenames(ctx, indexState, indexState, changes)
	if err != nil || len(got) != 2 || got[0].Change != storage.Added || got[1].Change != storage.Deleted {
		t.Fatalf("want two unmatched paths using size headers alone, got %+v, %v", got, err)
	}
	// Windows refuses to remove loose objects while a size probe still
	// holds their file handles.
	for _, content := range []string{old, large} {
		id := string(blobID(content))
		if err := os.Remove(filepath.Join(r.StorePath(), "objects", id[:2], id[2:])); err != nil {
			t.Fatalf("remove size-only candidate: %v", err)
		}
	}
}
