package gitstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
)

// The functions in this file exist for the storage prototype (ADR-0003,
// item 5): they show that go-git can move erga history between stores. The
// transport interface is designed in M5; until then nothing outside tests
// uses them.

// Push sends refs to the repository at url. Each refspec has the form
// "src:dst", for example "refs/heads/main:refs/heads/main".
func (r *Repo) Push(ctx context.Context, url string, refspecs ...string) error {
	specs, err := toRefSpecs(refspecs)
	if err != nil {
		return err
	}
	err = anonymousRemote(r, url).PushContext(ctx, &git.PushOptions{RemoteName: anonymous, RefSpecs: specs})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("push to %s: %w", url, err)
	}
	return nil
}

// Fetch downloads refs from the repository at url into this store, under
// the destinations named by the refspecs.
func (r *Repo) Fetch(ctx context.Context, url string, refspecs ...string) error {
	specs, err := toRefSpecs(refspecs)
	if err != nil {
		return err
	}
	return r.withLock(ctx, func() error {
		err := anonymousRemote(r, url).FetchContext(ctx, &git.FetchOptions{RemoteName: anonymous, RefSpecs: specs})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return fmt.Errorf("fetch from %s: %w", url, err)
		}
		return nil
	})
}

// Clone creates a repository in dir, the erga directory, with the history
// of the repository at url, and an empty default work tree.
func Clone(ctx context.Context, url, dir string) (*Repo, error) {
	storePath := filepath.Join(dir, storeDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("clone: %w", err)
	}
	if err := os.Mkdir(storePath, 0o755); err != nil {
		return nil, fmt.Errorf("clone: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, workDir), 0o755); err != nil {
		return nil, fmt.Errorf("clone: %w", err)
	}
	if _, err := git.CloneContext(ctx, newStorage(storePath), nil, &git.CloneOptions{URL: url}); err != nil {
		return nil, fmt.Errorf("clone %s: %w", url, err)
	}
	// the clone exists: cancelling now must not report a failure
	return Open(context.WithoutCancel(ctx), dir)
}

// anonymous names a remote that exists only for one operation.
const anonymous = "anonymous"

// anonymousRemote returns a remote for url that is not saved in the store's
// configuration.
func anonymousRemote(r *Repo, url string) *git.Remote {
	return git.NewRemote(r.fs, &config.RemoteConfig{Name: anonymous, URLs: []string{url}})
}

func toRefSpecs(specs []string) ([]config.RefSpec, error) {
	out := make([]config.RefSpec, 0, len(specs))
	for _, s := range specs {
		rs := config.RefSpec(s)
		if err := rs.Validate(); err != nil {
			return nil, fmt.Errorf("invalid refspec %q: %w", s, err)
		}
		out = append(out, rs)
	}
	return out, nil
}
