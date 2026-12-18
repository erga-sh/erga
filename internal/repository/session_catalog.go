package repository

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/task"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const sessionCatalogName = "catalog.json"

var (
	errSessionCatalog = errors.New("invalid local session catalog")
	sessionIDPattern  = regexp.MustCompile(`^s_[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
	agentIDPattern    = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	digestPattern     = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

type sessionIdentity struct {
	Agent string `json:"agent"`
	Key   string `json:"key"`
}

func (id sessionIdentity) valid() bool {
	return agentIDPattern.MatchString(id.Agent) && id.Key != "" && utf8.ValidString(id.Key)
}

type sessionRecord struct {
	sessionIdentity
	StartedAt string            `json:"started_at,omitempty"`
	Current   string            `json:"current"`
	Revisions map[string]string `json:"revisions"` // normalized digest to optional raw digest
}

type sessionCatalog struct {
	Receipt  *commitReceipt               `json:"receipt,omitempty"`
	Sessions map[string]*sessionRecord    `json:"sessions"`
	Pending  map[string]map[string]string `json:"pending"` // task id -> session id -> normalized digest
}

func (c sessionCatalog) valid() bool {
	identities := make(map[sessionIdentity]bool)
	for id, entry := range c.Sessions {
		if !sessionIDPattern.MatchString(id) || entry == nil || !entry.valid() || identities[entry.sessionIdentity] {
			return false
		}
		if _, ok := entry.Revisions[entry.Current]; !ok {
			return false
		}
		if entry.StartedAt != "" {
			if _, err := time.Parse(time.RFC3339, entry.StartedAt); err != nil {
				return false
			}
		}
		for rev, raw := range entry.Revisions {
			if !digestPattern.MatchString(rev) || raw != "" && !digestPattern.MatchString(raw) {
				return false
			}
		}
		identities[entry.sessionIdentity] = true
	}
	for taskID, links := range c.Pending {
		if !task.ValidID(taskID) {
			return false
		}
		for id, rev := range links {
			entry := c.Sessions[id]
			if entry == nil {
				return false
			}
			if _, ok := entry.Revisions[rev]; !ok {
				return false
			}
		}
	}
	return c.Receipt == nil || c.Receipt.valid(c)
}

func loadSessionCatalog(dir string) (sessionCatalog, error) {
	c := sessionCatalog{
		Sessions: make(map[string]*sessionRecord),
		Pending:  make(map[string]map[string]string),
	}
	if err := verifySessionPath(dir, true); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return c, nil
		}
		return c, err
	}
	path := filepath.Join(dir, sessionCatalogName)
	if err := verifySessionPath(path, false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return c, nil
		}
		return c, err
	}
	f, err := os.Open(path)
	if err != nil {
		return c, errSessionIO
	}
	defer func() { _ = f.Close() }()
	decoder := json.NewDecoder(f)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil {
		return c, errSessionCatalog
	}
	if err := decoder.Decode(new(any)); err != io.EOF || c.Sessions == nil || c.Pending == nil || !c.valid() {
		return c, errSessionCatalog
	}
	return c, nil
}

// publishSessionCatalog reports whether the catalog replacement succeeded,
// including when syncing the containing directory fails afterwards.
func publishSessionCatalog(ctx context.Context, dir string, catalog sessionCatalog, replace func(string, string) error) (bool, error) {
	return publishSessionCatalogWithSync(ctx, dir, catalog, replace, lock.SyncDir)
}

func publishSessionCatalogWithSync(ctx context.Context, dir string, catalog sessionCatalog, replace func(string, string) error, syncDir func(string) error) (bool, error) {
	f, err := tempSessionFile(dir)
	if err != nil {
		return false, err
	}
	defer discardSessionFile(f)
	if err := json.NewEncoder(f).Encode(catalog); err != nil {
		return false, errSessionIO
	}
	if err := finishSessionFile(f); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := replace(f.Name(), filepath.Join(dir, sessionCatalogName)); err != nil {
		return false, errSessionIO
	}
	if err := syncDir(dir); err != nil {
		return true, errSessionIO
	}
	return true, nil
}

// sweepSessions removes only storage-owned names left by interrupted
// publication, a superseded raw reference, or a published removal.
func sweepSessions(ctx context.Context, dir string, catalog sessionCatalog) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errSessionIO
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		path := filepath.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".tmp-"):
			if err := removeSessionPath(path, false); err != nil {
				return err
			}
		case sessionIDPattern.MatchString(name):
			record := catalog.Sessions[name]
			if record == nil {
				if err := removeSessionPath(path, true); err != nil {
					return err
				}
			} else if err := sweepSessionRevisions(ctx, path, record); err != nil {
				return err
			}
		}
	}
	return nil
}

func sweepSessionRevisions(ctx context.Context, dir string, record *sessionRecord) error {
	if err := verifySessionPath(dir, true); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	retainedRaw := make(map[string]bool)
	for _, raw := range record.Revisions {
		retainedRaw[raw] = true
	}
	for _, kind := range []string{"normalized", "raw"} {
		path := filepath.Join(dir, kind)
		if err := verifySessionPath(path, true); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return errSessionIO
		}
		for _, file := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := file.Name()
			retained := retainedRaw[name]
			if kind == "normalized" {
				rev, ok := strings.CutSuffix(name, ".jsonl")
				if !ok || !digestPattern.MatchString(rev) {
					continue
				}
				_, retained = record.Revisions[rev]
			} else if !digestPattern.MatchString(name) {
				continue
			}
			if !retained {
				if err := removeSessionPath(filepath.Join(path, name), false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func removeSessionPath(path string, tree bool) error {
	remove := os.Remove
	if tree {
		remove = os.RemoveAll
	}
	if err := remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errSessionIO
	}
	return nil
}
