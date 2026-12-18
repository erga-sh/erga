package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/session"
)

const maxRecord = 4 << 20

type envelope struct {
	Type string         `json:"type"`
	CWD  jsontext.Value `json:"cwd"`
}

type record struct {
	Envelope       envelope       `json:"-"`
	Subtype        string         `json:"subtype"`
	SessionID      jsontext.Value `json:"sessionId"`
	Version        string         `json:"version"`
	UUID           string         `json:"uuid"`
	Parent         jsontext.Value `json:"parentUuid"`
	Sidechain      *bool          `json:"isSidechain"`
	Meta           bool           `json:"isMeta"`
	CompactSummary bool           `json:"isCompactSummary"`
	APIError       bool           `json:"isApiErrorMessage"`
	Timestamp      jsontext.Value `json:"timestamp"`
	Message        jsontext.Value `json:"message"`
}

type parser struct {
	ref         agent.SessionRef
	encoder     *session.Encoder
	id          string
	start       time.Time
	hasOrigin   bool
	elsewhere   string
	hasEnvelope bool
	hasMessage  bool
	seq         int64
	calls       map[string]string
	usage       map[string]*usage
	model       string
	mixedModels bool
}

// Capture validates the bounded source and writes a normalized session.
func (Adapter) Capture(ctx context.Context, ref agent.SessionRef, id string, source io.Reader, normalized io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ref == (agent.SessionRef{}) {
		return agent.ErrNotSupported
	}
	store, err := sessionStore()
	if err != nil {
		return err
	}
	if store == "" || !filepath.IsAbs(ref.Project) || !uuid.MatchString(ref.VendorID) ||
		!samePath(ref.Source, filepath.Join(store, projectFolder(ref.Project), ref.VendorID+".jsonl")) ||
		ref.Key != reference(store, ref.Project, ref.Source, ref.VendorID).Key {
		return errOrigin
	}
	p := parser{ref: ref, id: id, encoder: session.NewEncoder(normalized)}
	replay, ok := source.(io.ReaderAt)
	if !ok {
		return p.read(ctx, source)
	}
	// A model is attributable only when all visible responses agree. Scan the
	// same snapshot without buffering its contents or retaining raw twice.
	first := sha256.New()
	metadata := parser{ref: ref}
	if err := metadata.read(ctx, io.TeeReader(io.NewSectionReader(replay, 0, math.MaxInt64), first)); err != nil {
		return err
	}
	if !metadata.mixedModels {
		p.model = metadata.model
	}
	p.usage = metadata.usage
	second := sha256.New()
	if err := p.read(ctx, io.TeeReader(source, second)); err != nil {
		return err
	}
	if !bytes.Equal(first.Sum(nil), second.Sum(nil)) {
		return errSource
	}
	return nil
}

func (p *parser) read(ctx context.Context, source io.Reader) error {
	reader := bufio.NewReaderSize(source, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readRecord(reader)
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		var e envelope
		if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil || e.Type == "" {
			return errRecord
		}
		primary := e.Type == "user" || e.Type == "assistant" || e.Type == "system" || e.Type == "attachment"
		if err := p.checkOrigin(e); err != nil {
			// A run that started elsewhere stays rejected, but a valid
			// opening record still orders it by its start.
			var r record
			if p.elsewhere != "" && primary && json.Unmarshal(line, &r) == nil {
				r.Envelope = e
				if _, err := p.validate(r); err != nil {
					p.start = time.Time{}
				}
			}
			return err
		}
		if primary {
			var r record
			if json.Unmarshal(line, &r) != nil {
				return errRecord
			}
			r.Envelope = e
			if err := p.accept(r); err != nil {
				return err
			}
		}
	}
	if !p.hasOrigin {
		return errOrigin
	}
	if !p.hasMessage {
		return errFormat
	}
	return ctx.Err()
}

