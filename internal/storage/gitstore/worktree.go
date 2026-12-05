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
	index *indexStorage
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
	return &WorkTree{repo: r, path: abs, git: g, files: files, index: st}, nil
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

// Commit implements storage.WorkTree.
func (w *WorkTree) Commit(ctx context.Context, req storage.CommitRequest) (storage.Commit, error) {
	return w.CommitWithPublication(ctx, req, nil, nil)
}

// CommitWithPublication lets the repository select metadata and coordinate
// ref publication with its own local state, under the same exclusive lock.
// publish wraps the single ref update and may return an error after it runs.
// A nonzero commit ID means the ref was published even if an error followed.
func (w *WorkTree) CommitWithPublication(ctx context.Context, req storage.CommitRequest, prepare func() error, publish func(CommitRefUpdate, func() error) error) (storage.Commit, error) {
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

	var committed storage.Commit
	err := w.repo.withLock(ctx, func() error {
		// Once the storage write starts, report its result even if the
		// caller cancels. Repository publication can still decline to advance.
		writeCtx := context.WithoutCancel(ctx)
		if prepare != nil {
			if err := prepare(); err != nil {
				return err
			}
		}
		msg, err := encodeMessage(req.Message, req.Metadata)
		if err != nil {
			return err
		}
		head, err := w.Head(writeCtx)
		if err != nil {
			return err
		}
		ref := head.Branch
		if ref == "" {
			ref = "HEAD"
		} else if err := w.repo.checkUnbornBranch(ref); err != nil {
			return err
		}
		// go-git builds the tree and commit object before calling SetReference.
		// Interpose only that last write, on a private handle for this commit.
		st := &commitStorage{indexStorage: w.index}
		st.publish = func(newRef *plumbing.Reference) error {
			if storage.RefName(newRef.Name()) != ref || newRef.Type() != plumbing.HashReference {
				return errors.New("unexpected commit ref update")
			}
			target := storage.ID(newRef.Hash().String())
			commit, err := w.repo.Commit(writeCtx, target)
			if err != nil {
				return err
			}
			update := CommitRefUpdate{Ref: ref, Old: head.Commit, Intended: target}
			advance := func() error {
				ok, err := w.repo.replaceCommitRef(writeCtx, update)
				if ok {
					committed = commit
				}
				return err
			}
			if publish != nil {
				return publish(update, advance)
			}
			return advance()
		}
		g, err := git.Open(st, w.files.Filesystem)
		if err != nil {
			return err
		}
		files, err := g.Worktree()
		if err != nil {
			return err
		}
		_, err = files.Commit(msg, &git.CommitOptions{
			Author:            toSignature(author),
			Committer:         toSignature(committer),
			AllowEmptyCommits: req.AllowEmpty,
		})
		if errors.Is(err, git.ErrEmptyCommit) {
			return storage.ErrEmptyCommit
		}
		if err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	})
	return committed, err
}

type commitStorage struct {
	*indexStorage
	publish func(*plumbing.Reference) error
}

func (s *commitStorage) SetReference(ref *plumbing.Reference) error {
	return s.publish(ref)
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
