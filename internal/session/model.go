// Package session reads and writes vendor-neutral erga session records.
package session

import (
	"encoding/json/jsontext"
	"regexp"
	"strings"
	"time"
)

const (
	version     = "0.1"
	maxLineSize = 4 << 20
	unknownNote = "unknown event kind"
)

// Header identifies a normalized session. Empty optional strings are omitted by the writer.
// Project is opaque metadata. Capture is responsible for path and repository checks.
type Header struct {
	ID, Agent, VendorFormat, Project     string
	AgentVersion, Model, VendorSessionID string
	StartedAt, EndedAt                   string
}

// Kind identifies the payload of an event.
type Kind string

// Event kinds defined by the normalized session format.
const (
	Message    Kind = "message"
	ToolCall   Kind = "tool_call"
	ToolResult Kind = "tool_result"
	FileChange Kind = "file_change"
	Usage      Kind = "usage"
	Note       Kind = "note"
)

// Event contains the envelope and the fields for its Kind.
// Time is a normalized RFC 3339 string, or empty when absent. JSON values in
// Tool.Input and Data are opaque. A nil value is absent, while "null" is present.
type Event struct {
	Seq          int64
	Time, Role   string
	Kind         Kind
	Text         string
	Tool         *Tool
	Truncated    bool
	Path, Change string
	InputTokens  *int64
	OutputTokens *int64
	Data         jsontext.Value
}

// Tool holds a call's input or a result's output. Error is optional on results.
type Tool struct {
	Name   string
	Input  jsontext.Value
	Output string
	Error  *bool
}

var (
	sessionID = regexp.MustCompile(`^s_[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
	agentID   = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)
	timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-5][0-9](\.[0-9]+)?Z$`)
)

// ValidID reports whether id is a full erga session id.
func ValidID(id string) bool {
	return sessionID.MatchString(id)
}

func validTimestamp(value string) bool {
	if !timestamp.MatchString(value) {
		return false
	}
	// RFC 3339 permits a lowercase separator. Keep the original precision and
	// spelling in the model and use time.Parse to validate the calendar and clock.
	_, err := time.Parse(time.RFC3339, strings.ToUpper(value))
	return err == nil
}

func validateHeader(h Header, line int64) error {
	switch {
	case !sessionID.MatchString(h.ID):
		return invalid(line, ErrRecord, "id")
	case !agentID.MatchString(h.Agent):
		return invalid(line, ErrRecord, "agent")
	case h.VendorFormat == "":
		return invalid(line, ErrRecord, "vendor_format")
	case h.Project == "":
		return invalid(line, ErrRecord, "project")
	case h.StartedAt != "" && !validTimestamp(h.StartedAt):
		return invalid(line, ErrTimestamp, "started_at")
	case h.EndedAt != "" && !validTimestamp(h.EndedAt):
		return invalid(line, ErrTimestamp, "ended_at")
	default:
		return nil
	}
}

func validateEnvelope(e Event, previous, line int64) error {
	switch {
	case e.Seq <= 0 || e.Seq-1 != previous:
		return invalid(line, ErrSequence, "seq")
	case e.Time != "" && !validTimestamp(e.Time):
		return invalid(line, ErrTimestamp, "time")
	case e.Role != "" && e.Role != "user" && e.Role != "assistant" && e.Role != "system":
		return invalid(line, ErrRecord, "role")
	case e.Kind == "":
		return invalid(line, ErrRecord, "kind")
	default:
		return nil
	}
}

func validatePayload(e Event, line int64) error {
	switch e.Kind {
	case Message:
		if e.Role == "" {
			return invalid(line, ErrRecord, "role")
		}
	case ToolCall, ToolResult:
		if e.Tool == nil || e.Tool.Name == "" {
			return invalid(line, ErrRecord, "tool.name")
		}
		if e.Kind == ToolCall && e.Tool.Input == nil {
			return invalid(line, ErrRecord, "tool.input")
		}
	case FileChange:
		if e.Path == "" {
			return invalid(line, ErrRecord, "path")
		}
		if e.Change != "create" && e.Change != "edit" && e.Change != "delete" {
			return invalid(line, ErrRecord, "change")
		}
	case Usage:
		if e.InputTokens == nil && e.OutputTokens == nil {
			return invalid(line, ErrRecord, "input_tokens or output_tokens")
		}
		if e.InputTokens != nil && *e.InputTokens < 0 {
			return invalid(line, ErrRecord, "input_tokens")
		}
		if e.OutputTokens != nil && *e.OutputTokens < 0 {
			return invalid(line, ErrRecord, "output_tokens")
		}
	case Note:
	default:
		return invalid(line, ErrRecord, "kind")
	}
	return nil
}
