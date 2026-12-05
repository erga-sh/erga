package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/erga-sh/erga/internal/lock"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/session"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

const maxSessionBytes = 512 << 20

var (
	errSessionIdentity = errors.New("invalid session identity")
	errSessionTask     = errors.New("could not read the current task for session capture")
	errSessionCapture  = errors.New("could not capture the session transcript")
	errSessionSize     = errors.New("session output exceeds 512 MiB")
)

// CaptureSessionFunc reads one validated source snapshot and writes normalized
// JSON Lines using id. raw is nil unless explicitly requested. The callback
// owns source validation and any stricter mode-specific limits. It runs under
// the repository lock, must not reenter it, and must finish all I/O before returning.
type CaptureSessionFunc func(ctx context.Context, id string, normalized, raw io.Writer) error

// CapturedSession identifies the saved revision without exposing transcript data.
type CapturedSession struct {
	ID, Revision string
	Changed      bool
}

// CaptureSession stores one revision and, if changed, links it to the current
// task. Only the catalog replacement publishes the capture.
func (r *Repository) CaptureSession(ctx context.Context, agent, key string, keepRaw bool, capture CaptureSessionFunc) (CapturedSession, error) {
	return r.captureSession(ctx, sessionIdentity{Agent: agent, Key: key}, keepRaw, capture, lock.ReplaceFile)
}

func (r *Repository) captureSession(ctx context.Context, identity sessionIdentity, keepRaw bool, capture CaptureSessionFunc, replace func(string, string) error) (result CapturedSession, err error) {
	if !identity.valid() || capture == nil {
		return result, errSessionIdentity
	}
	err = r.withSessionWrite(ctx, func(dir string) error {
		taskID, err := r.captureTask(ctx)
		if err != nil {
			return err
		}
		if err := prepareSessionStorage(dir); err != nil {
			return err
		}
		catalog, err := loadSessionCatalog(dir)
		if err != nil {
			return err
		}
		if err := sweepSessions(ctx, dir, catalog); err != nil {
			return err
		}
		id, entry, err := catalog.identify(ctx, identity)
		if err != nil {
			return err
		}

		draft := sessionDraft{dir: dir, replace: replace}
		defer draft.discard()
		normalized, err := draft.output(ctx)
		if err != nil {
			return err
		}
		var raw *sessionOutput
		var rawWriter io.Writer
		if keepRaw {
			raw, err = draft.output(ctx)
			if err != nil {
				return err
			}
			rawWriter = raw
		}
		captureErr := capture(ctx, id, normalized, rawWriter)
		if err := ctx.Err(); err != nil {
			return err
		}
		if normalized.err != nil {
			return normalized.err
		}
		if raw != nil && raw.err != nil {
			return raw.err
		}
		if captureErr != nil {
			// Adapter and source errors may contain private vendor input.
			return errSessionCapture
		}
		header, err := validateSessionOutput(ctx, normalized.file, id, identity.Agent)
		if err != nil {
			return err
		}

		revision := normalized.digest()
		changed := entry.Current != revision
		normalizedPath := sessionRevisionPath(dir, id, revision, false)
		repaired, err := draft.install(normalized, normalizedPath)
		if err != nil {
			return err
		}

		rawDigest := entry.Revisions[revision]
		if raw != nil {
			rawDigest = raw.digest()
			if _, err := draft.install(raw, sessionRevisionPath(dir, id, rawDigest, true)); err != nil {
				return err
			}
		}

		if changed || rawDigest != entry.Revisions[revision] {
			entry.Revisions[revision] = rawDigest
			entry.Current = revision
			entry.StartedAt = header.StartedAt
			catalog.Sessions[id] = entry
			if changed {
				if catalog.Pending[taskID] == nil {
					catalog.Pending[taskID] = make(map[string]string)
				}
				catalog.Pending[taskID][id] = revision
			}
			draft.published, err = publishSessionCatalog(ctx, dir, catalog, replace)
			if err != nil {
				return err
			}
		} else {
			// An unchanged capture may repair a missing cataloged file.
			if err := ctx.Err(); err != nil && !repaired {
				return err
			}
			draft.published = true
		}
		result = CapturedSession{ID: id, Revision: revision, Changed: changed}
		return nil
	})
	return result, err
}

