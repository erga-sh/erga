package gitstore

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
)

// WorkTree is a work tree of a Repo. Its index lives outside the store, so
// that each work tree can have its own (ADR-0005).
//
// In this version HEAD is the store's HEAD. There is one work tree per
// repository, and callers reach HEAD only through the work tree, so that a
// per-work-tree HEAD can be introduced without changing callers.
type WorkTree struct {
	repo  *Repo
	path  string
	git   *git.Repository
	files *git.Worktree
}

var _ storage.WorkTree = (*WorkTree)(nil)

// DefaultWorkTree opens the work tree at .erga/work with its index at
// .erga/index.
func (r *Repo) DefaultWorkTree() (*WorkTree, error) {
	return r.WorkTree(filepath.Join(r.dir, workDir), filepath.Join(r.dir, indexFile))
}

// WorkTree opens a work tree rooted at path, with its index stored in the
// file indexPath.
func (r *Repo) WorkTree(path, indexPath string) (*WorkTree, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("work tree: %w", err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%w: work tree directory %s", storage.ErrNotFound, path)
	}
	st := &indexStorage{Storage: r.fs, path: indexPath}
	// literalLinkFS: go-git stages and compares a symlink by reading it
	// through this filesystem. billy's chroot Readlink rewrites an absolute
	// target, so the index would not match Git.
	g, err := git.Open(st, literalLinkFS{Filesystem: osfs.New(abs), root: abs})
	if err != nil {
		return nil, fmt.Errorf("open work tree: %w", err)
	}
	files, err := g.Worktree()
	if err != nil {
		return nil, fmt.Errorf("open work tree: %w", err)
	}
	return &WorkTree{repo: r, path: abs, git: g, files: files}, nil
}

// literalLinkFS is the work tree filesystem handed to go-git.
//
// billy's chroot filesystem rewrites an absolute symlink target so the text
// it returns stays inside the work tree. "/tmp/target" becomes
// "/../../tmp/target", and the rewrite also cleans ".." and a trailing
// separator. Git records the bytes readlink returns and does not rewrite
// them. Stage and status both take the target from this filesystem, so
// Readlink returns that literal text. Every other operation stays on the
// chroot filesystem.
type literalLinkFS struct {
	billy.Filesystem
	root string
}

func (fs literalLinkFS) Readlink(name string) (string, error) {
	root, err := os.OpenRoot(fs.root)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	return root.Readlink(filepath.FromSlash(name))
}

// Path implements storage.WorkTree.
func (w *WorkTree) Path() string { return w.path }

// Head implements storage.WorkTree.
func (w *WorkTree) Head(ctx context.Context) (storage.Head, error) {
	if err := ctx.Err(); err != nil {
		return storage.Head{}, err
	}
	head, err := w.repo.fs.Reference(plumbing.HEAD)
	if err != nil {
		return storage.Head{}, fmt.Errorf("read HEAD: %w", err)
	}
	if head.Type() == plumbing.HashReference {
		return storage.Head{Commit: storage.ID(head.Hash().String())}, nil
	}
	out := storage.Head{Branch: storage.RefName(head.Target())}
	id, err := w.repo.Resolve(ctx, out.Branch)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		// the branch has no commits yet
	case err != nil:
		return storage.Head{}, err
	default:
		out.Commit = id
	}
	return out, nil
}

// AttachHead implements storage.WorkTree.
func (w *WorkTree) AttachHead(ctx context.Context, branch storage.RefName) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateRefName(branch); err != nil {
		return err
	}
	if !plumbing.ReferenceName(branch).IsBranch() {
		return fmt.Errorf("attach HEAD: %s is not a branch", branch)
	}
	return w.repo.withLock(ctx, func() error {
		if err := w.repo.checkUnbornBranch(branch); err != nil {
			return err
		}
		ref := plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.ReferenceName(branch))
		if err := w.repo.fs.SetReference(ref); err != nil {
			return fmt.Errorf("attach HEAD: %w", err)
		}
		return nil
	})
}

