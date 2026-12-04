package gitstore

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// gitHistory is a repository built only with the git executable: a merge,
// branches, an annotated tag, a name that is both a branch and a tag, and
// two blobs that share a 4-character id prefix.
type gitHistory struct {
	store string
	repo  *Repo
	tree  *WorkTree
	// A is the root, B its child on main, C the side commit, M the merge of
	// B and C, D the child of M, and E the tip of main.
	A, B, C, M, D, E storage.ID
	// ambiguous is a 4-hex prefix that matches at least two objects.
	ambiguous   string
	ambiguousID []storage.ID
	// unique is a 4-hex prefix that matches one commit.
	unique string
	// odd is a unique abbreviation whose length is not a whole number of bytes.
	odd string
	// blob is a unique abbreviation of a blob, which must not resolve.
	blob string
	// refAndID is an abbreviated id that is also a branch name. The branch
	// wins over the object id.
	refAndID string
	// v1 is the annotated tag object for v1, which peels to C.
	v1 storage.ID
}

func TestResolveRevision(t *testing.T) {
	h := newGitHistory(t)

	cases := []struct {
		rev string
		// pastRoot and unknown select a typed failure. Otherwise the
		// revision must match git rev-parse of rev^{commit}.
		pastRoot bool
		unknown  bool
	}{
		{rev: "HEAD"},
		{rev: "main"},
		{rev: "side"},
		{rev: "feature"},
		{rev: "v1"}, // annotated tag peels to C
		{rev: "tags/v1"},
		{rev: "refs/tags/v1"},
		{rev: "refs/heads/main"},
		{rev: "heads/main"},
		{rev: "topic"},       // tag wins over the branch of the same name
		{rev: "heads/topic"}, // the branch, explicitly
		{rev: "refs/heads/topic"},
		{rev: "foo"}, // refs/foo before refs/tags/foo and refs/heads/foo
		{rev: "heads/foo"},
		{rev: "tags/foo"},
		{rev: "origin/only"},
		{rev: "remotes/origin/only"},
		{rev: "refs/remotes/origin/only"},
		{rev: "main~1"},
		{rev: "main~2"},
		{rev: "main~3"},
		{rev: "main~4"},
		{rev: "main^1"},
		{rev: "main~2^1"},
		{rev: "main~2^2"}, // second parent of the merge
		{rev: "main~2^0"},
		{rev: "main^^"},
		{rev: "main~"},
		{rev: "main^"},
		{rev: "v1~1"}, // peel the tag, then walk
		{rev: "v1^0"},
		{rev: string(h.E)},
		{rev: strings.ToUpper(string(h.E))},
		{rev: string(h.v1)}, // the tag object itself peels to its commit
		{rev: strings.ToUpper(string(h.v1))},
		{rev: h.unique},
		{rev: strings.ToUpper(h.unique)},
		{rev: h.odd},
		{rev: "refs/tags/v1~1"},
		{rev: string(h.M) + "^2"}, // parent traversal through the merge by id
		{rev: string(h.M) + "^2~1"},
		{rev: h.refAndID}, // branch name wins over the abbreviated id
		{rev: "main~5", pastRoot: true},
		{rev: string(h.A) + "~1", pastRoot: true},
		{rev: "main~2~3", pastRoot: true},
		{rev: "no-such-revision", unknown: true},
		{rev: "", unknown: true},
		{rev: "main~x", unknown: true},
		{rev: "main^2", unknown: true},   // tip is not a merge
		{rev: "main~2^3", unknown: true}, // the merge has two parents
		{rev: h.unique[:3], unknown: true},
		{rev: h.blob, unknown: true},
		{rev: "tree-tag", unknown: true},
		{rev: "refs/tags/blob-tag", unknown: true},
		{rev: "blob-tag^0", unknown: true},
		{rev: "../main", unknown: true},
		{rev: h.ambiguous}, // filled in below: ambiguous, not unknown
	}

	for _, tc := range cases {
		t.Run(tc.rev, func(t *testing.T) {
			got, err := storage.ResolveRevision(ctx, h.repo, h.tree, tc.rev)
			switch {
			case tc.pastRoot:
				if !errors.Is(err, storage.ErrRevisionPastRoot) || errors.Is(err, storage.ErrUnknownRevision) {
					t.Fatalf("error = %v, want past the root", err)
				}
			case tc.unknown:
				if !errors.Is(err, storage.ErrUnknownRevision) || errors.Is(err, storage.ErrRevisionPastRoot) || errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("error = %v, want an unknown revision", err)
				}
			case tc.rev == h.ambiguous:
				requireAmbiguous(t, err, tc.rev, h.ambiguousID)
			default:
				want := storage.ID(gitCommitOf(t, h.store, tc.rev))
				if err != nil || got != want {
					t.Fatalf("ResolveRevision(%q) = %s, %v, want %s", tc.rev, got, err, want)
				}
			}
		})
	}
}