func (r *Repository) captureTask(ctx context.Context) (string, error) {
	head, err := r.workTree.Head(ctx)
	if err != nil {
		return "", errSessionTask
	}
	state := storage.State{Kind: storage.WorkTreeState}
	if head.Commit != "" {
		state = storage.State{Kind: storage.CommitState, Commit: head.Commit}
	}
	data, err := r.workTree.ReadFile(ctx, state, "task.json")
	if err != nil {
		return "", errSessionTask
	}
	current, err := task.Parse(data)
	if err != nil {
		return "", errSessionTask
	}
	return current.ID, nil
}

func (c sessionCatalog) identify(ctx context.Context, identity sessionIdentity) (string, *sessionRecord, error) {
	for id, entry := range c.Sessions {
		if entry.sessionIdentity == identity {
			return id, entry, nil
		}
	}
	for ctx.Err() == nil {
		generated, err := task.NewID()
		if err != nil {
			return "", nil, errSessionCapture
		}
		// task and session ids use the same ULID format with distinct prefixes.
		id := "s_" + generated[len("t_"):]
		if c.Sessions[id] == nil {
			return id, &sessionRecord{sessionIdentity: identity, Revisions: make(map[string]string)}, nil
		}
	}
	return "", nil, ctx.Err()
}

type sessionDraft struct {
	dir       string
	replace   func(string, string) error
	files     []*os.File
	installed []string
	dirs      []string
	published bool
}

func (d *sessionDraft) discard() {
	for _, file := range d.files {
		discardSessionFile(file)
	}
	if !d.published {
		for _, path := range d.installed {
			_ = os.Remove(path)
		}
		for i := len(d.dirs) - 1; i >= 0; i-- {
			_ = os.Remove(d.dirs[i])
		}
	}
}

func (d *sessionDraft) output(ctx context.Context) (*sessionOutput, error) {
	f, err := tempSessionFile(d.dir)
	if err != nil {
		return nil, err
	}
	d.files = append(d.files, f)
	sum := sha256.New()
	return &sessionOutput{ctx: ctx, file: f, hash: sum, writer: io.MultiWriter(f, sum)}, nil
}

func (d *sessionDraft) install(output *sessionOutput, path string) (bool, error) {
	if err := output.ctx.Err(); err != nil {
		return false, err
	}
	dir := filepath.Dir(path)
	for _, ancestor := range []string{filepath.Dir(dir), dir} {
		if err := verifySessionPath(ancestor, true); errors.Is(err, fs.ErrNotExist) {
			if err := ensureSessionDir(ancestor); err != nil {
				return false, err
			}
			d.dirs = append(d.dirs, ancestor)
		} else if err != nil {
			return false, err
		}
	}
	if err := verifySessionPath(path, false); !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := finishSessionFile(output.file); err != nil {
		return false, err
	}
	if err := output.ctx.Err(); err != nil {
		return false, err
	}
	if err := d.replace(output.file.Name(), path); err != nil {
		return false, errSessionIO
	}
	d.installed = append(d.installed, path)
	if err := lock.SyncDir(dir); err != nil {
		return false, errSessionIO
	}
	return true, nil
}

type sessionOutput struct {
	ctx    context.Context
	file   *os.File
	hash   hash.Hash
	writer io.Writer
	size   int
	err    error
}

func (o *sessionOutput) digest() string { return hex.EncodeToString(o.hash.Sum(nil)) }

func (o *sessionOutput) Write(p []byte) (int, error) {
	if o.err != nil {
		return 0, o.err
	}
	if err := o.ctx.Err(); err != nil {
		o.err = err
		return 0, err
	}
	if len(p) > maxSessionBytes-o.size {
		o.err = errSessionSize
		return 0, o.err
	}
	n, err := o.writer.Write(p)
	o.size += n
	if err != nil {
		o.err = errSessionIO
	}
	return n, o.err
}

func validateSessionOutput(ctx context.Context, f *os.File, id, agent string) (session.Header, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return session.Header{}, errSessionIO
	}
	decoder := session.NewDecoder(f)
	header, err := decoder.ReadHeader()
	if err != nil {
		return session.Header{}, err
	}
	if header.ID != id || header.Agent != agent {
		return session.Header{}, errSessionIdentity
	}
	for ctx.Err() == nil {
		_, err := decoder.ReadEvent()
		if errors.Is(err, io.EOF) {
			return header, nil
		}
		if err != nil {
			return session.Header{}, err
		}
	}
	return session.Header{}, ctx.Err()
}
