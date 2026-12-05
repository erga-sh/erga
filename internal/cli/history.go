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
	ID         storage.ID       `json:"id"`
	Kind       *storage.Kind    `json:"kind"`
	Author     historyAuthor    `json:"author"`
	Date       time.Time        `json:"date"`
	Agents     []string         `json:"agents"`
	Message    string           `json:"message"`
	Code       *codeObject      `json:"code"`
	SessionIDs []string         `json:"session_ids"`
	Sessions   []historySession `json:"sessions"`
}

// historySession is one linked session and whether its current local
// normalized contents are available.
type historySession struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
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
	available, err := linkedSessionAvailability(ctx, repo, commits)
	if err != nil {
		return err
	}
	switch {
	case *asJSON:
		entries := make([]historyEntry, 0, len(commits))
		for _, c := range commits {
			entry, err := describeLogEntry(ctx, repo, c, available)
			if err != nil {
				return err
			}
			entries = append(entries, entry)
		}
		return writeJSON(in.stdout, entries)
	case *oneline:
		return writeOneline(ctx, in.stdout, repo.Store(), commits, available)
	default:
		for i, c := range commits {
			if i > 0 {
				if _, err := fmt.Fprintln(in.stdout); err != nil {
					return err
				}
			}
			entry := applySessions(summarizeCommit(c), sessionIDs(c), available)
			var details strings.Builder
			writeSessionLines(&details, entry.Sessions)
			if err := writeHistoryEntry(in.stdout, entry, details.String()); err != nil {
				return err
			}
		}
		return nil
	}
}

func sessionIDs(c storage.Commit) []string {
	if c.Metadata == nil {
		return nil
	}
	return c.Metadata.Sessions
}

func applySessions(entry historyEntry, ids []string, available map[string]bool) historyEntry {
	entry.SessionIDs = []string{}
	entry.Sessions = []historySession{}
	for _, id := range ids {
		entry.SessionIDs = append(entry.SessionIDs, id)
		entry.Sessions = append(entry.Sessions, historySession{ID: id, Available: available[id]})
	}
	return entry
}

// linkedSessionAvailability reports current local normalized contents for
// every linked id. History does not read transcript events, and a missing
// catalog entry is unavailable rather than a failure. The catalog is read
// only when a selected commit has a session trailer.
func linkedSessionAvailability(ctx context.Context, repo *repository.Repository, commits []storage.Commit) (map[string]bool, error) {
	for _, c := range commits {
		if len(sessionIDs(c)) == 0 {
			continue
		}
		entries, err := repo.ListSessions(ctx)
		if err != nil {
			return nil, err
		}
		available := make(map[string]bool, len(entries))
		for _, entry := range entries {
			available[entry.ID] = entry.Available
		}
		return available, nil
	}
	return map[string]bool{}, nil
}

func onelineSessions(c storage.Commit, available map[string]bool) string {
	var b strings.Builder
	for _, id := range sessionIDs(c) {
		b.WriteString(" [session: ")
		b.WriteString(escapeControls(id))
		if !available[id] {
			b.WriteString(" (contents missing)")
		}
		b.WriteByte(']')
	}
	return b.String()
}

func writeSessionLines(b *strings.Builder, sessions []historySession) {
	for _, session := range sessions {
		fmt.Fprintf(b, "session: %s", escapeControls(session.ID))
		if !session.Available {
			b.WriteString(" (contents missing)")
		}
		b.WriteByte('\n')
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

func writeOneline(ctx context.Context, w io.Writer, store storage.Store, commits []storage.Commit, available map[string]bool) error {
	for _, c := range commits {
		id, err := abbreviatedID(ctx, store, c.ID)
		if err != nil {
			return err
		}
		message := strings.TrimSpace(c.Message)
		subject, _, _ := strings.Cut(message, "\n\n")
		subject = strings.Join(strings.Split(subject, "\n"), " ")
		if _, err := fmt.Fprintf(w, "%s %s%s\n", id, subject, onelineSessions(c, available)); err != nil {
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