// Keep a single record, including the LF framing, within the profile limit.
func readRecord(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(line)+len(chunk) > maxRecord {
			return nil, errSize
		}
		switch {
		case err == nil:
			if len(line) == 0 {
				return bytes.Trim(chunk, " \t\r\n"), nil
			}
			return bytes.Trim(append(line, chunk...), " \t\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			line = append(line, chunk...)
		case errors.Is(err, io.EOF):
			if len(line)+len(chunk) != 0 {
				return nil, errRecord
			}
			return nil, io.EOF
		default:
			return nil, errSource
		}
	}
}

func (p *parser) checkOrigin(e envelope) error {
	if e.Type == "relocated" {
		return errOrigin
	}
	if len(e.CWD) == 0 {
		return nil
	}
	var cwd string
	if json.Unmarshal(e.CWD, &cwd) != nil || !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd {
		return errOrigin
	}
	if !p.hasOrigin && !samePath(p.ref.Project, cwd) {
		// The run did not start at the project root. Sessions decides whether
		// it is another directory whose key collides with the project's.
		p.elsewhere = cwd
		return errOrigin
	}
	if !inProject(p.ref.Project, cwd) {
		return errOrigin
	}
	p.hasOrigin = true
	return nil
}

func (p *parser) accept(r record) error {
	opening, err := p.validate(r)
	if err != nil {
		return err
	}
	if opening && p.encoder != nil {
		if err := p.encoder.WriteHeader(session.Header{
			ID: p.id, Agent: name, VendorFormat: vendorFormat, Project: p.ref.Project,
			AgentVersion: release, Model: p.model, VendorSessionID: p.ref.VendorID, StartedAt: utc(p.start),
		}); err != nil {
			return err
		}
	}
	if kind := r.Envelope.Type; kind != "user" && kind != "assistant" {
		return nil
	}
	p.hasMessage = true
	return p.message(r, utc(recordTime(r.Timestamp)))
}

// validate checks a primary record's identity and chain fields. For the
// opening record it records the start and reports opening.
func (p *parser) validate(r record) (opening bool, err error) {
	var sessionID string
	if len(r.Envelope.CWD) == 0 || json.Unmarshal(r.SessionID, &sessionID) != nil || sessionID != p.ref.VendorID {
		return false, errOrigin
	}
	kind := r.Envelope.Type
	// Compaction can replace the prefix needed to establish the project.
	if r.CompactSummary || kind == "system" && r.Subtype == "compact_boundary" {
		return false, errOrigin
	}
	if r.Version != release {
		return false, errFormat
	}
	if r.Sidechain == nil || *r.Sidechain || !uuid.MatchString(r.UUID) || len(r.Parent) == 0 {
		return false, errRecord
	}
	var parent string
	if !bytes.Equal(r.Parent, []byte("null")) && (json.Unmarshal(r.Parent, &parent) != nil || !uuid.MatchString(parent) || parent == r.UUID) {
		return false, errRecord
	}
	if p.hasEnvelope {
		return false, nil
	}
	if parent != "" || kind == "assistant" {
		return false, errOrigin
	}
	p.hasEnvelope = true
	p.start = recordTime(r.Timestamp)
	// Without an opening timestamp the run cannot be ordered by its start,
	// so --latest could otherwise pass over it to an older run.
	if p.start.IsZero() || !p.ref.StartedAt.IsZero() && !p.start.Equal(p.ref.StartedAt) {
		return false, errOrigin
	}
	return true, nil
}

func recordTime(raw jsontext.Value) time.Time {
	var timestamp string
	if json.Unmarshal(raw, &timestamp) != nil {
		return time.Time{}
	}
	at, _ := time.Parse(time.RFC3339Nano, timestamp)
	return at
}

func inProject(project, cwd string) bool {
	for path := filepath.Clean(cwd); ; path = filepath.Dir(path) {
		rel, err := filepath.Rel(project, path)
		if err != nil || !filepath.IsLocal(rel) {
			return false
		}
		physical, err := filepath.EvalSymlinks(path)
		if err == nil {
			rel, err = filepath.Rel(project, physical)
			return err == nil && filepath.IsLocal(rel)
		}
		if !errors.Is(err, os.ErrNotExist) || samePath(project, path) {
			return false
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return false
		}
		// Missing leaf directories are possible in older runs. Check their
		// nearest existing ancestor before accepting the lexical containment.
	}
}

func utc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}
