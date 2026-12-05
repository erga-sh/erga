// Package gitstore implements storage.Store with a bare Git repository,
// using go-git. See docs/adr/0003-storage-architecture.md.
//
// It is the only package that may import go-git. Its API uses the types of
// package storage only.
package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/storage/filesystem"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
)

// Names inside the erga directory. See docs/ARCHITECTURE.md.
const (
	storeDir  = "store"
	workDir   = "work"
	indexFile = "index"
	lockFile  = "lock"
)

// DefaultBranch is the branch HEAD points to in a new repository.
const DefaultBranch = "main"

// Repo is an erga repository backed by a bare Git store.
type Repo struct {
	beforeWrite func(context.Context) error
	// dir is the absolute path of the erga directory. Every other path of
	// the repository is built from it.
	dir string
	// lockPath is the path of the repository lock. Two handles of one
	// repository have the same lockPath.
	lockPath string
	fs       *filesystem.Storage
	git      *git.Repository
}

var _ storage.Store = (*Repo)(nil)

// Init creates a repository in dir, the erga directory (usually ".erga"),
// with an empty store and an empty default work tree.
func Init(ctx context.Context, dir string) (*Repo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("init: %w", err)
	}
	storePath := filepath.Join(dir, storeDir)
	// Mkdir fails if the store exists, so two concurrent inits cannot both
	// succeed.
	if err := os.Mkdir(storePath, 0o700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("init: repository already exists in %s", dir)
		}
		return nil, fmt.Errorf("init: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, workDir), 0o700); err != nil {
		return nil, fmt.Errorf("init: %w", err)
	}
	st := newStorage(storePath)
	_, err := git.InitWithOptions(st, nil, git.InitOptions{
		DefaultBranch: plumbing.NewBranchReferenceName(DefaultBranch),
	})
	if err != nil {
		return nil, fmt.Errorf("init store: %w", err)
	}
	idxStore := &indexStorage{Storage: st, path: filepath.Join(dir, indexFile)}
	if err := idxStore.SetIndex(&index.Index{Version: 2}); err != nil {
		return nil, err
	}
	// The Git library creates its files and directories with Git's default
	// modes. The store is already inside a private directory while we tighten
	// the modes of its initial entries.
	if runtime.GOOS != "windows" {
		if err := filepath.WalkDir(storePath, restrictStoreMode); err != nil {
			return nil, fmt.Errorf("set private store permissions: %w", err)
		}
	}
	// the repository exists: cancelling now must not report a failure
	return Open(context.WithoutCancel(ctx), dir)
}

func restrictStoreMode(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		return err
	}
	if entry.IsDir() {
		return os.Chmod(path, 0o700)
	}
	return os.Chmod(path, 0o600)
}

// Open opens the repository in dir, the erga directory. It returns an error
// wrapping storage.ErrRepositoryNotFound if dir holds no repository. A relative
// dir is resolved once, so that the handle keeps using the same repository if
// the working directory changes.
func Open(ctx context.Context, dir string) (*Repo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	storePath := filepath.Join(dir, storeDir)
	if _, err := os.Stat(storePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w in %s", storage.ErrRepositoryNotFound, dir)
		}
		return nil, fmt.Errorf("open: %w", err)
	}
	st := newStorage(storePath)
	g, err := git.Open(st, nil)
	if err != nil {
		if errors.Is(err, git.ErrRepositoryNotExists) {
			return nil, fmt.Errorf("%w in %s", storage.ErrRepositoryNotFound, dir)
		}
		return nil, fmt.Errorf("open store: %w", err)
	}
	return &Repo{dir: dir, lockPath: filepath.Join(dir, lockFile), fs: st, git: g}, nil
}

func newStorage(path string) *filesystem.Storage {
	return filesystem.NewStorage(osfs.New(path), cache.NewObjectLRUDefault())
}

// StorePath returns the path of the bare Git store.
func (r *Repo) StorePath() string { return filepath.Join(r.dir, storeDir) }