func TestResolveRevisionAmbiguousSuffix(t *testing.T) {
	h := newGitHistory(t)
	requireAmbiguous(t, resolveErr(t, h, h.ambiguous+"~1"), h.ambiguous+"~1", h.ambiguousID)
}

func TestResolveRevisionUnbornHEAD(t *testing.T) {
	store, repo, tree := newBareRepo(t)
	head, err := tree.Head(ctx)
	if err != nil || head.Commit != "" || head.Branch != storage.Branch("main") {
		t.Fatalf("HEAD = %+v, %v, want an unborn main", head, err)
	}
	// git agrees that this HEAD has no commit
	cmd := exec.Command(gitPath(t), "--git-dir", store, "rev-parse", "--verify", "HEAD")
	if err := cmd.Run(); err == nil {
		t.Fatal("git rev-parse HEAD succeeded on an unborn branch")
	}
	for _, rev := range []string{"HEAD", "main", "HEAD~1", "HEAD^1"} {
		_, err := storage.ResolveRevision(ctx, repo, tree, rev)
		if !errors.Is(err, storage.ErrUnknownRevision) || errors.Is(err, storage.ErrRevisionPastRoot) {
			t.Errorf("ResolveRevision(%q) error = %v, want an unknown revision", rev, err)
		}
	}
}

func TestResolveRevisionInitialCommit(t *testing.T) {
	store, repo, tree := newBareRepo(t)
	blob := gitBlob(t, store, "root\n")
	treeID := gitTree(t, store, blob, "task.md")
	root := storage.ID(gitCommitTree(t, store, treeID, "root"))
	gitCmd(t, "", "--git-dir", store, "update-ref", "refs/heads/main", string(root))

	got, err := storage.ResolveRevision(ctx, repo, tree, "HEAD")
	if err != nil || got != root {
		t.Fatalf("HEAD = %s, %v, want %s", got, err, root)
	}
	for _, rev := range []string{"HEAD~1", "main~1", string(root) + "~1", "HEAD~2"} {
		_, err := storage.ResolveRevision(ctx, repo, tree, rev)
		if !errors.Is(err, storage.ErrRevisionPastRoot) || errors.Is(err, storage.ErrUnknownRevision) {
			t.Errorf("ResolveRevision(%q) error = %v, want past the root", rev, err)
		}
	}
	_, err = storage.ResolveRevision(ctx, repo, tree, "HEAD^1")
	if !errors.Is(err, storage.ErrUnknownRevision) || errors.Is(err, storage.ErrRevisionPastRoot) {
		t.Errorf("HEAD^1 error = %v, want an unknown revision", err)
	}
}

