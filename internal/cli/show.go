package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/diff"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

type historyCommitter struct {
	historyAuthor
	Date time.Time `json:"date"`
}

type showResult struct {
	historyEntry
	Tree            storage.ID       `json:"tree"`
	Parents         []storage.ID     `json:"parents"`
	Committer       historyCommitter `json:"committer"`
	MetadataVersion *int             `json:"metadata_version"`
	TaskID          *string          `json:"task_id"`
	Models          []string         `json:"models"`
	SessionIDs      []string         `json:"session_ids"`
	HandoffTo       *string          `json:"handoff_to"`
	Code            *showCode        `json:"code"`
	Diff            string           `json:"diff"`
}

type showCode struct {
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

func runShow(in invocation, args []string) error {
	flags := newCommandFlags("show")
	asJSON := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return usageError("show accepts at most one revision")
	}

	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	id, err := historyRevision(ctx, repo, flags.Args(), false)
	if err != nil {
		return err
	}
	c, err := repo.Store().Commit(ctx, id)
	if err != nil {
		return err
	}

	from := storage.State{Kind: storage.CommitState}
	if len(c.Parents) > 0 {
		from.Commit = c.Parents[0]
	}
	to := storage.State{Kind: storage.CommitState, Commit: id}
	var patch strings.Builder
	if err := diff.WriteStates(ctx, &patch, repo.WorkTree(), from, to); err != nil {
		return err
	}

	result, err := describeCommit(ctx, repo, c)
	if err != nil {
		return err
	}
	result.Diff = patch.String()
	if *asJSON {
		return writeJSON(in.stdout, result)
	}
	return writeShow(in.stdout, result)
}

func describeCommit(ctx context.Context, repo *repository.Repository, c storage.Commit) (showResult, error) {
	out := showResult{
		historyEntry: summarizeCommit(c),
		Tree:         c.Tree,
		Parents:      append([]storage.ID{}, c.Parents...),
		Committer:    historyCommitter{historyAuthor{c.Committer.Name, c.Committer.Email}, c.Committer.When},
		Models:       []string{},
		SessionIDs:   []string{},
	}
	m := c.Metadata
	if m == nil {
		return out, nil
	}
	out.MetadataVersion = &m.Version
	out.TaskID = &m.Task
	out.Models = append(out.Models, m.Models...)
	out.SessionIDs = append(out.SessionIDs, m.Sessions...)
	out.HandoffTo = optionalString(m.HandoffTo)
	if m.CodeDirty != nil {
		path, _, err := repo.GetConfig(ctx, "code.path")
		if err != nil {
			return showResult{}, err
		}
		ref := code.Reference{Commit: m.CodeCommit, Branch: m.CodeBranch, Dirty: *m.CodeDirty,
			Snapshot: m.CodeSnapshot, Path: m.CodePath}
		out.Code = &showCode{
			Commit: optionalString(m.CodeCommit), Branch: optionalString(m.CodeBranch),
			Snapshot: optionalString(m.CodeSnapshot), Path: optionalString(m.CodePath),
			Dirty: ref.Dirty, Recoverable: ref.Recoverable(), Available: ref.Available(ctx, repo.Root(), path),
			Remotes: append([]string{}, m.CodeRemotes...), Roots: append([]string{}, m.CodeRoots...),
		}
	}
	return out, nil
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func writeShow(w io.Writer, result showResult) error {
	var details strings.Builder
	if result.MetadataVersion != nil {
		fmt.Fprintf(&details, "metadata version: %d\n", *result.MetadataVersion)
	}
	writeOptional(&details, "task", result.TaskID)
	for _, model := range result.Models {
		fmt.Fprintf(&details, "model: %s\n", model)
	}
	for _, session := range result.SessionIDs {
		fmt.Fprintf(&details, "session: %s\n", session)
	}
	writeOptional(&details, "handoff to", result.HandoffTo)
	if c := result.Code; c != nil {
		fmt.Fprintf(&details, "code: dirty=%t, recoverable=%t, available=%t\n", c.Dirty, c.Recoverable, c.Available)
		writeOptional(&details, "  commit", c.Commit)
		writeOptional(&details, "  branch", c.Branch)
		writeOptional(&details, "  snapshot", c.Snapshot)
		writeOptional(&details, "  path", c.Path)
		for _, remote := range c.Remotes {
			fmt.Fprintf(&details, "  remote: %s\n", remote)
		}
		for _, root := range c.Roots {
			fmt.Fprintf(&details, "  root: %s\n", root)
		}
	}
	if err := writeHistoryEntry(w, result.historyEntry, details.String()); err != nil {
		return err
	}
	if result.Diff != "" {
		_, err := io.WriteString(w, "\n"+result.Diff)
		return err
	}
	return nil
}

func writeOptional(w *strings.Builder, key string, value *string) {
	if value != nil {
		fmt.Fprintf(w, "%s: %s\n", key, *value)
	}
}
