package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/session"
)

const (
	format    = "codex-rollout-jsonl/1"
	maxRecord = 4 << 20
)

type envelope struct {
	Timestamp string         `json:"timestamp"`
	Type      string         `json:"type"`
	Payload   jsontext.Value `json:"payload"`
	Ordinal   *uint64        `json:"ordinal"`
}

type metadataIdentity struct {
	ID      string `json:"id"`
	CWD     string `json:"cwd"`
	Started string `json:"timestamp"`
}

type metadata struct {
	metadataIdentity
	SessionID    string         `json:"session_id"`
	Source       jsontext.Value `json:"source"`
	Version      string         `json:"cli_version"`
	Mode         string         `json:"history_mode"`
	ForkedFrom   jsontext.Value `json:"forked_from_id"`
	HistoryBase  jsontext.Value `json:"history_base"`
	ForkOrdinal  jsontext.Value `json:"forked_from_ordinal_exclusive"`
	ParentID     jsontext.Value `json:"parent_thread_id"`
	Attached     bool           `json:"attached_thread"`
	ChildOrdinal jsontext.Value `json:"subagent_history_start_ordinal"`
}

func (m metadata) supported() bool {
	_, err := parseTime(m.Started)
	var source string
	return uuidRE.MatchString(m.ID) && m.ID == m.SessionID && filepath.IsAbs(m.CWD) &&
		err == nil && decode(m.Source, &source) == nil && (source == "cli" || source == "exec") && m.Version == release &&
		(m.Mode == "legacy" || m.Mode == "paginated") &&
		absent(m.ForkedFrom) && absent(m.HistoryBase) && absent(m.ForkOrdinal) && absent(m.ParentID) && !m.Attached && absent(m.ChildOrdinal)
}

func (m metadataIdentity) ref(project, path string) agent.SessionRef {
	started, _ := parseTime(m.Started)
	return agent.SessionRef{Key: m.ID, VendorID: m.ID, Project: project, Source: path, StartedAt: started}
}

func parseTime(value string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, strings.ToUpper(value))
	return t.UTC(), err
}

func absent(raw jsontext.Value) bool { return len(raw) == 0 || raw.Kind() == 'n' }

func decode(data []byte, target any) error {
	if err := jsonv2.Unmarshal(data, target); err != nil {
		return errRollout
	}
	return nil
}

func decodeEnvelope(line []byte) (envelope, error) {
	var e envelope
	if err := decode(line, &e); err != nil || e.Type == "" || e.Payload.Kind() != '{' {
		return envelope{}, errRollout
	}
	if _, err := parseTime(e.Timestamp); err != nil {
		return envelope{}, errRollout
	}
	return e, nil
}

// readLine reads one byte-bounded physical line, retaining an EOF fragment
// for the caller to distinguish an active append from corrupt framing.
func readLine(ctx context.Context, reader *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		part, err := reader.ReadSlice('\n')
		if len(part) > limit-len(line) {
			return nil, errRecordLimit
		}
		line = append(line, part...)
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case err == nil, errors.Is(err, io.EOF):
			return line, err
		default:
			return nil, errRollout
		}
	}
}

func readMetadataLine(ctx context.Context, reader *bufio.Reader) ([]byte, error) {
	line, err := readLine(ctx, reader, maxRecord)
	if errors.Is(err, io.EOF) {
		return nil, errRollout
	}
	return line, err
}

func parseMetadata(line []byte) (metadata, error) {
	e, err := decodeEnvelope(line)
	if err != nil || e.Type != "session_meta" {
		return metadata{}, errRollout
	}
	var m metadata
	if err := decode(e.Payload, &m); err != nil {
		return metadata{}, err
	}
	return m, nil
}

func validTail(tail []byte) bool {
	if len(tail) == 0 {
		return true
	}
	// A split final rune is possible only in a JSON string. Preserve the
	// scanner state by replacing only that incomplete code point.
	for i := 0; i < len(tail); {
		r, n := utf8.DecodeRune(tail[i:])
		if r == utf8.RuneError && n == 1 {
			if utf8.FullRune(tail[i:]) {
				return false
			}
			tail = append(bytes.Clone(tail[:i]), 'a')
			break
		}
		i += n
	}
	if trimmed := bytes.TrimLeft(tail, " \t\r"); len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var raw json.RawMessage
	err := json.Unmarshal(tail, &raw)
	if err == nil {
		_, err := decodeEnvelope(tail)
		return err == nil
	}
	var syntax *json.SyntaxError
	return errors.As(err, &syntax) && syntax.Error() == "unexpected end of JSON input"
}

// Capture normalizes a bounded rollout supplied by the core.
func (Adapter) Capture(ctx context.Context, ref agent.SessionRef, id string, source io.Reader, normalized io.Writer) error {
	r := bufio.NewReader(source)
	line, err := readMetadataLine(ctx, r)
	if err != nil {
		return err
	}
	m, err := parseMetadata(line)
	if err != nil {
		return err
	}
	if !m.supported() {
		return errFormat
	}
	origin, err := physicalDir(m.CWD)
	started, _ := parseTime(m.Started)
	if err != nil || !samePath(origin, ref.Project) || m.ID != ref.VendorID || m.ID != ref.Key || !started.Equal(ref.StartedAt) || !matchesFilename(ref.Source, m.ID) {
		return errSource
	}
	archived := filepath.Base(filepath.Dir(ref.Source)) == "archived_sessions"
	first, readErr := readLine(ctx, r, maxRecord)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return readErr
	}
	header := session.Header{
		ID: id, Agent: "codex", VendorFormat: format, Project: ref.Project,
		VendorSessionID: m.ID, StartedAt: ref.StartedAt.UTC().Format(time.RFC3339Nano),
	}
	if errors.Is(readErr, io.EOF) && len(first) == 0 {
		header.AgentVersion = m.Version
	}
	w := session.NewEncoder(normalized)
	if err := w.WriteHeader(header); err != nil {
		return err
	}
	n := normalizer{writer: w, mode: m.Mode, thread: m.ID, calls: make(map[string]string), responses: make(map[string]bool)}
	line = first
	for readErr == nil {
		e, err := decodeEnvelope(line)
		if err != nil {
			return err
		}
		if err := n.record(e); err != nil {
			return err
		}
		line, readErr = readLine(ctx, r, maxRecord)
	}
	if !errors.Is(readErr, io.EOF) {
		return readErr
	}
	if len(line) != 0 && (archived || !validTail(line)) {
		return errRollout
	}
	return ctx.Err()
}
