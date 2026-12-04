package gitstore

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/diff"
	"github.com/erga-sh/erga/internal/storage"
)

// unified renders the changes between two states as erga diff will: Diff
// lists them, ReadFile reads both versions, and diff.Write formats them.
func unified(t *testing.T, w *WorkTree, from, to storage.State) string {
	t.Helper()
	var buf bytes.Buffer
	for _, c := range diffStates(t, w, from, to) {
		var old, cur []byte
		if c.Change != storage.Added {
			old = []byte(readFile(t, w, from, c.Path))
		}
		if c.Change != storage.Deleted {
			cur = []byte(readFile(t, w, to, c.Path))
		}
		if err := diff.Write(&buf, c, old, cur); err != nil {
			t.Fatalf("diff.Write(%s): %v", c.Path, err)
		}
	}
	return buf.String()
}

const taskV1 = `# objective

ship the storage layer for erga diff.

## constraints

- local first
- no cloud account

## notes

nothing yet.
`

const planV1 = `# plan

- [ ] read the specification
- [ ] write the interface
- [ ] implement commit trees
- [ ] implement the index
- [ ] implement the work tree
- [ ] compare with git
- [ ] write the documentation
- [ ] open the pull request
`

const codeV1 = `package main

import "fmt"

func main() {
	fmt.Println("hello")
}

func helper() int {
	return 1
}
`

// TestUnifiedDiffMatchesGit checks, for a set of text fixtures, that the
// unified diff between each pair of states equals git diff --no-color on
// the same store, index, and work tree.
func TestUnifiedDiffMatchesGit(t *testing.T) {
	gitPath(t)
	r, w := newRepo(t)
	writeFile(t, w, "task.md", taskV1)
	writeFile(t, w, "plan.md", planV1)
	writeFile(t, w, "main.go", codeV1)
	writeFile(t, w, "my notes.md", "first note\n")
	writeFile(t, w, "café.md", "menu\n")
	writeFile(t, w, "obsolete.md", "to be deleted\n")
	writeFile(t, w, "swap", "a file that becomes a directory\n")
	writeFile(t, w, "no-eol.txt", "one\ntwo")
	writeFile(t, w, "crlf.txt", "one\r\ntwo\r\nthree\r\n")
	writeFile(t, w, "data.bin", "\x00\x01binary\n")
	writeFile(t, w, "empty", "")
	base := commitAll(t, w, "base")

	writeFile(t, w, "task.md", strings.Replace(taskV1, "nothing yet.", "storage is in review.\n\n## risks\n\n- go-git limits", 1))
	writeFile(t, w, "plan.md", strings.NewReplacer("[ ] read", "[x] read", "[ ] write the interface", "[x] write the interface").Replace(planV1))
	writeFile(t, w, "main.go", strings.Replace(codeV1, "func helper() int {", "// helper returns one.\nfunc helper() int {", 1))
	writeFile(t, w, "my notes.md", "first note\nsecond note\n")
	writeFile(t, w, "café.md", "menu\ncoffee\n")
	removeFile(t, w, "obsolete.md")
	removeFile(t, w, "swap")
	writeFile(t, w, "swap/inside.md", "now in a directory\n")
	writeFile(t, w, "no-eol.txt", "one\ntwo\n")
	writeFile(t, w, "crlf.txt", "one\r\n2\r\nthree\r\n")
	writeFile(t, w, "data.bin", "\x00\x02binary\n")
	writeFile(t, w, "added.md", "a new file\nwith two lines\n")
	writeFile(t, w, "added-empty", "")
	removeFile(t, w, "empty")
	head := commitAll(t, w, "head")

	// staged changes
	writeFile(t, w, "plan.md", strings.NewReplacer("[ ] read", "[x] read", "[ ] write the interface", "[x] write the interface", "[ ] compare", "[x] compare").Replace(planV1)+"- [ ] address review comments\n")
	writeFile(t, w, "main.go", strings.Replace(codeV1, `fmt.Println("hello")`, `fmt.Println("hello, erga")`, 1))
	removeFile(t, w, "added.md")
	writeFile(t, w, "staged.md", "added in the index\n")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	// unstaged changes
	writeFile(t, w, "task.md", "# objective\n\nreplaced entirely.\n")
	writeFile(t, w, "plan.md", "# plan\n\n- [x] everything\n")
	writeFile(t, w, "no-eol.txt", "one\ntwo\nthree")
	removeFile(t, w, "staged.md")
	removeFile(t, w, "swap/inside.md")
	if err := os.Remove(filepath.Join(w.Path(), "swap")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w, "swap", "a file again, untracked\n")
	writeFile(t, w, "untracked.md", "never staged\n")

	env := []string{"GIT_INDEX_FILE=" + filepath.Join(r.dir, indexFile)}
	git := func(args ...string) string {
		all := []string{"--git-dir", r.StorePath(), "--work-tree", w.Path()}
		if runtime.GOOS == "windows" {
			// Windows has no executable bit; erga takes it from the index
			all = append(all, "-c", "core.fileMode=false")
		}
		return runGit(t, env, append(append(all, "diff", "--no-color", "--no-renames"), args...)...)
	}
	b, h := string(base.ID), string(head.ID)
	for _, tc := range []struct {
		name     string
		from, to storage.State
		args     []string
	}{
		{"commit to commit", commitState(base), commitState(head), []string{b, h}},
		{"commit to index", commitState(head), indexState, []string{"--cached", h}},
		{"index to work tree", indexState, workTreeState, nil},
		{"commit to work tree", commitState(base), workTreeState, []string{b}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := unified(t, w, tc.from, tc.to)
			want := git(tc.args...)
			if want == "" {
				t.Fatal("git diff is empty: the fixture does not exercise this comparison")
			}
			if got != want {
				t.Errorf("unified diff differs from git diff --no-color %s\n--- erga\n%s\n--- git\n%s", strings.Join(tc.args, " "), got, want)
			}
		})
	}
}
