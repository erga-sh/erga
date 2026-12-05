package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

func warnGitUnavailable(stderr io.Writer) error {
	_, err := fmt.Fprintln(stderr, "warning: git executable not available, code features are unavailable")
	return err
}

func warnHistoryWithoutGit(stderr io.Writer, commits []storage.Commit) error {
	for _, commit := range commits {
		ref := recordedCode(commit)
		if ref == nil || ref.Commit == "" {
			continue
		}
		if errors.Is(code.CheckGit(), code.ErrGitUnavailable) {
			return warnGitUnavailable(stderr)
		}
		break
	}
	return nil
}

// codeObject is the code reference object that status, show, and log report.
type codeObject struct {
	Commit      *string  `json:"commit"`
	Branch      *string  `json:"branch"`
	Snapshot    *string  `json:"snapshot"`
	Path        *string  `json:"path"`
	Dirty       bool     `json:"dirty"`
	Recoverable bool     `json:"recoverable"`
	Available   bool     `json:"available"`
	Remotes     []string `json:"remotes"`
	Roots       []string `json:"roots"`
}

// describeCode builds the code reference object, computing recoverable and
// available in one place for every command. A nil reference gives nil.
func describeCode(ctx context.Context, repo *repository.Repository, ref *code.Reference) (*codeObject, error) {
	if ref == nil {
		return nil, nil
	}
	path, _, err := repo.GetConfig(ctx, "code.path")
	if err != nil {
		return nil, err
	}
	return &codeObject{
		Commit: optionalString(ref.Commit), Branch: optionalString(ref.Branch),
		Snapshot: optionalString(ref.Snapshot), Path: optionalString(ref.Path),
		Dirty: ref.Dirty, Recoverable: ref.Recoverable(), Available: ref.Available(ctx, repo.Root(), path),
		Remotes: append([]string{}, ref.Remotes...), Roots: append([]string{}, ref.Roots...),
	}, nil
}

// recordedCode returns the code reference recorded in a commit, or nil.
func recordedCode(c storage.Commit) *code.Reference {
	m := c.Metadata
	if m == nil || m.CodeDirty == nil {
		return nil
	}
	return &code.Reference{
		Commit: m.CodeCommit, Branch: m.CodeBranch, Dirty: *m.CodeDirty, Snapshot: m.CodeSnapshot,
		Remotes: m.CodeRemotes, Roots: m.CodeRoots, Path: m.CodePath,
	}
}

// describeLogEntry is a log entry with the commit's code reference.
// available reports current local session contents by id.
func describeLogEntry(ctx context.Context, repo *repository.Repository, c storage.Commit, available map[string]bool) (historyEntry, error) {
	entry := applySessions(summarizeCommit(c), sessionIDs(c), available)
	var err error
	entry.Code, err = describeCode(ctx, repo, recordedCode(c))
	return entry, err
}
