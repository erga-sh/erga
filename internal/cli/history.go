package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

type historyAuthor struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type historyEntry struct {
	ID      storage.ID    `json:"id"`
	Kind    *storage.Kind `json:"kind"`
	Author  historyAuthor `json:"author"`
	Date    time.Time     `json:"date"`
	Agents  []string      `json:"agents"`
	Message string        `json:"message"`
	Code    *codeObject   `json:"code"`
}

func summarizeCommit(c storage.Commit) historyEntry {
	entry := historyEntry{
		ID: c.ID, Author: historyAuthor{c.Author.Name, c.Author.Email},
		Date: c.Author.When, Message: c.Message, Agents: []string{},
	}
	if c.Metadata != nil {
		entry.Kind = &c.Metadata.Kind
		entry.Agents = append(entry.Agents, c.Metadata.Agents...)
	}
	return entry
}

func runLog(in invocation, args []string) error {
	flags := newCommandFlags("log")
	count := flags.IntP("max-count", "n", 0, "")
	oneline := flags.Bool("oneline", false, "")
	asJSON := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return usageError("log accepts at most one revision")
	}
	if *count < 0 {
		return usageError("log count must be non-negative")
	}
	limit := -1
	if flags.Changed("max-count") {
		limit = *count
	}

	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	start, err := historyRevision(ctx, repo, flags.Args(), true)
	if err != nil {
		return err
	}
	var commits []storage.Commit
	if start != "" {
		commits, err = repo.Store().History(ctx, start, limit)
		if err != nil {
			return err
		}
	}
	if err := warnHistoryWithoutGit(in.stderr, commits); err != nil {
		return err
	}
	switch {
	case *asJSON:
		entries := make([]historyEntry, 0, len(commits))
		for _, c := range commits {
			entry, err := describeLogEntry(ctx, repo, c)
			if err != nil {
				return err
			}
			entries = append(entries, entry)
		}
		return writeJSON(in.stdout, entries)
	case *oneline:
		return writeOneline(ctx, in.stdout, repo.Store(), commits)
	default:
		for i, c := range commits {
			if i > 0 {
				if _, err := fmt.Fprintln(in.stdout); err != nil {
					return err
				}
			}
			if err := writeHistoryEntry(in.stdout, summarizeCommit(c), ""); err != nil {
				return err
			}
		}
		return nil
	}
}

func historyRevision(ctx context.Context, repo *repository.Repository, args []string, allowUnborn bool) (storage.ID, error) {
	if len(args) > 0 {
		return storage.ResolveRevision(ctx, repo.Store(), repo.WorkTree(), args[0])
	}
	if allowUnborn {
		head, err := repo.WorkTree().Head(ctx)
		if err != nil && !errors.Is(err, storage.ErrNotCommit) {
			return "", err
		}
		if err == nil && head.Commit == "" && !head.Detached() {
			return "", nil
		}
	}
	return storage.ResolveRevision(ctx, repo.Store(), repo.WorkTree(), "HEAD")
}

func writeOneline(ctx context.Context, w io.Writer, store storage.Store, commits []storage.Commit) error {
	for _, c := range commits {
		id, err := abbreviatedID(ctx, store, c.ID)
		if err != nil {
			return err
		}
		message := strings.TrimSpace(c.Message)
		subject, _, _ := strings.Cut(message, "\n\n")
		subject = strings.Join(strings.Split(subject, "\n"), " ")
		if _, err := fmt.Fprintf(w, "%s %s\n", id, subject); err != nil {
			return err
		}
	}
	return nil
}

func abbreviatedID(ctx context.Context, store storage.Store, id storage.ID) (storage.ID, error) {
	for n := 7; n < len(id); n++ {
		prefix := id[:n]
		matches, err := store.ObjectsWithPrefix(ctx, string(prefix))
		if err != nil {
			return "", err
		}
		if len(matches) == 1 && matches[0].ID == id {
			return prefix, nil
		}
	}
	return id, nil
}

func writeHistoryEntry(w io.Writer, entry historyEntry, details string) error {
	var out strings.Builder
	fmt.Fprintf(&out, "commit %s\nauthor: %s <%s>\ndate: %s\n", entry.ID,
		entry.Author.Name, entry.Author.Email, entry.Date.Format(time.RFC3339))
	if entry.Kind != nil {
		fmt.Fprintf(&out, "kind: %s\n", *entry.Kind)
	}
	for _, agent := range entry.Agents {
		fmt.Fprintf(&out, "agent: %s\n", agent)
	}
	out.WriteString(details)
	out.WriteByte('\n')
	for line := range strings.SplitSeq(strings.TrimRight(entry.Message, "\n"), "\n") {
		fmt.Fprintf(&out, "    %s\n", line)
	}
	_, err := io.WriteString(w, out.String())
	return err
}
