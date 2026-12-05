package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/diff"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

// errDifferences signals a successful comparison with differences to Run.
var errDifferences = errors.New("differences found")

func runDiff(in invocation, args []string) error {
	flags := newCommandFlags("diff")
	staged := flags.Bool("staged", false, "")
	nameOnly := flags.Bool("name-only", false, "")
	stat := flags.Bool("stat", false, "")
	exitWithDifferences := flags.Bool("exit-code", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 2 || (*staged && flags.NArg() != 0) {
		return usageError("diff accepts up to two revisions, or --staged")
	}

	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	from, to, err := diffStates(ctx, repo, *staged, flags.Args())
	if err != nil {
		return err
	}

	work := repo.WorkTree()
	changes, err := work.Diff(ctx, from, to)
	if err != nil {
		return err
	}
	format := patchFormat
	switch {
	case *nameOnly:
		format = nameFormat
	case *stat:
		format = statFormat
	}
	if err := writeDiff(ctx, in.stdout, work, from, to, changes, format); err != nil {
		return err
	}
	if *exitWithDifferences && len(changes) > 0 {
		return errDifferences
	}
	return nil
}

func diffStates(ctx context.Context, repo *repository.Repository, staged bool, revisions []string) (from, to storage.State, err error) {
	work := repo.WorkTree()
	from.Kind, to.Kind = storage.IndexState, storage.WorkTreeState
	if staged {
		head, err := work.Head(ctx)
		return storage.State{Kind: storage.CommitState, Commit: head.Commit}, from, err
	}
	if len(revisions) > 0 {
		id, err := storage.ResolveRevision(ctx, repo.Store(), work, revisions[0])
		if err != nil {
			return from, to, err
		}
		from = storage.State{Kind: storage.CommitState, Commit: id}
	}
	if len(revisions) == 2 {
		id, err := storage.ResolveRevision(ctx, repo.Store(), work, revisions[1])
		if err != nil {
			return from, to, err
		}
		to = storage.State{Kind: storage.CommitState, Commit: id}
	}
	return from, to, nil
}

type diffFormat int

const (
	patchFormat diffFormat = iota
	nameFormat
	statFormat
)

func writeDiff(ctx context.Context, out io.Writer, work storage.WorkTree, from, to storage.State, changes []storage.FileChange, format diffFormat) error {
	// Read task.json first so its status can precede the path-ordered patch.
	var taskBefore, taskAfter []byte
	taskIndex := -1
	for i, change := range changes {
		if change.Path != "task.json" || change.Change != storage.Modified {
			continue
		}
		var err error
		taskBefore, taskAfter, err = readDiffFile(ctx, work, from, to, change)
		if err != nil {
			return err
		}
		taskIndex = i
		before, beforeErr := task.Parse(taskBefore)
		after, afterErr := task.Parse(taskAfter)
		if beforeErr == nil && afterErr == nil && before.Status != after.Status {
			if _, err := fmt.Fprintf(out, "status: %s → %s\n", before.Status, after.Status); err != nil {
				return err
			}
		}
		break
	}

	var stats []diff.Stat
	bothStored := from.Kind != storage.WorkTreeState && to.Kind != storage.WorkTreeState
	for i, change := range changes {
		if format == nameFormat {
			if err := diff.WriteName(out, change.Path); err != nil {
				return err
			}
			continue
		}

		before, after := taskBefore, taskAfter
		if i != taskIndex {
			var err error
			before, after, err = readDiffFile(ctx, work, from, to, change)
			if err != nil {
				return err
			}
		}
		if format == statFormat {
			sameStoredBlob := bothStored && change.Old.ID != "" && change.Old.ID == change.New.ID
			stats = append(stats, diff.FileStat(change, before, after, sameStoredBlob))
		} else if err := diff.Write(out, change, before, after); err != nil {
			return err
		}
	}
	return diff.WriteStat(out, stats)
}

func readDiffFile(ctx context.Context, work storage.WorkTree, from, to storage.State, change storage.FileChange) (before, after []byte, err error) {
	if change.Change != storage.Added {
		before, err = work.ReadFile(ctx, from, change.SourcePath())
		if err != nil {
			return nil, nil, fmt.Errorf("read %q from %s: %w", change.SourcePath(), from.Kind, err)
		}
	}
	if change.Change != storage.Deleted {
		after, err = work.ReadFile(ctx, to, change.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("read %q from %s: %w", change.Path, to.Kind, err)
		}
	}
	return before, after, nil
}
