package claudecode

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/session"
)

const maxToolOutput = 64 << 10

type message struct {
	ID      string         `json:"id"`
	Role    string         `json:"role"`
	Content jsontext.Value `json:"content"`
	Model   jsontext.Value `json:"model"`
	Usage   struct {
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
	} `json:"usage"`
}

type block struct {
	Type    string         `json:"type"`
	Text    *string        `json:"text"`
	Name    string         `json:"name"`
	ID      string         `json:"id"`
	Input   jsontext.Value `json:"input"`
	Content jsontext.Value `json:"content"`
	CallID  string         `json:"tool_use_id"`
	Error   *bool          `json:"is_error"`
}

func (p *parser) message(r record, at string) error {
	var m message
	kind := r.Envelope.Type
	if len(r.Message) == 0 || json.Unmarshal(r.Message, &m) != nil || m.Role != kind || len(m.Content) == 0 {
		return errRecord
	}
	if m.Usage.Input != nil && *m.Usage.Input < 0 || m.Usage.Output != nil && *m.Usage.Output < 0 {
		return errRecord
	}
	if m.Content[0] == '"' && kind == "user" {
		var text string
		if json.Unmarshal(m.Content, &text) != nil {
			return errRecord
		}
		if r.Meta {
			return nil
		}
		return p.visible(kind, at, text)
	}
	var blocks []block
	if m.Content[0] != '[' || json.Unmarshal(m.Content, &blocks) != nil {
		return errRecord
	}
	synthetic := r.Meta || r.APIError
	for _, b := range blocks {
		if b.Type == "tool_result" {
			synthetic = true
		}
	}
	if kind == "assistant" && !synthetic && p.encoder == nil {
		p.observeModel(m.Model, m.ID)
	}
	for _, b := range blocks {
		switch b.Type {
		case "":
			return errRecord
		case "text":
			if b.Text == nil {
				return errRecord
			}
			if !synthetic {
				if err := p.visible(kind, at, *b.Text); err != nil {
					return err
				}
			}
		case "tool_use":
			if kind != "assistant" || b.Name == "" || b.ID == "" || len(b.Input) == 0 || b.Input[0] != '{' {
				return errRecord
			}
			if p.calls == nil {
				p.calls = make(map[string]string)
			}
			if old, ok := p.calls[b.ID]; ok && old != b.Name {
				return errRecord
			}
			p.calls[b.ID] = b.Name
			if err := p.emit(session.Event{Kind: session.ToolCall, Time: at, Role: kind, Tool: &session.Tool{Name: b.Name, Input: b.Input}}); err != nil {
				return err
			}
		case "tool_result":
			if kind != "user" || b.CallID == "" {
				return errRecord
			}
			if err := p.toolResult(at, b); err != nil {
				return err
			}
		}
	}
	if kind != "assistant" || synthetic || m.ID == "" || m.Usage.Input == nil && m.Usage.Output == nil {
		return nil
	}
	if p.encoder == nil {
		if p.usage == nil {
			p.usage = make(map[string]*usage)
		}
		u := p.usage[m.ID]
		if u == nil {
			u = new(usage)
			p.usage[m.ID] = u
		}
		u.input.merge(m.Usage.Input)
		u.output.merge(m.Usage.Output)
		return nil
	}
	// Emit the counts merged by the metadata pass at the response's first record
	// that carries usage.
	u, ok := p.usage[m.ID]
	if !ok {
		return nil
	}
	delete(p.usage, m.ID)
	if u.input.value == nil && u.output.value == nil {
		return nil
	}
	return p.emit(session.Event{Kind: session.Usage, Time: at, InputTokens: u.input.value, OutputTokens: u.output.value})
}

// usage holds one response's counts, merged across its records.
type usage struct{ input, output count }

// count keeps a value reported by every record that has it. Records that
// disagree make it unattributable, so it is omitted.
type count struct {
	value    *int64
	conflict bool
}

func (c *count) merge(v *int64) {
	switch {
	case v == nil || c.conflict:
	case c.value == nil:
		c.value = v
	case *c.value != *v:
		c.value, c.conflict = nil, true
	}
}

func (p *parser) observeModel(value jsontext.Value, responseID string) {
	var model string
	if responseID == "" || json.Unmarshal(value, &model) != nil || model == "" ||
		strings.TrimSpace(model) != model || strings.ContainsFunc(model, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
	}) || p.model != "" && p.model != model {
		p.mixedModels = true
		return
	}
	p.model = model
}

func (p *parser) visible(role, at, text string) error {
	return p.emit(session.Event{Kind: session.Message, Time: at, Role: role, Text: text})
}

func (p *parser) toolResult(at string, b block) error {
	output, ok, err := inlineOutput(b.Content)
	if err != nil {
		return err
	}
	name := p.calls[b.CallID]
	if name == "" || !ok {
		return nil
	}
	truncated := len(output) > maxToolOutput
	if truncated {
		end := maxToolOutput
		for !utf8.RuneStart(output[end]) {
			end--
		}
		output = output[:end]
	}
	return p.emit(session.Event{Kind: session.ToolResult, Time: at, Truncated: truncated, Tool: &session.Tool{Name: name, Output: output, Error: b.Error}})
}

func inlineOutput(content jsontext.Value) (string, bool, error) {
	if len(content) == 0 || bytes.Equal(content, []byte("null")) {
		return "", false, nil
	}
	if content[0] == '"' {
		var text string
		if json.Unmarshal(content, &text) != nil {
			return "", false, errRecord
		}
		return text, !spilled(text), nil
	}
	if content[0] != '[' {
		return "", false, errRecord
	}
	var parts []jsontext.Value
	if json.Unmarshal(content, &parts) != nil {
		return "", false, errRecord
	}
	// Standard inline result blocks use an array. Keep their visible text,
	// including the JSON structure, without copying binary or sidecar blocks.
	visible := make([]jsontext.Value, 0, len(parts))
	for _, part := range parts {
		var item struct {
			Type string  `json:"type"`
			Text *string `json:"text"`
		}
		if part.Kind() != '{' || json.Unmarshal(part, &item) != nil || item.Type == "" {
			return "", false, errRecord
		}
		if item.Type != "text" {
			continue
		}
		if item.Text == nil {
			return "", false, errRecord
		}
		if spilled(*item.Text) {
			continue
		}
		data, err := json.Marshal(map[string]string{"type": "text", "text": *item.Text}, json.Deterministic(true))
		if err != nil {
			return "", false, errRecord
		}
		visible = append(visible, data)
	}
	if len(parts) != 0 && len(visible) == 0 {
		return "", false, nil
	}
	data, err := json.Marshal(visible)
	if err != nil {
		return "", false, errRecord
	}
	return string(data), true, nil
}

func spilled(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "<persisted-output>")
}

func (p *parser) emit(event session.Event) error {
	if p.encoder == nil {
		return nil
	}
	p.seq++
	event.Seq = p.seq
	return p.encoder.WriteEvent(event)
}