func TestResolveRevisionPacked(t *testing.T) {
	h := newGitHistory(t)
	wantMerge, err := storage.ResolveRevision(ctx, h.repo, h.tree, "main~2^2")
	if err != nil {
		t.Fatal(err)
	}
	wantOdd, err := storage.ResolveRevision(ctx, h.repo, h.tree, h.odd)
	if err != nil {
		t.Fatal(err)
	}
	// pack reachable objects and leave recent dangling blobs in place, so both
	// the packed commit and the ambiguous loose blobs are still resolvable
	runGit(t, nil, "--git-dir", h.store, "gc", "-q")
	loose := filepath.Join(h.store, "objects", string(h.E)[:2], string(h.E)[2:])
	if _, err := os.Stat(loose); err == nil {
		t.Fatal("tip commit is still a loose object")
	}
	repo, err := Open(ctx, filepath.Dir(h.store))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := storage.ResolveRevision(ctx, repo, tree, "main~2^2"); err != nil || got != wantMerge {
		t.Fatalf("packed main~2^2 = %s, %v, want %s", got, err, wantMerge)
	}
	if got, err := storage.ResolveRevision(ctx, repo, tree, h.odd); err != nil || got != wantOdd {
		t.Fatalf("packed %s = %s, %v, want %s", h.odd, got, err, wantOdd)
	}
	_, err = storage.ResolveRevision(ctx, repo, tree, h.ambiguous)
	requireAmbiguous(t, err, h.ambiguous, h.ambiguousID)
}

func TestResolveRevisionDuplicatePackedObject(t *testing.T) {
	store, _, _ := newBareRepo(t)
	blob := gitBlob(t, store, "packed task\n")
	treeID := gitTree(t, store, blob, "task.md")
	commit := gitCommitTree(t, store, treeID, "packed commit")
	pack := filepath.Join(store, "objects", "pack", "pack")
	gitCmd(t, commit+"\n", "--git-dir", store, "pack-objects", pack)
	gitCmd(t, commit+"\n"+blob+"\n", "--git-dir", store, "pack-objects", pack)
	if err := os.Remove(filepath.Join(store, "objects", commit[:2], commit[2:])); err != nil {
		t.Fatal(err)
	}

	repo, err := Open(ctx, filepath.Dir(store))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{commit, commit[:12]} {
		got, err := storage.ResolveRevision(ctx, repo, tree, rev)
		if err != nil || got != storage.ID(commit) {
			t.Errorf("ResolveRevision(%q) = %s, %v, want %s", rev, got, err, commit)
		}
	}
}

func TestResolveRevisionDetachedHEAD(t *testing.T) {
	h := newGitHistory(t)
	gitCmd(t, "", "--git-dir", h.store, "update-ref", "--no-deref", "HEAD", string(h.C))
	// reopen so the handle sees the ref git just wrote
	repo, err := Open(ctx, filepath.Dir(h.store))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	head, err := tree.Head(ctx)
	if err != nil || !head.Detached() || head.Commit != h.C {
		t.Fatalf("HEAD = %+v, %v, want detached at %s", head, err, h.C)
	}
	got, err := storage.ResolveRevision(ctx, repo, tree, "HEAD~1")
	if err != nil || got != h.A {
		t.Fatalf("HEAD~1 = %s, %v, want %s", got, err, h.A)
	}
}