// heldKey is the context key under which Locked passes its held lock.
type heldKey struct{}

// held is the repository lock taken by one Locked section.
type held struct {
	// path is the absolute path of the lock file, which identifies the
	// repository.
	path string
	// mu is held by each write that uses the lock, so that writes in the
	// section run one at a time, and by the release, so that no write runs
	// after it. It also guards the fields below.
	mu sync.Mutex
	// nested counts the nested Locked functions that are running. The
	// release waits on idle until there are none.
	nested   int
	idle     sync.Cond
	released bool
}

// usableBy reports storage.ErrLockNotHeld unless r may write with h. The
// caller holds h.mu.
func (h *held) usableBy(r *Repo) error {
	if h.released {
		return fmt.Errorf("%w: the section that held the lock of %s has ended", storage.ErrLockNotHeld, h.path)
	}
	if h.path != r.lockPath {
		return fmt.Errorf("%w: the section holds the lock of %s, not %s", storage.ErrLockNotHeld, h.path, r.lockPath)
	}
	return nil
}

// heldFrom returns the lock that ctx carries from a Locked section, if any.
func heldFrom(ctx context.Context) (*held, bool) {
	h, ok := ctx.Value(heldKey{}).(*held)
	return h, ok
}

// Locked implements storage.Store.
func (r *Repo) Locked(ctx context.Context, fn func(ctx context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if h, ok := heldFrom(ctx); ok {
		// a nested section runs under the lock of the enclosing one, which
		// is not released before the nested function returns
		h.mu.Lock()
		err := h.usableBy(r)
		if err == nil {
			h.nested++
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
		defer func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.nested--
			if h.nested == 0 {
				h.idle.Broadcast()
			}
		}()
		return fn(ctx)
	}
	return r.hold(ctx, fn)
}

// BeforeWrites installs a guard for repository-owned state. Set it before
// sharing the store. The guard may read the store but must not take its lock.
func (r *Repo) BeforeWrites(guard func(context.Context) error) {
	r.beforeWrite = guard
}

// WithWriteLock runs fn exclusively under the repository lock, even inside
// a Locked section shared by multiple handles. The callback must not reenter it.
func (r *Repo) WithWriteLock(ctx context.Context, fn func() error) error {
	return r.withLock(ctx, fn)
}

// WithReadLock keeps repository-owned reads consistent with store writes.
// The callback must not reenter repository locking.
func (r *Repo) WithReadLock(ctx context.Context, fn func() error) error {
	return r.exclusive(ctx, fn)
}

func (r *Repo) withLock(ctx context.Context, fn func() error) error {
	return r.exclusive(ctx, func() error {
		if r.beforeWrite != nil {
			if err := r.beforeWrite(ctx); err != nil {
				return err
			}
		}
		return fn()
	})
}

// exclusive also serializes calls sharing one enclosing Locked context.
func (r *Repo) exclusive(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h, ok := heldFrom(ctx)
	if !ok {
		return r.hold(ctx, func(context.Context) error { return fn() })
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.usableBy(r); err != nil {
		return err
	}
	return fn()
}

// hold takes the repository lock, runs fn with a context that carries it,
// and releases it. It does not check ctx: callers decide whether a write
// that has started may still be cancelled.
func (r *Repo) hold(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	l, err := lock.Acquire(r.lockPath)
	if err != nil {
		return err
	}
	h := &held{path: r.lockPath}
	h.idle.L = &h.mu
	// deferred, so that the lock is released when fn panics too
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// Wait releases mu, so writes in nested functions can still run
		for h.nested > 0 {
			h.idle.Wait()
		}
		h.released = true
		err = errors.Join(err, l.Release())
	}()
	return fn(context.WithValue(ctx, heldKey{}, h))
}

// Commit implements storage.Store.
func (r *Repo) Commit(ctx context.Context, id storage.ID) (storage.Commit, error) {
	c, err := r.readCommit(ctx, id)
	if err != nil {
		return storage.Commit{}, err
	}
	return fromCommit(c)
}

func (r *Repo) readCommit(ctx context.Context, id storage.ID) (*object.Commit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h, err := toHash(id)
	if err != nil {
		return nil, err
	}
	c, err := object.GetCommit(r.fs, h)
	if err != nil {
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil, fmt.Errorf("%w: commit %s", storage.ErrNotFound, id)
		}
		return nil, fmt.Errorf("read commit %s: %w", id, err)
	}
	return c, nil
}

