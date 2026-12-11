package repository

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/session"
)

// ErrSessionNotFound identifies an id or revision absent from the local catalog.
var ErrSessionNotFound = errors.New("session or revision not found in the local catalog")

// SessionInfo is the local catalog entry and status for a selected revision.
type SessionInfo struct {
	ID, Revision, Agent, StartedAt string
	Available, RawRetained         bool
	Header                         *session.Header // populated only by OpenSession and ReadSession when available
}

// withSessionCatalog holds the repository lock even for reads so that a
// revision cannot be removed while it is being opened or read.
func (r *Repository) withSessionCatalog(ctx context.Context, fn func(context.Context, string, sessionCatalog) error) error {
	return r.store.WithReadLock(ctx, func() error {
		dir := filepath.Join(r.dir, "sessions")
		catalog, err := loadSessionCatalog(dir)
		if err != nil {
			return err
		}
		return fn(ctx, dir, catalog)
	})
}

func (r *Repository) withSessionWrite(ctx context.Context, fn func(string) error) error {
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

// CurrentSessionAvailability checks the current normalized path for each
// requested id. Uncatalogued ids and missing normalized files are unavailable.
func (r *Repository) CurrentSessionAvailability(ctx context.Context, ids []string) (map[string]bool, error) {
	available := make(map[string]bool)
	if len(ids) == 0 {
		return available, nil
	}
	err := r.withSessionCatalog(ctx, func(ctx context.Context, dir string, catalog sessionCatalog) error {
		for _, id := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, checked := available[id]; checked {
				continue
			}
			entry := catalog.Sessions[id]
			if entry == nil {
				available[id] = false
				continue
			}
			exists, err := sessionRevisionExists(dir, id, entry.Current, false)
			if err != nil {
				return err
			}
			available[id] = exists
		}
		return nil
	})
	return available, err
}

// ReadSession calls read with the selected revision, or the current revision
// when revision is empty. Missing contents yield a nil decoder and metadata
// only. The decoder is positioned at the first event and valid only during read.
// The callback runs after the repository lock is released; see OpenSession.
func (r *Repository) ReadSession(ctx context.Context, id, revision string, read func(SessionInfo, *session.Decoder) error) error {
	info, f, err := r.OpenSession(ctx, id, revision)
	if err != nil {
		return err
	}
	if f == nil {
		return read(info, nil)
	}
	defer func() { _ = f.Close() }()
	decoder := session.NewDecoder(f)
	if _, err := decoder.ReadHeader(); err != nil {
		return err
	}
	return read(info, decoder)
}

// OpenSession resolves the selected revision, or the current revision when
// revision is empty, under the repository lock and opens its normalized file.
// Missing contents yield a nil file and metadata only. Otherwise the header is
// verified and the file is positioned at its start; the caller closes it.
// Revisions are replaced atomically, so the open file remains a consistent
// snapshot after the lock is released and can be read without holding it.
func (r *Repository) OpenSession(ctx context.Context, id, revision string) (SessionInfo, *os.File, error) {
	var info SessionInfo
	var file *os.File
	err := r.withSessionCatalog(ctx, func(_ context.Context, dir string, catalog sessionCatalog) error {
		entry := catalog.Sessions[id]
		if entry == nil {
			return ErrSessionNotFound
		}
		if revision == "" {
			revision = entry.Current
		}
		var err error
		info, err = entry.info(dir, id, revision)
		if err != nil || !info.Available {
			return err
		}
		f, header, err := openSessionHeader(dir, id, revision, entry.Agent)
		if err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return errSessionIO
		}
		info.Header = &header
		info.StartedAt = header.StartedAt
		file = f
		return nil
	})
	if err != nil {
		if file != nil {
			_ = file.Close()
		}
		return SessionInfo{}, nil, err
	}
	return info, file, nil
}

// openSessionHeader reads only structured metadata. Callers must verify the
// protected revision path first and close the file on success.
func openSessionHeader(dir, id, revision, agent string) (*os.File, session.Header, error) {
	f, err := os.Open(sessionRevisionPath(dir, id, revision, false))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, session.Header{}, ErrSessionNotFound
		}
		return nil, session.Header{}, errSessionIO
	}
	decoder := session.NewDecoder(f)
	header, err := decoder.ReadHeader()
	if err == nil && (header.ID != id || header.Agent != agent) {
		err = errSessionIdentity
	}
	if err != nil {
		_ = f.Close()
		return nil, session.Header{}, err
	}
	return f, header, nil
}

// PendingSessions returns the exact revisions queued for taskID, sorted by id.
func (r *Repository) PendingSessions(ctx context.Context, taskID string) ([]SessionInfo, error) {
	return r.pendingSessions(ctx, func(context.Context) (string, error) { return taskID, nil })
}

// CurrentPendingSessions uses HEAD's task, or the work tree task before the
// first commit, just like capture.
func (r *Repository) CurrentPendingSessions(ctx context.Context) ([]SessionInfo, error) {
	return r.pendingSessions(ctx, r.captureTask)
}

func (r *Repository) pendingSessions(ctx context.Context, task func(context.Context) (string, error)) ([]SessionInfo, error) {
	infos := []SessionInfo{}
	err := r.store.WithReadLock(ctx, func() error {
		taskID, err := task(ctx)
		if errors.Is(err, errSessionTask) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		dir := filepath.Join(r.dir, "sessions")
		catalog, err := loadCommitCatalog(dir)
		if err != nil {
			return err
		}
		// Publication consumes the matching links even if cleanup has not run.
		if receipt := catalog.Receipt; receipt != nil {
			tip, err := r.store.CommitRefTip(ctx, receipt.Ref)
			if err != nil {
				return err
			}
			if tip == receipt.Intended {
				catalog.consumePending(receipt.Task, receipt.Pending)
			}
		}
		for id, revision := range catalog.Pending[taskID] {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := catalog.Sessions[id]
			available, err := sessionRevisionExists(dir, id, revision, false)
			if err != nil {
				return err
			}
			infos = append(infos, SessionInfo{ID: id, Revision: revision, Agent: entry.Agent, Available: available})
		}
		sort.Slice(infos, func(i, j int) bool { return infos[i].ID < infos[j].ID })
		return nil
	})
	return infos, err
}

// RemoveSession removes the catalog entry, all its pending links, and local
// files. Catalog replacement precedes file cleanup so an interruption cannot
// leave an authoritative record pointing to partially removed contents.
func (r *Repository) RemoveSession(ctx context.Context, id string) error {
	return r.withSessionWrite(ctx, func(dir string) error {
		catalog, err := loadSessionCatalog(dir)
		if err != nil {
			return err
		}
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
		published, err := publishSessionCatalog(ctx, dir, catalog, lock.ReplaceFile)
		if !published || err != nil {
			return err
		}
		if err := removeSessionPath(filepath.Join(dir, id), true); err != nil {
			return err
		}
		if err := lock.SyncDir(dir); err != nil {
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
