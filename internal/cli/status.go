package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/storage"
)

type statusResult struct {
	PendingSessionCount      int            `json:"pending_session_count"`
	MissingPendingSessionIDs []string       `json:"missing_pending_session_ids"`
	Branch                   *string        `json:"branch"`
	Commit                   *string        `json:"commit"`
	Task                     *statusTask    `json:"task"`
	Changes                  []statusChange `json:"changes"`
	GitAvailable             bool           `json:"git_available"`
	Code                     *codeObject    `json:"code"`
}

type statusTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

type statusChange struct {
	Path     string `json:"path"`
	OldPath  string `json:"old_path,omitempty"`
	Staged   string `json:"staged"`
	Unstaged string `json:"unstaged"`
}

func runStatus(in invocation, args []string) error {
	flags := newCommandFlags("status")
	short := flags.BoolP("short", "s", false, "")
	jsonOut := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("status takes no positional arguments")
	}
	if *short && *jsonOut {
		return usageError("status accepts only one of --short and --json")
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	work := repo.WorkTree()
	changes, err := work.Status(ctx)
	if err != nil {
		return fmt.Errorf("work tree status: %w", err)
	}
	if *short {
		return writeShortStatus(in.stdout, changes)
	}

	head, err := work.Head(ctx)
	if err != nil {
		return err
	}
	ref, err := associatedCodeReference(ctx, repo)
	gitAvailable := !errors.Is(err, code.ErrGitUnavailable)
	if err != nil && gitAvailable {
		return err
	}
	if !gitAvailable {
		if err := warnGitUnavailable(in.stderr); err != nil {
			return err
		}
	}
	result := statusResult{
		Branch:       statusString(strings.TrimPrefix(string(head.Branch), "refs/heads/")),
		Commit:       statusString(string(head.Commit)),
		Changes:      make([]statusChange, 0, len(changes)),
		GitAvailable: gitAvailable,
	}
	if result.Code, err = describeCode(ctx, repo, ref); err != nil {
		return err
	}
	currentTask, err := readSnapshotTask(ctx, work, storage.State{Kind: storage.WorkTreeState})
	if err != nil {
		if _, err := fmt.Fprintf(in.stderr, "warning: cannot read work tree task.json: %v\n", err); err != nil {
			return err
		}
	} else {
		result.Task = &statusTask{ID: currentTask.ID, Title: currentTask.Title, Status: string(currentTask.Status)}
	}
	pending, err := repo.CurrentPendingSessions(ctx)
	if err != nil {
		return err
	}
	result.MissingPendingSessionIDs = []string{}
	for _, link := range pending {
		if link.Available {
			result.PendingSessionCount++
		} else {
			result.MissingPendingSessionIDs = append(result.MissingPendingSessionIDs, link.ID)
		}
	}
	for _, change := range changes {
		result.Changes = append(result.Changes, statusChange{
			Path: change.Path, OldPath: change.OldPath, Staged: change.Staged.String(), Unstaged: change.Unstaged.String(),
		})
	}
	if *jsonOut {
		return writeJSON(in.stdout, result)
	}
	return writeHumanStatus(in.stdout, result)
}

func statusString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func writeHumanStatus(w io.Writer, result statusResult) error {
	var text strings.Builder
	if result.Branch != nil {
		fmt.Fprintf(&text, "branch: %s\n", *result.Branch)
	} else {
		fmt.Fprintf(&text, "detached HEAD: %s\n", *result.Commit)
	}
	if result.Task != nil {
		fmt.Fprintf(&text, "task: %s %s (%s)\n", result.Task.ID, result.Task.Title, result.Task.Status)
	}
	fmt.Fprintf(&text, "pending sessions: %d\n", result.PendingSessionCount)
	for _, id := range result.MissingPendingSessionIDs {
		fmt.Fprintf(&text, "pending session: %s (contents missing)\n", id)
	}
	switch {
	case result.Code != nil:
		c := result.Code
		text.WriteString("code: ")
		if c.Branch != nil {
			fmt.Fprintf(&text, "%s at ", *c.Branch)
		}
		if c.Commit == nil {
			text.WriteString("no commits yet")
		} else {
			text.WriteString(*c.Commit)
		}
		if c.Dirty {
			text.WriteString(", uncommitted changes")
		}
		text.WriteString(" (")
		if !c.Recoverable {
			text.WriteString("not ")
		}
		text.WriteString("recoverable, ")
		if !c.Available {
			text.WriteString("not ")
		}
		text.WriteString("available)\n")
	case result.GitAvailable:
		text.WriteString("code: no code repository\n")
	}
	for _, change := range result.Changes {
		name := quoteStatusPath(change.Path)
		if change.OldPath != "" {
			name = quoteStatusPath(change.OldPath) + " -> " + name
		}
		if change.Staged != "unmodified" {
			fmt.Fprintf(&text, "staged:   %s %s\n", change.Staged, name)
		}
		switch change.Unstaged {
		case "untracked":
			fmt.Fprintf(&text, "untracked: %s\n", quoteStatusPath(change.Path))
		case "unmodified":
		default:
			fmt.Fprintf(&text, "unstaged: %s %s\n", change.Unstaged, name)
		}
	}
	if len(result.Changes) == 0 {
		text.WriteString("work tree clean\n")
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func writeShortStatus(w io.Writer, changes []storage.FileStatus) error {
	var text strings.Builder
	untracked := make(map[string]bool)
	for _, change := range changes {
		unstaged := change.Unstaged
		if unstaged == storage.Untracked {
			name := change.Path
			if change.UntrackedDir != "" {
				name = change.UntrackedDir
			}
			untracked[name] = true
			unstaged = storage.Unmodified
		}
		if change.Staged == storage.Unmodified && unstaged == storage.Unmodified {
			continue
		}
		name := quoteStatusPath(change.Path)
		if change.OldPath != "" {
			name = quoteStatusPath(change.OldPath) + " -> " + name
		}
		fmt.Fprintf(&text, "%c%c %s\n", shortChange(change.Staged), shortChange(unstaged), name)
	}
	names := make([]string, 0, len(untracked))
	for name := range untracked {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(&text, "?? %s\n", quoteStatusPath(name))
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func shortChange(change storage.Change) byte {
	switch change {
	case storage.Added:
		return 'A'
	case storage.Modified:
		return 'M'
	case storage.Deleted:
		return 'D'
	case storage.TypeChanged:
		return 'T'
	case storage.Renamed:
		return 'R'
	default:
		return ' '
	}
}

// quoteStatusPath uses Git's C-style byte escaping for porcelain paths.
func quoteStatusPath(name string) string {
	if strings.IndexFunc(name, func(r rune) bool {
		return r <= ' ' || r >= 0x7f || r == '"' || r == '\\'
	}) == -1 {
		return name
	}
	var text strings.Builder
	text.WriteByte('"')
	for i := 0; i < len(name); i++ {
		b := name[i]
		switch b {
		case '\a', '\b', '\t', '\n', '\v', '\f', '\r':
			text.WriteByte('\\')
			text.WriteByte("abtnvfr"[strings.IndexByte("\a\b\t\n\v\f\r", b)])
		case '"', '\\':
			text.WriteByte('\\')
			text.WriteByte(b)
		default:
			if b < ' ' || b >= 0x7f {
				fmt.Fprintf(&text, "\\%03o", b)
			} else {
				text.WriteByte(b)
			}
		}
	}
	text.WriteByte('"')
	return text.String()
}
