package code

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
)

// PathState reports Git's view of a project-relative path without updating
// the index. The project may be a subdirectory of the enclosing work tree.
func PathState(ctx context.Context, project, name string) (string, error) {
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("invalid project path %q", name)
	}
	repo, err := Discover(ctx, project, "")
	switch {
	case errors.Is(err, ErrGitUnavailable):
		return "unknown", nil
	case err != nil:
		return "", err
	case repo == nil:
		return "not in Git", nil
	}
	// These read-only queries need the user's effective ignore configuration.
	g := repo.git
	g.dir = project
	relative := filepath.ToSlash(name)
	tracked, err := g.runWithEnv(ctx, nil, "ls-files", "-z", "--", ":(literal)"+relative)
	if err != nil {
		return "", err
	}
	if len(tracked) > 0 {
		return "tracked", nil
	}
	_, err = g.runWithEnv(ctx, nil, "check-ignore", "--quiet", "--", relative)
	switch {
	case err == nil:
		return "ignored", nil
	case gitNoResult(err):
		return "untracked", nil
	default:
		return "", err
	}
}