// Resolve implements storage.Store.
func (r *Repo) Resolve(ctx context.Context, name storage.RefName) (storage.ID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ref, err := storer.ResolveReference(r.fs, plumbing.ReferenceName(name))
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return "", fmt.Errorf("%w: ref %s", storage.ErrNotFound, name)
		}
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}
	h, err := r.peel(ref.Hash())
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}
	return storage.ID(h.String()), nil
}

// Refs implements storage.Store.
func (r *Repo) Refs(ctx context.Context, prefix string) ([]storage.Ref, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	iter, err := r.fs.IterReferences()
	if err != nil {
		return nil, fmt.Errorf("list refs: %w", err)
	}
	var refs []storage.Ref
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().String()
		if ref.Type() != plumbing.HashReference || !strings.HasPrefix(name, "refs/") || !strings.HasPrefix(name, prefix) {
			return nil
		}
		h, err := r.peel(ref.Hash())
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		refs = append(refs, storage.Ref{Name: storage.RefName(name), Target: storage.ID(h.String())})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list refs: %w", err)
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Name < refs[j].Name })
	return refs, nil
}

// UpdateRef implements storage.Store.
func (r *Repo) UpdateRef(ctx context.Context, name storage.RefName, target, old storage.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateRefName(name); err != nil {
		return err
	}
	h, err := toHash(target)
	if err != nil {
		return err
	}
	if _, err := r.Commit(ctx, target); err != nil {
		return fmt.Errorf("update %s: %w", name, err)
	}
	return r.withLock(ctx, func() error {
		if err := r.checkRef(name, old); err != nil {
			return err
		}
		if err := r.checkNameConflict(name); err != nil {
			return err
		}
		if err := r.fs.SetReference(plumbing.NewHashReference(plumbing.ReferenceName(name), h)); err != nil {
			return fmt.Errorf("update %s: %w", name, err)
		}
		return nil
	})
}

// DeleteRef implements storage.Store.
func (r *Repo) DeleteRef(ctx context.Context, name storage.RefName, old storage.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateRefName(name); err != nil {
		return err
	}
	if old == "" {
		return fmt.Errorf("delete %s: the expected current value is required", name)
	}
	return r.withLock(ctx, func() error {
		if err := r.checkRef(name, old); err != nil {
			return err
		}
		if err := r.fs.RemoveReference(plumbing.ReferenceName(name)); err != nil {
			return fmt.Errorf("delete %s: %w", name, err)
		}
		return nil
	})
}

// checkRef reports storage.ErrRefChanged unless name currently points at
// want. An empty want means the ref must not exist. The caller holds the lock.
func (r *Repo) checkRef(name storage.RefName, want storage.ID) error {
	ref, err := r.fs.Reference(plumbing.ReferenceName(name))
	switch {
	case errors.Is(err, plumbing.ErrReferenceNotFound):
		if want != "" {
			return fmt.Errorf("%w: %s does not exist, expected %s", storage.ErrRefChanged, name, want)
		}
		return nil
	case err != nil:
		return fmt.Errorf("read %s: %w", name, err)
	}
	if ref.Type() != plumbing.HashReference {
		return fmt.Errorf("%w: %s is a symbolic ref", storage.ErrRefChanged, name)
	}
	peeled, err := r.peel(ref.Hash())
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	got := storage.ID(peeled.String())
	if got != want {
		if want == "" {
			return fmt.Errorf("%w: %s already exists", storage.ErrRefChanged, name)
		}
		return fmt.Errorf("%w: %s is %s, expected %s", storage.ErrRefChanged, name, got, want)
	}
	return nil
}