func TestResolveRevisionHEADObject(t *testing.T) {
	h := newGitHistory(t)
	treeID := gitCmd(t, "", "--git-dir", h.store, "rev-parse", "main^{tree}")
	blobID := gitCmd(t, "", "--git-dir", h.store, "rev-parse", "main:task.md")
	for _, tc := range []struct {
		name     string
		target   string
		symbolic bool
		want     [2]storage.ID
	}{
		{name: "detached tag", target: string(h.v1), want: [2]storage.ID{h.C, h.A}},
		{name: "detached tree", target: treeID},
		{name: "detached blob", target: blobID},
		{name: "symbolic tree", target: treeID, symbolic: true},
		{name: "symbolic blob", target: blobID, symbolic: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Write the refs directly to allow targets that Git may reject.
			head := tc.target
			if tc.symbolic {
				if err := os.WriteFile(filepath.Join(h.store, "refs", "heads", "main"), []byte(tc.target+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				head = "ref: refs/heads/main"
			}
			if err := os.WriteFile(filepath.Join(h.store, "HEAD"), []byte(head+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			for i, rev := range []string{"HEAD", "HEAD~1"} {
				got, err := storage.ResolveRevision(ctx, h.repo, h.tree, rev)
				want := tc.want[i]
				if want == "" {
					if got != "" || !errors.Is(err, storage.ErrUnknownRevision) {
						t.Errorf("ResolveRevision(%q) = %s, %v, want an unknown revision", rev, got, err)
					}
				} else if err != nil || got != want {
					t.Errorf("ResolveRevision(%q) = %s, %v, want %s", rev, got, err, want)
				}
			}
		})
	}
}

func requireAmbiguous(t *testing.T, err error, rev string, want []storage.ID) {
	t.Helper()
	var amb *storage.AmbiguousRevisionError
	if !errors.As(err, &amb) || !errors.Is(err, storage.ErrAmbiguousRevision) || errors.Is(err, storage.ErrUnknownRevision) {
		t.Fatalf("error = %v, want an ambiguous revision", err)
	}
	if amb.Revision != rev {
		t.Errorf("revision = %q, want %q", amb.Revision, rev)
	}
	for i := 1; i < len(amb.Candidates); i++ {
		if amb.Candidates[i] < amb.Candidates[i-1] {
			t.Errorf("candidates are not sorted: %v", amb.Candidates)
			break
		}
	}
	got := append([]storage.ID(nil), amb.Candidates...)
	sortIDs := func(ids []storage.ID) {
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	}
	sortIDs(got)
	want = append([]storage.ID(nil), want...)
	sortIDs(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("candidates = %v, want %v", got, want)
	}
	msg := err.Error()
	for _, id := range want {
		if !strings.Contains(msg, string(id)) {
			t.Errorf("error %q does not list %s", msg, id)
		}
	}
}

func resolveErr(t *testing.T, h *gitHistory, rev string) error {
	t.Helper()
	_, err := storage.ResolveRevision(ctx, h.repo, h.tree, rev)
	if err == nil {
		t.Fatalf("ResolveRevision(%q) succeeded", rev)
	}
	return err
}

func newGitHistory(t *testing.T) *gitHistory {
	t.Helper()
	store, repo, tree := newBareRepo(t)
	blob := gitBlob(t, store, "task\n")
	treeID := gitTree(t, store, blob, "task.md")
	commit := func(message string, parents ...string) storage.ID {
		t.Helper()
		return storage.ID(gitCommitTree(t, store, treeID, message, parents...))
	}
	h := &gitHistory{store: store, repo: repo, tree: tree}
	h.A = commit("A")
	h.B = commit("B", string(h.A))
	h.C = commit("C", string(h.A))
	h.M = commit("M", string(h.B), string(h.C))
	h.D = commit("D", string(h.M))
	h.E = commit("E", string(h.D))

	ref := func(name, id string) {
		t.Helper()
		gitCmd(t, "", "--git-dir", store, "update-ref", name, id)
	}
	ref("refs/heads/main", string(h.E))
	ref("refs/heads/side", string(h.C))
	ref("refs/heads/feature", string(h.D))
	// refs/foo is tried before refs/tags/foo and refs/heads/foo.
	ref("refs/foo", string(h.A))
	ref("refs/tags/foo", string(h.B))
	ref("refs/heads/foo", string(h.C))
	ref("refs/remotes/origin/only", string(h.D))
	gitCmd(t, "", "--git-dir", store, "tag", "-a", "v1", string(h.C), "-m", "version one")
	h.v1 = storage.ID(gitCmd(t, "", "--git-dir", store, "rev-parse", "v1"))
	gitCmd(t, "", "--git-dir", store, "tag", "-a", "topic", string(h.B), "-m", "topic tag")
	ref("refs/heads/topic", string(h.C))
	ref("refs/tags/tree-tag", treeID)
	ref("refs/heads/tree-tag", string(h.A))
	gitCmd(t, "", "--git-dir", store, "tag", "-a", "blob-tag", blob, "-m", "blob tag")

	// a branch whose name is an abbreviated id of D, pointing elsewhere
	h.refAndID = string(h.D)[:6]
	ref("refs/heads/"+h.refAndID, string(h.A))

	a, b, prefix := collidingBlobContents(t)
	gitBlob(t, store, a)
	gitBlob(t, store, b)
	h.ambiguous = prefix
	for _, id := range gitDisambiguate(t, store, prefix) {
		h.ambiguousID = append(h.ambiguousID, storage.ID(id))
	}
	if len(h.ambiguousID) < 2 {
		t.Fatalf("prefix %s matches %v", prefix, h.ambiguousID)
	}

	for _, id := range []storage.ID{h.A, h.B, h.C, h.M, h.D, h.E} {
		p := string(id)[:4]
		if p == h.refAndID || strings.HasPrefix(h.refAndID, p) {
			continue
		}
		matches := gitDisambiguate(t, store, p)
		if len(matches) == 1 && matches[0] == string(id) {
			h.unique = p
			break
		}
	}
	if h.unique == "" {
		t.Fatal("no commit has a unique 4-character id prefix")
	}
	for _, n := range []int{5, 7, 9} {
		p := string(h.E)[:n]
		if len(gitDisambiguate(t, store, p)) == 1 {
			h.odd = p
			break
		}
	}
	if h.odd == "" {
		t.Fatal("no unique odd-length abbreviation of the tip commit")
	}
	blobID := gitBlob(t, store, "a blob that is not a commit\n")
	for n := 4; n <= len(blobID); n++ {
		p := blobID[:n]
		matches := gitDisambiguate(t, store, p)
		if len(matches) == 1 && matches[0] == blobID {
			h.blob = p
			break
		}
	}
	if h.blob == "" {
		t.Fatal("no unique abbreviation of the blob")
	}
	if got := gitCommitOf(t, store, "v1"); got != string(h.C) {
		t.Fatalf("annotated tag v1 peels to %s, want %s", got, h.C)
	}
	if gitCmd(t, "", "--git-dir", store, "rev-parse", "v1") == string(h.C) {
		t.Fatal("v1 is not an annotated tag")
	}
	fsck(t, repo)
	return h
}

func newBareRepo(t *testing.T) (string, *Repo, *WorkTree) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".erga")
	store := filepath.Join(dir, "store")
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, "", "init", "--bare", store)
	gitCmd(t, "", "--git-dir", store, "symbolic-ref", "HEAD", "refs/heads/main")
	repo, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	return store, repo, tree
}

