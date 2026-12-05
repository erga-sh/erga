package session

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// Error categories recognized by errors.Is.
var (
	ErrHeader    = errors.New("expected a single first-line session header with a supported version")
	ErrSequence  = errors.New("expected the next positive sequence number")
	ErrTimestamp = errors.New("expected an RFC 3339 timestamp in UTC with a Z suffix")
	ErrRecord    = errors.New("invalid session record")
	ErrLineSize  = errors.New("session record exceeds 4 MiB")
	ErrRead      = errors.New("could not read session record")
	ErrWrite     = errors.New("could not write session record")
)

// FormatError describes a safe diagnostic. Line is one-based. Field and Kind
// are chosen by the codec and never include transcript contents.
type FormatError struct {
	Line  int64
	Field string
	Kind  error
}

func (e *FormatError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("session line %d, %s: %v", e.Line, e.Field, e.Kind)
	}
	return fmt.Sprintf("session line %d: %v", e.Line, e.Kind)
}

func (e *FormatError) Unwrap() error { return e.Kind }

func invalid(line int64, kind error, field string) error {
	return &FormatError{Line: line, Kind: kind, Field: field}
}

// Decoder reads a normalized session one line at a time. Call ReadHeader once
// before calling ReadEvent. After a read or format error, the stream is unusable.
type Decoder struct {
	scanner  *bufio.Scanner
	line     int64
	previous int64
	header   bool
	failed   error
}

// NewDecoder prepares a reader for a single normalized session.
func NewDecoder(r io.Reader) *Decoder {
	scanner := bufio.NewScanner(r)
	// Allow room for LF or CRLF. Check the content byte limit after splitting.
	scanner.Buffer(nil, maxLineSize+2)
	return &Decoder{scanner: scanner}
}

func (d *Decoder) next() ([]byte, error) {
	if d.failed != nil {
		return nil, d.failed
	}
	if !d.scanner.Scan() {
		switch err := d.scanner.Err(); {
		case errors.Is(err, bufio.ErrTooLong):
			return nil, invalid(d.line+1, ErrLineSize, "")
		case err != nil:
			return nil, invalid(d.line+1, ErrRead, "")
		default:
			return nil, io.EOF
		}
	}
	d.line++
	data := d.scanner.Bytes()
	if len(data) > maxLineSize {
		return nil, invalid(d.line, ErrLineSize, "")
	}
	return data, nil
}

// ReadHeader reads and validates the first record.
func (d *Decoder) ReadHeader() (Header, error) {
	if d.header {
		return Header{}, invalid(d.line+1, ErrHeader, "")
	}
	data, err := d.next()
	if errors.Is(err, io.EOF) {
		err = invalid(1, ErrHeader, "")
	}
	var header Header
	if err == nil {
		header, err = decodeHeader(data, d.line)
	}
	d.failed = err
	d.header = err == nil
	return header, err
}

// ReadEvent returns io.EOF after the last complete record.
func (d *Decoder) ReadEvent() (Event, error) {
	if !d.header && d.failed == nil {
		return Event{}, invalid(1, ErrHeader, "")
	}
	data, err := d.next()
	var event Event
	if err == nil {
		event, err = decodeEvent(data, d.previous, d.line)
	}
	if err != nil {
		d.failed = err
		return Event{}, err
	}
	d.previous = event.Seq
	return event, nil
}

// Encoder writes a 0.1 header followed by consecutive events. A validation
// error leaves the writer untouched. After an I/O failure, discard the stream.
type Encoder struct {
	writer   io.Writer
	previous int64
	header   bool
	failed   error
}

// NewEncoder prepares a writer for a single normalized session.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{writer: w} }

// WriteHeader writes the session header with the supported version.
func (e *Encoder) WriteHeader(h Header) error {
	if e.header {
		return invalid(e.previous+2, ErrHeader, "")
	}
	if err := validateHeader(h, 1); err != nil {
		return err
	}
	record := map[string]any{
		"type": "session", "version": version, "id": h.ID, "agent": h.Agent,
		"vendor_format": h.VendorFormat, "project": h.Project,
	}
	addString(record, "agent_version", h.AgentVersion)
	addString(record, "model", h.Model)
	addString(record, "vendor_session_id", h.VendorSessionID)
	addString(record, "started_at", h.StartedAt)
	addString(record, "ended_at", h.EndedAt)
	if err := e.write(record, 1); err != nil {
		return err
	}
	e.header = true
	return nil
}

// WriteEvent validates and writes the next event.
func (e *Encoder) WriteEvent(event Event) error {
	if !e.header {
		return invalid(1, ErrHeader, "")
	}
	line := e.previous + 2
	if err := validateEnvelope(event, e.previous, line); err != nil {
		return err
	}
	if err := validatePayload(event, line); err != nil {
		return err
	}
	if err := e.write(eventRecord(event), line); err != nil {
		return err
	}
	e.previous = event.Seq
	return nil
}

func (e *Encoder) write(record map[string]any, line int64) error {
	if e.failed != nil {
		return e.failed
	}
	// Only the opaque JSON values can contain duplicate object members.
	data, err := json.Marshal(record, json.Deterministic(true), jsontext.AllowDuplicateNames(true))
	if err != nil {
		return invalid(line, ErrRecord, "")
	}
	if len(data) > maxLineSize {
		return invalid(line, ErrLineSize, "")
	}
	data = append(data, '\n')
	n, err := e.writer.Write(data)
	if err != nil || n != len(data) {
		e.failed = invalid(line, ErrWrite, "")
	}
	return e.failed
}

func addString(record map[string]any, field, value string) {
	if value != "" {
		record[field] = value
	}
}

func eventRecord(e Event) map[string]any {
	record := map[string]any{"type": "event", "seq": e.Seq, "kind": e.Kind}
	addString(record, "time", e.Time)
	addString(record, "role", e.Role)
	switch e.Kind {
	case Message, Note:
		record["text"] = e.Text
		if e.Kind == Note && e.Data != nil {
			record["data"] = e.Data
		}
	case ToolCall:
		record["tool"] = map[string]any{"name": e.Tool.Name, "input": e.Tool.Input}
	case ToolResult:
		tool := map[string]any{"name": e.Tool.Name, "output": e.Tool.Output}
		if e.Tool.Error != nil {
			tool["error"] = *e.Tool.Error
		}
		record["tool"] = tool
		if e.Truncated {
			record["truncated"] = true
		}
	case FileChange:
		record["path"], record["change"] = e.Path, e.Change
	case Usage:
		if e.InputTokens != nil {
			record["input_tokens"] = *e.InputTokens
		}
		if e.OutputTokens != nil {
			record["output_tokens"] = *e.OutputTokens
		}
	}
	return record
}
