package repository

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/erga-sh/erga/internal/session"
)

// ErrSessionNotFound identifies an id or revision absent from the local catalog.
var ErrSessionNotFound = errors.New("session or revision not found in the local catalog")

// SessionInfo is the local catalog entry and status for a selected revision.
type SessionInfo struct {
	ID, Revision, Agent, StartedAt string
	Available, RawRetained         bool
	Header                         *session.Header // populated only by ReadSession when available
}

// withSessionCatalog holds the repository lock even for reads so that a
// revision cannot be removed while it is being opened or read.
func (r *Repository) withSessionCatalog(ctx context.Context, fn func(context.Context, string, sessionCatalog) error) error {
	return r.withSessionStorage(ctx, func(dir string) error {
		catalog, err := loadSessionCatalog(dir)
		if err != nil {
			return err
		}
		return fn(ctx, dir, catalog)
	})
}

func (r *Repository) withSessionStorage(ctx context.Context, fn func(string) error) error {
	return r.store.WithWriteLock(ctx, func() error {
		return fn(filepath.Join(r.dir, "sessions"))
	})
}

// ListSessions reports current revisions with newest known start times first.
// Catalog entries are included even when their transcript file is missing.
func (r *Repository) ListSessions(ctx context.Context) ([]SessionInfo, error) {
	infos := []SessionInfo{}
	err := r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
		for id, entry := range catalog.Sessions {
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := entry.info(dir, id, entry.Current)
			if err != nil {
				return err
			}
			infos = append(infos, info)
		}
		sort.Slice(infos, func(i, j int) bool {
			a, _ := time.Parse(time.RFC3339, infos[i].StartedAt)
			b, _ := time.Parse(time.RFC3339, infos[j].StartedAt)
			if (infos[i].StartedAt == "") != (infos[j].StartedAt == "") {
				return infos[i].StartedAt != ""
			}
			if a.Equal(b) {
				return infos[i].ID < infos[j].ID
			}
			return a.After(b)
		})
		return nil
	})
	return infos, err
}

// ReadSession calls read with the selected revision, or the current revision
// when revision is empty. Missing contents yield a nil decoder and metadata
// only. The decoder is positioned at the first event and valid only during read.
// The callback runs under the repository lock and must not reenter it.
func (r *Repository) ReadSession(ctx context.Context, id, revision string, read func(SessionInfo, *session.Decoder) error) error {
	return r.withSessionCatalog(ctx, func(_ context.Context, dir string, catalog sessionCatalog) error {
		entry := catalog.Sessions[id]
		if entry == nil {
			return ErrSessionNotFound
		}
		if revision == "" {
			revision = entry.Current
		}
		info, err := entry.info(dir, id, revision)
		if err != nil {
			return err
		}
		if !info.Available {
			return read(info, nil)
		}
		f, err := os.Open(sessionRevisionPath(dir, id, revision, false))
		if err != nil {
			return errSessionIO
		}
		defer func() { _ = f.Close() }()
		decoder := session.NewDecoder(f)
		header, err := decoder.ReadHeader()
		if err != nil {
			return err
		}
		if header.ID != id || header.Agent != entry.Agent {
			return errSessionIdentity
		}
		info.Header = &header
		info.StartedAt = header.StartedAt
		return read(info, decoder)
	})
}

// PendingSessions returns the exact revisions queued for taskID, sorted by id.
func (r *Repository) PendingSessions(ctx context.Context, taskID string) ([]SessionInfo, error) {
	infos := []SessionInfo{}
	err := r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
		for id, revision := range catalog.Pending[taskID] {
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := catalog.Sessions[id].info(dir, id, revision)
			if err != nil {
				return err
			}
			infos = append(infos, info)
		}
		sort.Slice(infos, func(i, j int) bool { return infos[i].ID < infos[j].ID })
		return nil
	})
	return infos, err
}

// ConsumePendingSessions clears matching links for a successful publication.
// Callers coordinating a commit are responsible for its ref and durable receipt.
func (r *Repository) ConsumePendingSessions(ctx context.Context, taskID string, published map[string]string) error {
	return r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
		if err := sweepSessions(ctx, dir, catalog); err != nil {
			return err
		}
		links := catalog.Pending[taskID]
		changed := false
		for id, revision := range published {
			if actual, ok := links[id]; ok && actual == revision {
				delete(links, id)
				changed = true
			}
		}
		if !changed {
			return nil
		}
		if len(links) == 0 {
			delete(catalog.Pending, taskID)
		}
		_, err := publishSessionCatalog(ctx, dir, catalog, replaceSessionFile)
		return err
	})
}

// RemoveSession removes the catalog entry, all its pending links, and local
// files. Catalog replacement precedes file cleanup so an interruption cannot
// leave an authoritative record pointing to partially removed contents.
func (r *Repository) RemoveSession(ctx context.Context, id string) error {
	return r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
		if err := sweepSessions(ctx, dir, catalog); err != nil {
			return err
		}
		if catalog.Sessions[id] == nil {
			return ErrSessionNotFound
		}
		delete(catalog.Sessions, id)
		for taskID, links := range catalog.Pending {
			delete(links, id)
			if len(links) == 0 {
				delete(catalog.Pending, taskID)
			}
		}
		published, err := publishSessionCatalog(ctx, dir, catalog, replaceSessionFile)
		if !published || err != nil {
			return err
		}
		if err := removeSessionPath(filepath.Join(dir, id), true); err != nil {
			return err
		}
		if err := syncSessionDir(dir); err != nil {
			return errSessionIO
		}
		return nil
	})
}

func (e *sessionRecord) info(dir, id, revision string) (SessionInfo, error) {
	raw, ok := e.Revisions[revision]
	if !ok {
		return SessionInfo{}, ErrSessionNotFound
	}
	info := SessionInfo{ID: id, Revision: revision, Agent: e.Agent}
	if revision == e.Current {
		info.StartedAt = e.StartedAt
	}
	var err error
	info.Available, err = sessionRevisionExists(dir, id, revision, false)
	if err != nil {
		return SessionInfo{}, err
	}
	if raw != "" {
		info.RawRetained, err = sessionRevisionExists(dir, id, raw, true)
	}
	return info, err
}

func sessionRevisionPath(dir, id, digest string, raw bool) string {
	if raw {
		return filepath.Join(dir, id, "raw", digest)
	}
	return filepath.Join(dir, id, "normalized", digest+".jsonl")
}

func sessionRevisionExists(dir, id, digest string, raw bool) (bool, error) {
	path := sessionRevisionPath(dir, id, digest, raw)
	parent := filepath.Dir(path)
	for _, name := range []string{filepath.Dir(parent), parent} {
		if err := verifySessionPath(name, true); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
	}
	err := verifySessionPath(path, false)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
