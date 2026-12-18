package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

func runCommit(in invocation, args []string) error {
	flags := newCommandFlags("commit")
	message := flags.StringP("message", "m", "", "")
	all := flags.BoolP("all", "a", false, "")
	allowEmpty := flags.Bool("allow-empty", false, "")
	agent := flags.String("agent", "", "")
	sessions := flags.StringArray("session", nil, "")
	kind := flags.String("kind", string(storage.KindManual), "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("commit does not take positional arguments")
	}
	switch storage.Kind(*kind) {
	case storage.KindManual, storage.KindCheckpoint:
	default:
		return usageError("--kind must be manual or checkpoint")
	}

	var agents []string
	if flags.Changed("agent") {
		if err := storage.ValidateAgentName(*agent); err != nil {
			return usageError(fmt.Sprintf("--agent: %v", err))
		}
		agents = []string{*agent}
	}

	for _, id := range *sessions {
		if !repository.ValidSessionID(id) {
			return usageError("--session requires a full erga session id")
		}
	}

	if !flags.Changed("message") && !in.stdinIsTerminal() {
		return usageError("commit requires -m when standard input is not a terminal")
	}
	ctx := context.Background()
	repo, dir, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	if !flags.Changed("message") {
		*message, err = editCommitMessage(ctx, in, dir)
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(*message) == "" {
		return errors.New("empty commit message")
	}

	work := repo.WorkTree()
	var committed storage.Commit
	err = repo.Locked(ctx, func(ctx context.Context) error {
		if *all {
			if err := work.StageTracked(ctx); err != nil {
				return err
			}
		}
		id, err := validateSnapshot(ctx, work)
		if err != nil {
			return err
		}
		metadata := storage.Metadata{Version: storage.MetadataVersion, Kind: storage.Kind(*kind), Task: id, Agents: agents}
		author, err := commitIdentity(ctx, repo, "GIT_AUTHOR")
		if err != nil {
			return err
		}
		committer, err := commitIdentity(ctx, repo, "GIT_COMMITTER")
		if err != nil {
			return err
		}
		if err := recordCodeReference(ctx, in, repo, &metadata); err != nil {
			return err
		}
		committed, err = repo.Commit(ctx, storage.CommitRequest{
			Message: *message, Author: author, Committer: committer, Metadata: &metadata, AllowEmpty: *allowEmpty,
		}, *sessions)
		return err
	})
	if committed.ID == "" {
		return err
	}
	if err != nil {
		_, _ = fmt.Fprintf(in.stderr, "warning: commit %s was published: %v\n", committed.ID, err)
	}
	subject, _, _ := strings.Cut(committed.Message, "\n")
	if _, err := fmt.Fprintf(in.stdout, "[%s] %s\n", committed.ID, subject); err != nil {
		_, _ = fmt.Fprintf(in.stderr, "warning: commit %s was published: %v\n", committed.ID, err)
	}
	return nil
}

func validateSnapshot(ctx context.Context, work storage.WorkTree) (string, error) {
	index := storage.State{Kind: storage.IndexState}
	staged, err := readSnapshotTask(ctx, work, index)
	if err != nil {
		return "", err
	}
	if _, err := work.ReadFile(ctx, index, "task.md"); err != nil {
		return "", err
	}
	data, err := work.ReadFile(ctx, index, "artifacts.json")
	if err == nil {
		if _, err := task.ParseArtifacts(data); err != nil {
			return "", fmt.Errorf("staged artifacts.json: %w", err)
		}
	} else if !errors.Is(err, storage.ErrNotFound) {
		return "", err
	}
	head, err := work.Head(ctx)
	if err != nil {
		return "", err
	}
	if head.Commit != "" {
		previous, err := readSnapshotTask(ctx, work, storage.State{Kind: storage.CommitState, Commit: head.Commit})
		if err != nil {
			return "", err
		}
		if staged.ID != previous.ID {
			return "", fmt.Errorf("staged task id %s differs from HEAD task id %s", staged.ID, previous.ID)
		}
	}
	return staged.ID, nil
}

func readSnapshotTask(ctx context.Context, work storage.WorkTree, state storage.State) (task.Task, error) {
	data, err := work.ReadFile(ctx, state, "task.json")
	if err != nil {
		return task.Task{}, err
	}
	value, err := task.Parse(data)
	if err != nil {
		return task.Task{}, fmt.Errorf("task.json in %s: %w", state.Kind, err)
	}
	return value, nil
}

func commitIdentity(ctx context.Context, repo *repository.Repository, prefix string) (storage.Signature, error) {
	name, err := commitIdentityField(ctx, repo, prefix+"_NAME", "user.name")
	if err != nil {
		return storage.Signature{}, err
	}
	email, err := commitIdentityField(ctx, repo, prefix+"_EMAIL", "user.email")
	return storage.Signature{Name: name, Email: email}, err
}

func commitIdentityField(ctx context.Context, repo *repository.Repository, env, key string) (string, error) {
	value, set := os.LookupEnv(env)
	source := env
	if !set {
		var err error
		value, _, err = repo.GetConfig(ctx, key)
		if err != nil {
			return "", err
		}
		source = key
	}
	if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "<>\r\n\x00") {
		return "", fmt.Errorf("invalid commit identity for %s: expected a nonblank value without angle brackets, line breaks, or NUL", source)
	}
	return value, nil
}

func recordCodeReference(ctx context.Context, in invocation, repo *repository.Repository, metadata *storage.Metadata) error {
	ref, err := associatedCodeReference(ctx, repo)
	if errors.Is(err, code.ErrGitUnavailable) {
		_, err := fmt.Fprintln(in.stderr, "warning: git executable not available, committing without a code reference")
		return err
	}
	if err != nil || ref == nil {
		return err
	}
	metadata.CodeCommit = ref.Commit
	metadata.CodeBranch = ref.Branch
	metadata.CodeDirty = &ref.Dirty
	metadata.CodeRemotes = ref.Remotes
	metadata.CodeRoots = ref.Roots
	metadata.CodePath = ref.Path
	return nil
}

func associatedCodeReference(ctx context.Context, repo *repository.Repository) (*code.Reference, error) {
	path, _, err := repo.GetConfig(ctx, "code.path")
	if err != nil {
		return nil, err
	}
	source, err := code.Discover(ctx, repo.Root(), path)
	if err != nil || source == nil {
		return nil, err
	}
	ref, err := source.Reference(ctx)
	if err != nil {
		return nil, err
	}
	return &ref, nil
}
