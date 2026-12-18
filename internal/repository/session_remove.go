package repository

import (
	"context"
	"path/filepath"

	"github.com/erga-sh/erga/internal/lock"
)

// RemoveSession deletes local session files and all catalog links to the ID.
// It reports whether the catalog replacement succeeded even if a later sync fails.
func (r *Repository) RemoveSession(ctx context.Context, id string) (bool, error) {
	return r.removeSession(ctx, id, lock.ReplaceFile, lock.SyncDir)
}

func (r *Repository) removeSession(ctx context.Context, id string, replace func(string, string) error, syncDir func(string) error) (bool, error) {
	var removed bool
	// WithReadLock takes the exclusive lock and skips automatic receipt
	// recovery, so we can recover only after confirming the ID exists.
	err := r.store.WithReadLock(ctx, func() error {
		dir := filepath.Join(r.dir, "sessions")
		catalog, err := loadCommitCatalog(dir)
		if err != nil {
			return err
		}
		// An absent ID is a read. Leave any outstanding receipt alone.
		if catalog.Sessions[id] == nil {
			return ErrSessionNotFound
		}
		if err := r.recoverSessionCatalogReceipt(ctx, dir, &catalog); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Keep the catalog entry available for a retry until the directory
		// is gone. RemoveAll unlinks symlinks without following them.
		if err := removeSessionPath(filepath.Join(dir, id), true); err != nil {
			return err
		}

		if err := lock.SyncDir(dir); err != nil {
			return errSessionIO
		}

		delete(catalog.Sessions, id)
		for taskID, links := range catalog.Pending {
			if _, pending := links[id]; !pending {
				continue
			}
			delete(links, id)
			if len(links) == 0 {
				delete(catalog.Pending, taskID)
			}
		}
		removed, err = publishSessionCatalogWithSync(ctx, dir, catalog, replace, syncDir)
		return err
	})
	return removed, err
}