func collidingBlobContents(t *testing.T) (a, b, prefix string) {
	t.Helper()
	seen := map[string]string{}
	for i := 0; i < 100000; i++ {
		content := fmt.Sprintf("ambiguous object %d\n", i)
		sum := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(content), content)))
		id := hex.EncodeToString(sum[:])
		p := id[:4]
		if prev, ok := seen[p]; ok {
			return prev, content, p
		}
		seen[p] = content
	}
	t.Fatal("found no two blobs with the same 4-character id prefix")
	return "", "", ""
}

func gitBlob(t *testing.T, store, content string) string {
	t.Helper()
	return gitCmd(t, content, "--git-dir", store, "hash-object", "-w", "--stdin")
}

func gitTree(t *testing.T, store, blob, name string) string {
	t.Helper()
	return gitCmd(t, fmt.Sprintf("100644 blob %s\t%s\n", blob, name), "--git-dir", store, "mktree")
}

func gitCommitTree(t *testing.T, store, tree, message string, parents ...string) string {
	t.Helper()
	args := []string{"--git-dir", store, "commit-tree", tree}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	args = append(args, "-m", message)
	return gitCmd(t, "", args...)
}

func gitCommitOf(t *testing.T, store, rev string) string {
	t.Helper()
	return gitCmd(t, "", "--git-dir", store, "rev-parse", "--verify", rev+"^{commit}")
}

func gitDisambiguate(t *testing.T, store, prefix string) []string {
	t.Helper()
	return strings.Fields(gitCmd(t, "", "--git-dir", store, "rev-parse", "--disambiguate="+prefix))
}

// gitCmd runs git and returns its standard output with surrounding space
// removed. stdin is the process's standard input, or unused when empty.
func gitCmd(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitPath(t), args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=git author", "GIT_AUTHOR_EMAIL=git@example.com",
		"GIT_COMMITTER_NAME=git author", "GIT_COMMITTER_EMAIL=git@example.com",
		"GIT_AUTHOR_DATE=2026-12-04T12:00:00Z",
		"GIT_COMMITTER_DATE=2026-12-04T12:00:00Z",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s: %v\n%s%s", strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}
