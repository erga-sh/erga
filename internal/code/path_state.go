package code

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	query := func(args ...string) ([]byte, error) {
		return g.runWithEnv(ctx, gitUserConfigEnv(), append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	}
	tracked, err := query("ls-files", "-z", "--", ":(icase,literal)"+relative)
	if err != nil {
		return "", err
	}
	for candidate := range strings.SplitSeq(string(tracked), "\x00") {
		if candidate == relative {
			return "tracked", nil
		}
		if candidate == "" {
			continue
		}
		same, err := sameWorkTreeFile(project, name, candidate)
		if err != nil {
			return "", err
		}
		if same {
			return "tracked", nil
		}
	}
	_, err = query("check-ignore", "--quiet", "--", relative)
	switch {
	case err == nil:
		return "ignored", nil
	case gitNoResult(err):
		return "untracked", nil
	default:
		return "", err
	}
}

// Git's case-insensitive pathspec finds possible aliases. The filesystem
// decides whether a candidate actually denotes the requested file.
func sameWorkTreeFile(project, target, candidate string) (bool, error) {
	name, err := filepath.Localize(candidate)
	if err != nil {
		return false, nil
	}
	targetInfo, err := os.Lstat(filepath.Join(project, target))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	candidateInfo, err := os.Lstat(filepath.Join(project, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !os.SameFile(targetInfo, candidateInfo) {
		return false, nil
	}
	// Distinct names on a case-sensitive filesystem can be hard links to
	// the same inode. Check for both spellings in the actual directory.
	targetBase, candidateBase := filepath.Base(target), filepath.Base(name)
	if targetBase != candidateBase && filepath.Dir(target) == filepath.Dir(name) {
		entries, err := os.ReadDir(filepath.Join(project, filepath.Dir(target)))
		if err != nil {
			return false, err
		}
		var foundTarget, foundCandidate bool
		for _, entry := range entries {
			foundTarget = foundTarget || entry.Name() == targetBase
			foundCandidate = foundCandidate || entry.Name() == candidateBase
		}
		return !foundTarget || !foundCandidate, nil
	}
	return true, nil
}
