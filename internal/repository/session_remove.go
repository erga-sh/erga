package repository

import (
	"context"
	"path/filepath"

	"github.com/erga-sh/erga/internal/lock"
)

// RemoveSession deletes local session files and all catalog links to the ID.
func (r *Repository) RemoveSession(ctx context.Context, id string) error {
	return r.removeSession(ctx, id, lock.ReplaceFile)
}

func (r *Repository) removeSession(ctx context.Context, id string, replace func(string, string) error) error {
	return r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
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
		_, err := publishSessionCatalog(ctx, dir, catalog, replace)
		return err
	})
}
