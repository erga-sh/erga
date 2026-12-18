package session

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"strconv"
	"strings"
)

// Interpret one object level. Values stay raw until the schema for that
// record calls for interpreting them. In particular, raw payloads are opaque.
type object struct {
	fields map[string]jsontext.Value
	line   int64
	err    error
}

func readObject(data []byte, line int64, field string) *object {
	o := &object{line: line, fields: make(map[string]jsontext.Value)}
	dec := jsontext.NewDecoder(bytes.NewReader(data), jsontext.AllowDuplicateNames(true))
	start, err := dec.ReadToken()
	if err != nil || start.Kind() != '{' {
		o.err = invalid(line, ErrRecord, field)
		return o
	}
	for dec.PeekKind() == '"' {
		name, err := dec.ReadToken()
		if err != nil {
			break
		}
		key := name.String()
		if _, exists := o.fields[key]; exists {
			o.err = invalid(line, ErrRecord, field)
			return o
		}
		value, err := dec.ReadValue()
		if err != nil {
			o.err = invalid(line, ErrRecord, field)
			return o
		}
		o.fields[key] = value.Clone()
	}
	end, err := dec.ReadToken()
	if err != nil || end.Kind() != '}' || dec.PeekKind() != 0 {
		o.err = invalid(line, ErrRecord, field)
		return o
	}
	// PeekKind reports 0 on both EOF and syntax errors.
	if _, err := dec.ReadToken(); !errors.Is(err, io.EOF) {
		o.err = invalid(line, ErrRecord, field)
	}
	return o
}

func (o *object) fieldError(kind error, key string) {
	if o.err == nil {
		o.err = invalid(o.line, kind, key)
	}
}

func fieldValue[T any](o *object, key string, required bool, kind error) *T {
	raw, present := o.fields[key]
	if !present && !required {
		return nil
	}
	var value T
	if !present || raw.Kind() == 'n' || json.Unmarshal(raw, &value) != nil {
		o.fieldError(kind, key)
		return nil
	}
	return &value
}

func (o *object) text(key string, required, emptyOK bool, kind error) string {
	value := fieldValue[string](o, key, required, kind)
	if value == nil {
		return ""
	}
	if *value == "" && !emptyOK {
		o.fieldError(kind, key)
	}
	return *value
}

func (o *object) integer(key string, required bool, kind error) *int64 {
	raw, present := o.fields[key]
	if !present && !required {
		return nil
	}
	if raw.Kind() != '0' {
		o.fieldError(kind, key)
		return nil
	}
	value, ok := parseInteger(string(raw))
	if !ok {
		o.fieldError(kind, key)
		return nil
	}
	return &value
}

// JSON Schema permits decimal and exponent spellings of integer values.
// Shift the decimal point exactly, without float rounding or large powers.
func parseInteger(text string) (int64, bool) {
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, true
	}
	digits, negative := strings.CutPrefix(text, "-")
	mantissa, exponent, hasExponent := strings.Cut(strings.ToLower(digits), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return 0, true
	}
	significant := strings.TrimRight(digits, "0")
	power := len(digits) - len(significant) - len(fraction)
	if hasExponent {
		shift, err := strconv.Atoi(exponent)
		if err != nil || shift < -len(text) || shift > len(text)+19 {
			return 0, false
		}
		power += shift
	}
	if power < 0 || power > 19-len(significant) {
		return 0, false
	}
	digits = significant + strings.Repeat("0", power)
	if negative {
		digits = "-" + digits
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	return n, err == nil
}

func decodeHeader(data []byte, line int64) (Header, error) {
	o := readObject(data, line, "")
	if o.text("type", true, false, ErrHeader) != "session" {
		o.fieldError(ErrHeader, "type")
	}
	if o.text("version", true, false, ErrHeader) != version {
		o.fieldError(ErrHeader, "version")
	}
	h := Header{
		ID:              o.text("id", true, false, ErrRecord),
		Agent:           o.text("agent", true, false, ErrRecord),
		VendorFormat:    o.text("vendor_format", true, false, ErrRecord),
		Project:         o.text("project", true, false, ErrRecord),
		AgentVersion:    o.text("agent_version", false, false, ErrRecord),
		Model:           o.text("model", false, false, ErrRecord),
		VendorSessionID: o.text("vendor_session_id", false, false, ErrRecord),
		StartedAt:       o.text("started_at", false, false, ErrTimestamp),
		EndedAt:         o.text("ended_at", false, false, ErrTimestamp),
	}
	if o.err != nil {
		return Header{}, o.err
	}
	if err := validateHeader(h, line); err != nil {
		return Header{}, err
	}
	return h, nil
}

func decodeEvent(data []byte, previous, line int64) (Event, error) {
	o := readObject(data, line, "")
	switch o.text("type", true, false, ErrRecord) {
	case "session":
		o.fieldError(ErrHeader, "type")
	case "event":
	default:
		o.fieldError(ErrRecord, "type")
	}
	seq := o.integer("seq", true, ErrSequence)
	e := Event{
		Time: o.text("time", false, false, ErrTimestamp),
		Role: o.text("role", false, false, ErrRecord),
		Kind: Kind(o.text("kind", true, false, ErrRecord)),
	}
	if o.err != nil {
		return Event{}, o.err
	}
	e.Seq = *seq
	if err := validateEnvelope(e, previous, line); err != nil {
		return Event{}, err
	}

	switch e.Kind {
	case Message, Note:
		e.Text = o.text("text", true, true, ErrRecord)
		if e.Kind == Note {
			e.Data = o.fields["data"]
		}
	case ToolCall, ToolResult:
		tool, err := decodeTool(o.fields["tool"], e.Kind, line)
		if err != nil {
			return Event{}, err
		}
		e.Tool = tool
		if e.Kind == ToolResult {
			if flag := fieldValue[bool](o, "truncated", false, ErrRecord); flag != nil {
				e.Truncated = *flag
				if !e.Truncated {
					o.fieldError(ErrRecord, "truncated")
				}
			}
		}
	case FileChange:
		e.Path = o.text("path", true, false, ErrRecord)
		e.Change = o.text("change", true, false, ErrRecord)
	case Usage:
		e.InputTokens = o.integer("input_tokens", false, ErrRecord)
		e.OutputTokens = o.integer("output_tokens", false, ErrRecord)
	default:
		e.Kind, e.Text = Note, unknownNote
	}
	if o.err != nil {
		return Event{}, o.err
	}
	if err := validatePayload(e, line); err != nil {
		return Event{}, err
	}
	return e, nil
}

func decodeTool(data jsontext.Value, kind Kind, line int64) (*Tool, error) {
	o := readObject(data, line, "tool")
	t := &Tool{Name: o.text("name", true, false, ErrRecord)}
	if kind == ToolCall {
		t.Input = o.fields["input"]
	} else {
		t.Output = o.text("output", true, true, ErrRecord)
		t.Error = fieldValue[bool](o, "error", false, ErrRecord)
	}
	return t, o.err
}
