package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

var errCaptureProject = errors.New("could not verify session project association")
var errCaptureProjectMismatch = errors.New("session belongs to a different project")

func captureProjectRoot(ctx context.Context, repo *repository.Repository) (string, error) {
	configured, _, err := repo.GetConfig(ctx, "code.path")
	if err != nil {
		return "", errCaptureProject
	}
	root := repo.Root()
	if configured != "" {
		workTree, err := code.Discover(ctx, root, configured)
		if err != nil || workTree == nil {
			return "", errCaptureProject
		}
		root = workTree.Root()
	}
	physical, err := changeDir("", root)
	if err != nil {
		return "", errCaptureProject
	}
	return physical, nil
}

func captureProject(ctx context.Context, repo *repository.Repository, selected, origin string) (captureDirectory, error) {
	if !filepath.IsAbs(origin) {
		return captureDirectory{}, errCaptureProject
	}
	directory, err := verifyCaptureDirectory(origin)
	if err != nil {
		return captureDirectory{}, errCaptureProject
	}
	project := directory.path
	root, err := captureProjectRoot(ctx, repo)
	if err != nil || !sameCapturePath(root, selected) {
		return captureDirectory{}, errCaptureProject
	}
	if _, ok := captureRelativePath(root, project); !ok {
		return captureDirectory{}, errCaptureProjectMismatch
	}

	owner, err := repository.Discover(ctx, project, "", false)
	if err != nil && !errors.Is(err, storage.ErrRepositoryNotFound) {
		return captureDirectory{}, errCaptureProject
	}
	if owner != nil && !sameCapturePath(owner.Dir(), repo.Dir()) {
		return captureDirectory{}, errCaptureProjectMismatch
	}
	sameTree, err := sameCaptureWorkTree(ctx, root, project)
	if err != nil {
		return captureDirectory{}, errCaptureProject
	}
	if !sameTree {
		return captureDirectory{}, errCaptureProjectMismatch
	}
	return directory, nil
}

func sameCaptureWorkTree(ctx context.Context, root, project string) (bool, error) {
	// The callers already resolved both directories physically. A single
	// physical directory cannot belong to two Git worktrees. Avoid launching
	// Git for this case on the hook's deadline path.
	if sameCapturePath(root, project) {
		return true, nil
	}
	base, err := code.Discover(ctx, root, "")
	if errors.Is(err, code.ErrGitUnavailable) && !hasGitMarker(project) {
		// Projects without Git still support capture. With a repository
		// marker present, Git is needed to verify the work tree boundary.
		return true, nil
	}
	if err != nil {
		return false, err
	}
	origin, err := code.Discover(ctx, project, "")
	if err != nil {
		return false, err
	}
	if base == nil || origin == nil {
		return base == origin, nil
	}
	baseRoot, err := changeDir("", base.Root())
	if err != nil {
		return false, err
	}
	originRoot, err := changeDir("", origin.Root())
	if err != nil {
		return false, err
	}
	return sameCapturePath(baseRoot, originRoot), nil
}

func hasGitMarker(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func sameCapturePath(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}

func captureRelativePath(root, path string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	return rel, err == nil && filepath.IsLocal(rel)
}
