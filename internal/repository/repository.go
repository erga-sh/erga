// Package repository owns an erga repository's storage and editable work tree.
package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/storage/gitstore"
)

const ergaDirName = ".erga"

// Repository is an open store and its default work tree.
type Repository struct {
	dir      string
	root     string
	store    *gitstore.Repo
	workTree *gitstore.WorkTree
}

// Dir returns the absolute path to the erga directory.
func (r *Repository) Dir() string { return r.dir }

// Root returns the absolute path to the directory that contains the erga directory.
func (r *Repository) Root() string { return r.root }

// Store returns the repository's store.
func (r *Repository) Store() storage.Store { return r.store }

// WorkTree returns the repository's default work tree.
func (r *Repository) WorkTree() storage.WorkTree { return r.workTree }

// Locked runs fn under the same lock used by store and work tree writes.
func (r *Repository) Locked(ctx context.Context, fn func(context.Context) error) error {
	return r.store.Locked(ctx, fn)
}

// Discover searches upward from start for the nearest .erga directory. When
// overrideSet is true, override selects the erga directory and disables the
// search. A relative override is resolved from start, and an empty override
// selects no repository.
func Discover(ctx context.Context, start, override string, overrideSet bool) (*Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if overrideSet {
		if override == "" {
			return nil, storage.ErrRepositoryNotFound
		}
		if !filepath.IsAbs(override) {
			override = filepath.Join(start, override)
		}
		return Open(ctx, override)
	}

	dir, err := DiscoverDir(ctx, start)
	if err != nil {
		return nil, err
	}
	return Open(ctx, dir)
}

// DiscoverDir searches upward for an erga repository entry without opening it.
// The returned path can refer to a store that cannot be opened.
func DiscoverDir(ctx context.Context, start string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, err := canonicalPath(start)
	if err != nil {
		return "", fmt.Errorf("resolve discovery directory: %w", err)
	}
	for {
		candidate := filepath.Join(dir, ergaDirName)
		if _, err := os.Lstat(candidate); err == nil {
			return candidate, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("discover repository: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%w from %s", storage.ErrRepositoryNotFound, start)
		}
		dir = parent
	}
}

// Open opens the selected erga directory without searching its parents.
func Open(ctx context.Context, dir string) (*Repository, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, storage.ErrRepositoryNotFound
	}
	// Keep the logical parent for code discovery, even when the erga directory
	// itself is a symlink. Use the physical path for storage and locking.
	path, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve erga directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s", storage.ErrRepositoryNotFound, dir)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve erga directory: %w", err)
	}
	store, err := gitstore.Open(ctx, resolved)
	if err != nil {
		return nil, err
	}
	return openRepository(resolved, filepath.Dir(path), store)
}

func openRepository(dir, root string, store *gitstore.Repo) (*Repository, error) {
	workTree, err := store.DefaultWorkTree()
	if err != nil {
		return nil, err
	}
	repo := &Repository{dir: dir, root: root, store: store, workTree: workTree}
	store.BeforeWrites(repo.recoverCommitReceipt)
	return repo, nil
}

func canonicalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
