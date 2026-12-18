package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/storage/gitstore"
)

var commitIDPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

type commitReceipt struct {
	Ref      storage.RefName   `json:"ref"`
	Old      storage.ID        `json:"old"`
	Intended storage.ID        `json:"intended"`
	Task     string            `json:"task"`
	Pending  map[string]string `json:"pending"`
}

func (r commitReceipt) valid(c sessionCatalog) bool {
	if gitstore.ValidateCommitRef(r.Ref) != nil || r.Task == "" || r.Pending == nil ||
		!commitIDPattern.MatchString(string(r.Intended)) ||
		(r.Old == "" && r.Ref == "HEAD") ||
		(r.Old != "" && !commitIDPattern.MatchString(string(r.Old))) {
		return false
	}
	for id, revision := range r.Pending {
		record := c.Sessions[id]
		if record == nil {
			return false
		}
		if _, ok := record.Revisions[revision]; !ok {
			return false
		}
	}
	return true
}

// ValidSessionID reports whether id is a full erga session id.
func ValidSessionID(id string) bool { return sessionIDPattern.MatchString(id) }

// Commit links the staged task's pending sessions and the explicit selections
// under the work tree's publication lock. The caller must validate the task
// and hold Repository.Locked across any staging and validation.
func (r *Repository) Commit(ctx context.Context, req storage.CommitRequest, explicit []string) (storage.Commit, error) {
	return r.commit(ctx, req, explicit, lock.ReplaceFile)
}

func (r *Repository) commit(ctx context.Context, req storage.CommitRequest, explicit []string, replace func(string, string) error) (storage.Commit, error) {
	if req.Metadata == nil {
		return storage.Commit{}, storage.ErrInvalidMetadata
	}
	dir := filepath.Join(r.dir, "sessions")
	metadata := *req.Metadata
	req.Metadata = &metadata
	var catalog sessionCatalog
	prepare := func() error {
		var err error
		catalog, err = loadCommitCatalog(dir)
		if err != nil {
			return err
		}
		return selectSessionAttribution(ctx, dir, catalog, &metadata, explicit)
	}
	publish := func(update gitstore.CommitRefUpdate, advance func() error) error {
		if err := prepareSessionStorage(dir); err != nil {
			return err
		}
		if err := sweepSessions(ctx, dir, catalog); err != nil {
			return err
		}
		// Selection and publication share the repository lock without an
		// intervening catalog write, so this is the selected pending set.
		pending := make(map[string]string)
		maps.Copy(pending, catalog.Pending[metadata.Task])
		catalog.Receipt = &commitReceipt{
			Ref: update.Ref, Old: update.Old, Intended: update.Intended,
			Task: metadata.Task, Pending: pending,
		}
		if _, err := publishSessionCatalog(ctx, dir, catalog, replace); err != nil {
			return fmt.Errorf("save commit receipt: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := advance(); err != nil {
			// Leave the receipt in place; the next writer checks the exact tip.
			return err
		}
		catalog.consumePending(metadata.Task, pending)
		catalog.Receipt = nil
		if _, err := publishSessionCatalog(context.WithoutCancel(ctx), dir, catalog, replace); err != nil {
			return fmt.Errorf("clear commit receipt: %w", err)
		}
		return nil
	}
	return r.workTree.CommitWithPublication(ctx, req, prepare, publish)
}

func selectSessionAttribution(ctx context.Context, dir string, catalog sessionCatalog, metadata *storage.Metadata, explicit []string) error {
	selected := make(map[string]string)
	maps.Copy(selected, catalog.Pending[metadata.Task])
	for _, id := range explicit {
		record := catalog.Sessions[id]
		if record == nil {
			return fmt.Errorf("%w: %q", ErrSessionNotFound, id)
		}
		if _, pending := selected[id]; !pending {
			selected[id] = record.Current
		}
	}

	agents := make(map[string]bool)
	for _, name := range metadata.Agents {
		agents[name] = true
	}
	models := make(map[string]bool)
	metadata.Sessions = slices.Sorted(maps.Keys(selected))
	for _, id := range metadata.Sessions {
		if err := ctx.Err(); err != nil {
			return err
		}
		revision := selected[id]
		ok, err := sessionRevisionExists(dir, id, revision, false)
		if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		if !ok {
			return fmt.Errorf("session %s: selected revision contents missing", id)
		}
		f, header, err := openSessionHeader(dir, id, revision, catalog.Sessions[id].Agent)
		if errors.Is(err, ErrSessionNotFound) {
			return fmt.Errorf("session %s: selected revision contents missing", id)
		}
		if err != nil {
			return fmt.Errorf("session %s: %w", id, err)
		}
		_ = f.Close()
		// Header attribution is vendor-reported and unverified.
		agent := header.Agent
		if storage.ValidateAgentName(header.AgentVersion) == nil {
			agent += "/" + header.AgentVersion
		}
		agents[agent] = true
		if storage.ValidateAgentName(header.Model) == nil {
			models[header.Model] = true
		}
	}
	metadata.Agents = slices.Sorted(maps.Keys(agents))
	metadata.Models = slices.Sorted(maps.Keys(models))
	return nil
}

func (c sessionCatalog) consumePending(task string, selected map[string]string) {
	links := c.Pending[task]
	for id, revision := range selected {
		if links[id] == revision {
			delete(links, id)
		}
	}
	if len(links) == 0 {
		delete(c.Pending, task)
	}
}

// Older repositories may have only an empty, unprotected sessions directory.
// A catalog, when present, always goes through the protected loader.
func loadCommitCatalog(dir string) (sessionCatalog, error) {
	if _, err := os.Lstat(filepath.Join(dir, sessionCatalogName)); errors.Is(err, fs.ErrNotExist) {
		return sessionCatalog{Sessions: make(map[string]*sessionRecord), Pending: make(map[string]map[string]string)}, nil
	}
	return loadSessionCatalog(dir)
}

// recoverCommitReceipt runs inside the store write lock, before any mutation.
func (r *Repository) recoverCommitReceipt(ctx context.Context) error {
	dir := filepath.Join(r.dir, "sessions")
	catalog, err := loadCommitCatalog(dir)
	if err != nil {
		return err
	}
	return r.recoverSessionCatalogReceipt(ctx, dir, &catalog)
}

// recoverSessionCatalogReceipt persists recovery and updates the caller's
// catalog. The caller must hold the repository lock.
func (r *Repository) recoverSessionCatalogReceipt(ctx context.Context, dir string, catalog *sessionCatalog) error {
	receipt := catalog.Receipt
	if receipt == nil {
		return nil
	}
	tip, err := r.store.CommitRefTip(ctx, receipt.Ref)
	if err != nil {
		return fmt.Errorf("recover commit receipt for %s (old %q, intended %q): %w", receipt.Ref, receipt.Old, receipt.Intended, err)
	}
	switch tip {
	case receipt.Intended:
		if err := r.store.SyncCommitRef(receipt.Ref); err != nil {
			return err
		}
		catalog.consumePending(receipt.Task, receipt.Pending)
	case receipt.Old:
	default:
		return fmt.Errorf("inconsistent commit receipt for %s: old %q, intended %q, observed %q; repair the receipt before writing",
			receipt.Ref, receipt.Old, receipt.Intended, tip)
	}
	catalog.Receipt = nil
	_, err = publishSessionCatalog(ctx, dir, *catalog, lock.ReplaceFile)
	return err
}
