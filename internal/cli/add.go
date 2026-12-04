package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/erga-sh/erga/internal/repository"
)

func runAdd(in invocation, args []string) error {
	flags := newCommandFlags("add")
	all := flags.BoolP("all", "A", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if !*all && flags.NArg() == 0 {
		return usageError("add requires a pathspec or --all")
	}
	ctx := context.Background()
	repo, dir, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	work := repo.WorkTree()
	if flags.NArg() == 0 {
		return work.StageAll(ctx)
	}

	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve current directory: %w", err)
	}
	prefix, err := filepath.Rel(work.Path(), dir)
	if err != nil || prefix == ".." || strings.HasPrefix(prefix, ".."+string(filepath.Separator)) {
		prefix = "."
	}
	paths := flags.Args()
	for i, path := range paths {
		if strings.TrimSpace(path) == "" || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
			return fmt.Errorf("stage %q: expected a relative pathspec", path)
		}
		paths[i] = filepath.Join(prefix, path)
	}
	return work.Stage(ctx, paths...)
}

func discoverRepository(ctx context.Context, in invocation) (*repository.Repository, string, error) {
	dir, override, err := in.repositoryPaths()
	if err != nil {
		return nil, "", err
	}
	repo, err := repository.Discover(ctx, dir, override, in.ergaDirSet)
	return repo, dir, err
}
