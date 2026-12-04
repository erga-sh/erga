package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/storage/gitstore"
	"github.com/erga-sh/erga/internal/task"
)

// InitOptions controls the initial task and Git exclusion.
type InitOptions struct {
	// Title defaults to the directory name when nil.
	Title     *string
	NoExclude bool
	// Warn receives a diagnostic when Git exclusion is unavailable, if set.
	Warn func(error)
}

// Init creates .erga and its first task in path, without making a commit.
func Init(ctx context.Context, path string, opts InitOptions) (_ *Repository, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if path == "" {
		path = "."
	}
	if err := os.MkdirAll(path, 0o777); err != nil {
		return nil, fmt.Errorf("create repository root: %w", err)
	}
	root, err := canonicalPath(path)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	dir := filepath.Join(root, ergaDirName)
	// Reserve the name exclusively, including against another init. Only
	// remove it on failure if this call was the one that created it.
	if err := os.Mkdir(dir, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("repository already exists: %w", err)
		}
		return nil, fmt.Errorf("create erga directory: %w", err)
	}
	defer func() {
		if err != nil {
			if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("clean up failed init: %w", cleanupErr))
			}
		}
	}()

	title := filepath.Base(root)
	if opts.Title != nil {
		title = *opts.Title
	}
	initialTask, err := task.New(title)
	if err != nil {
		return nil, fmt.Errorf("create first task: %w", err)
	}
	metadata, err := initialTask.Marshal()
	if err != nil {
		return nil, fmt.Errorf("encode first task: %w", err)
	}
	store, err := gitstore.Init(ctx, dir)
	if err != nil {
		return nil, err
	}
	repo, err := openRepository(dir, root, store)
	if err != nil {
		return nil, err
	}
	err = repo.Locked(ctx, func(ctx context.Context) error {
		if err := os.Mkdir(filepath.Join(dir, "sessions"), 0o700); err != nil {
			return fmt.Errorf("create sessions directory: %w", err)
		}
		work := repo.WorkTree().Path()
		for _, file := range []struct {
			path string
			data []byte
		}{
			{filepath.Join(work, "task.json"), metadata},
			{filepath.Join(work, "task.md"), []byte(task.MarkdownTemplate)},
			{filepath.Join(dir, configFile), []byte("{}\n")},
		} {
			if err := os.WriteFile(file.path, file.data, 0o600); err != nil {
				return fmt.Errorf("write initial file: %w", err)
			}
		}
		if opts.NoExclude {
			return nil
		}
		codeRepo, err := code.Discover(ctx, root, "")
		if errors.Is(err, code.ErrGitUnavailable) {
			if opts.Warn != nil {
				opts.Warn(fmt.Errorf("skipping Git exclusion: %w", err))
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("discover git work tree: %w", err)
		}
		if codeRepo != nil {
			return codeRepo.ExcludeErga(ctx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return repo, nil
}