// DetachHead implements storage.WorkTree.
func (w *WorkTree) DetachHead(ctx context.Context, id storage.ID) error {
	if _, err := w.repo.Commit(ctx, id); err != nil {
		return fmt.Errorf("detach HEAD: %w", err)
	}
	h, err := toHash(id)
	if err != nil {
		return err
	}
	return w.repo.withLock(ctx, func() error {
		if err := w.repo.fs.SetReference(plumbing.NewHashReference(plumbing.HEAD, h)); err != nil {
			return fmt.Errorf("detach HEAD: %w", err)
		}
		return nil
	})
}

// Stage implements storage.WorkTree.
func (w *WorkTree) Stage(ctx context.Context, paths ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.repo.withLock(ctx, func() error {
		// check every path before staging any, so that a bad path stages
		// nothing
		rels := make([]string, 0, len(paths))
		for _, p := range paths {
			rel, err := w.checkPathspec(p)
			if err != nil {
				return err
			}
			rels = append(rels, rel)
		}
		return w.stageMatching(rels, false)
	})
}

// stageMatching stages every change that status reports under one of the
// given paths. Deletions are removed from the index first: go-git's add
// fails on index entries whose parent became a file, and its directory add
// does not stage deletions. Other changes are then added: all at once with
// go-git's add-all when rels is ["."], which is much faster than adding
// files one by one, and file by file otherwise. Ignored files are skipped,
// as git add does. The caller holds the lock.
func (w *WorkTree) stageMatching(rels []string, trackedOnly bool) error {
	all := !trackedOnly && len(rels) == 1 && rels[0] == "."
	st, err := w.files.Status()
	if err != nil {
		return fmt.Errorf("stage: %w", err)
	}
	matches := func(path string) bool {
		for _, rel := range rels {
			if rel == "." || path == rel || strings.HasPrefix(path, rel+"/") {
				return true
			}
		}
		return false
	}
	var removed, added []string
	for path, s := range st {
		if !matches(path) || (trackedOnly && s.Worktree == git.Untracked) {
			continue
		}
		switch s.Worktree {
		case git.Unmodified:
			// nothing to stage
		case git.Deleted:
			removed = append(removed, path)
		default:
			added = append(added, path)
		}
	}
	sort.Strings(removed)
	sort.Strings(added)

	if len(removed) > 0 {
		idx, err := w.git.Storer.Index()
		if err != nil {
			return fmt.Errorf("stage: %w", err)
		}
		for _, path := range removed {
			if _, err := idx.Remove(path); err != nil {
				return fmt.Errorf("stage deletion of %s: %w", path, err)
			}
		}
		if err := w.git.Storer.SetIndex(idx); err != nil {
			return fmt.Errorf("stage: %w", err)
		}
	}
	if all {
		if err := w.files.AddWithOptions(&git.AddOptions{All: true}); err != nil {
			return fmt.Errorf("stage: %w", err)
		}
		return nil
	}
	for _, path := range added {
		// Path without All: go-git ignores Path when All is set. status was
		// computed above and lists no ignored files, so skip go-git's own
		// status check, which would run once per file.
		if err := w.files.AddWithOptions(&git.AddOptions{Path: path, SkipStatus: true}); err != nil {
			return fmt.Errorf("stage %s: %w", path, err)
		}
	}
	return nil
}

// checkPathspec returns p relative to the work tree root, with "/" as
// separator. p must name a file or directory that exists in the work tree
// or in the index, so that deletions can be staged.
func (w *WorkTree) checkPathspec(p string) (string, error) {
	// filepath.Clean turns "" into ".", which would mean everything, and
	// Windows strips trailing spaces, so "   " would name the work tree root
	if strings.TrimSpace(p) == "" {
		return "", fmt.Errorf("stage %q: empty path", p)
	}
	if filepath.IsAbs(p) {
		return "", fmt.Errorf("stage %s: path must be relative to the work tree", p)
	}
	rel := filepath.ToSlash(filepath.Clean(p))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return "", fmt.Errorf("stage %s: path is outside the work tree", p)
	}
	if _, err := os.Lstat(filepath.Join(w.path, filepath.FromSlash(rel))); err == nil {
		return rel, nil
	}
	idx, err := w.git.Storer.Index()
	if err != nil {
		return "", fmt.Errorf("stage %s: %w", p, err)
	}
	for _, e := range idx.Entries {
		if e.Name == rel || strings.HasPrefix(e.Name, rel+"/") {
			return rel, nil
		}
	}
	return "", fmt.Errorf("stage %s: %w: path did not match any files", p, storage.ErrNotFound)
}