// checkNameConflict reports storage.ErrRefNameConflict if creating name
// would conflict with an existing ref: one ref cannot be a path prefix of
// another, as in refs/heads/topic and refs/heads/topic/sub. The file system
// prevents this for loose refs only, so it is checked here for packed refs
// too. The caller holds the lock.
func (r *Repo) checkNameConflict(name storage.RefName) error {
	iter, err := r.fs.IterReferences()
	if err != nil {
		return fmt.Errorf("list refs: %w", err)
	}
	n := string(name)
	return iter.ForEach(func(ref *plumbing.Reference) error {
		other := ref.Name().String()
		if strings.HasPrefix(n, other+"/") || strings.HasPrefix(other, n+"/") {
			return fmt.Errorf("%w: %s conflicts with existing ref %s", storage.ErrRefNameConflict, n, other)
		}
		return nil
	})
}

// checkUnbornBranch reports storage.ErrRefNameConflict if branch does not
// exist yet and creating it would conflict with an existing ref. The caller
// holds the lock.
func (r *Repo) checkUnbornBranch(branch storage.RefName) error {
	_, err := r.fs.Reference(plumbing.ReferenceName(branch))
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return r.checkNameConflict(branch)
	}
	return err
}

// peel follows annotated tag objects from h to the commit they tag.
func (r *Repo) peel(h plumbing.Hash) (plumbing.Hash, error) {
	for range 16 {
		obj, err := r.fs.EncodedObject(plumbing.AnyObject, h)
		if err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return plumbing.ZeroHash, fmt.Errorf("%w: object %s", storage.ErrNotFound, h)
			}
			return plumbing.ZeroHash, err
		}
		switch obj.Type() {
		case plumbing.CommitObject:
			return h, nil
		case plumbing.TagObject:
			tag, err := object.DecodeTag(r.fs, obj)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			h = tag.Target
		default:
			return plumbing.ZeroHash, fmt.Errorf("object %s is a %s: %w", h, obj.Type(), storage.ErrNotCommit)
		}
	}
	return plumbing.ZeroHash, fmt.Errorf("tag chain at %s is too long", h)
}

func validateRefName(name storage.RefName) error {
	if !strings.HasPrefix(string(name), "refs/") {
		return fmt.Errorf("invalid ref name %q: must start with refs/", name)
	}
	if err := plumbing.ReferenceName(name).Validate(); err != nil {
		return fmt.Errorf("invalid ref name %q: %w", name, err)
	}
	return nil
}

func toHash(id storage.ID) (plumbing.Hash, error) {
	if !plumbing.IsHash(string(id)) {
		return plumbing.ZeroHash, fmt.Errorf("invalid object id %q", id)
	}
	return plumbing.NewHash(string(id)), nil
}

func fromCommit(c *object.Commit) (storage.Commit, error) {
	msg, meta, err := decodeMessage(c.Message)
	if err != nil {
		return storage.Commit{}, fmt.Errorf("commit %s: %w", c.Hash, err)
	}
	out := storage.Commit{
		ID:        storage.ID(c.Hash.String()),
		Tree:      storage.ID(c.TreeHash.String()),
		Author:    fromSignature(c.Author),
		Committer: fromSignature(c.Committer),
		Message:   msg,
		Metadata:  meta,
	}
	for _, p := range c.ParentHashes {
		out.Parents = append(out.Parents, storage.ID(p.String()))
	}
	return out, nil
}

func fromSignature(s object.Signature) storage.Signature {
	return storage.Signature{Name: s.Name, Email: s.Email, When: s.When}
}

func toSignature(s storage.Signature) *object.Signature {
	return &object.Signature{Name: s.Name, Email: s.Email, When: s.When}
}
