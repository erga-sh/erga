package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/go-git/go-git/v5/plumbing/object"
)

// History implements storage.Store.
func (r *Repo) History(ctx context.Context, start storage.ID, limit int) ([]storage.Commit, error) {
	if limit == 0 {
		return nil, nil
	}
	current, err := r.readCommit(ctx, start)
	if err != nil {
		return nil, err
	}
	walk := object.NewCommitIterCTime(current, nil, nil)
	defer walk.Close()

	var commits []storage.Commit
	for limit < 0 || len(commits) < limit {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next, err := walk.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("walk history from %s: %w", start, err)
		}
		commit, err := fromCommit(next)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit)
	}
	return commits, nil
}