// StageAll implements storage.WorkTree.
func (w *WorkTree) StageAll(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.repo.withLock(ctx, func() error {
		if err := w.stageMatching([]string{"."}, false); err != nil {
			return fmt.Errorf("stage all: %w", err)
		}
		return nil
	})
}

// StageTracked implements storage.WorkTree.
func (w *WorkTree) StageTracked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.repo.withLock(ctx, func() error {
		return w.stageMatching([]string{"."}, true)
	})
}

// Status implements storage.WorkTree.
func (w *WorkTree) Status(ctx context.Context) ([]storage.FileStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, err := w.files.Status()
	if err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	var out []storage.FileStatus
	for path, s := range st {
		fs := storage.FileStatus{Path: path}
		if s.Staging == git.Untracked && s.Worktree == git.Untracked {
			fs.Unstaged = storage.Untracked
		} else {
			fs.Staged = fromStatusCode(s.Staging)
			fs.Unstaged = fromStatusCode(s.Worktree)
		}
		if fs.Staged == storage.Unmodified && fs.Unstaged == storage.Unmodified {
			continue
		}
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func fromStatusCode(c git.StatusCode) storage.Change {
	switch c {
	case git.Unmodified:
		return storage.Unmodified
	case git.Added:
		return storage.Added
	case git.Deleted:
		return storage.Deleted
	case git.Untracked:
		return storage.Untracked
	default:
		// modified, renamed, copied, and unmerged entries all differ in content
		return storage.Modified
	}
}

// Commit implements storage.WorkTree.
func (w *WorkTree) Commit(ctx context.Context, req storage.CommitRequest) (storage.Commit, error) {
	if err := ctx.Err(); err != nil {
		return storage.Commit{}, err
	}
	msg, err := encodeMessage(req.Message, req.Metadata)
	if err != nil {
		return storage.Commit{}, err
	}
	author := req.Author
	if author.When.IsZero() {
		author.When = time.Now()
	}
	committer := req.Committer
	if committer.Name == "" && committer.Email == "" {
		committer = author
	}
	if committer.When.IsZero() {
		committer.When = author.When
	}

	var id storage.ID
	err = w.repo.withLock(ctx, func() error {
		// the first commit on a branch creates its ref
		head, err := w.repo.fs.Reference(plumbing.HEAD)
		if err != nil {
			return fmt.Errorf("read HEAD: %w", err)
		}
		if head.Type() == plumbing.SymbolicReference {
			if err := w.repo.checkUnbornBranch(storage.RefName(head.Target())); err != nil {
				return err
			}
		}
		h, err := w.files.Commit(msg, &git.CommitOptions{
			Author:            toSignature(author),
			Committer:         toSignature(committer),
			AllowEmptyCommits: req.AllowEmpty,
		})
		if err != nil {
			if errors.Is(err, git.ErrEmptyCommit) {
				return storage.ErrEmptyCommit
			}
			return fmt.Errorf("commit: %w", err)
		}
		id = storage.ID(h.String())
		return nil
	})
	if err != nil {
		return storage.Commit{}, err
	}
	// the commit is written: cancelling now must not report a failure
	return w.repo.Commit(context.WithoutCancel(ctx), id)
}

// indexStorage stores the index in its own file instead of inside the
// store, so that each work tree has its own index. Everything else is the
// shared store.
type indexStorage struct {
	*filesystem.Storage
	path string
}

func (s *indexStorage) Index() (*index.Index, error) {
	idx := &index.Index{Version: 2}
	f, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return idx, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if err := index.NewDecoder(bufio.NewReader(f)).Decode(idx); err != nil {
		return nil, fmt.Errorf("read index %s: %w", s.path, err)
	}
	return idx, nil
}

// SetIndex writes the index to a temporary file and renames it into place,
// so that readers never see a partial index.
func (s *indexStorage) SetIndex(idx *index.Index) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(s.path), filepath.Base(s.path)+".tmp*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	bw := bufio.NewWriter(tmp)
	if err := index.NewEncoder(bw).Encode(idx); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write index: %w", err)
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write index: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	// on Windows, replacing the index fails while a reader has it open
	if err := lock.Retry(func() error { return os.Rename(tmp.Name(), s.path) }); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	return nil
}
