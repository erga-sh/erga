package codex

import (
	"encoding/json/jsontext"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/session"
)

type normalizer struct {
	writer    *session.Encoder
	mode      string
	thread    string
	calls     map[string]string
	responses map[string]bool
	seq       int64
	time      string
}

func (n *normalizer) emit(e session.Event) error {
	n.seq++
	e.Seq, e.Time = n.seq, n.time
	return n.writer.WriteEvent(e)
}

func (n *normalizer) record(e envelope) error {
	t, _ := parseTime(e.Timestamp)
	n.time = t.Format(time.RFC3339Nano)
	switch e.Type {
	case "session_meta":
		return errRollout
	case "event_msg":
		return n.event(e.Payload)
	case "response_item":
		return n.response(e.Payload)
	case "token_usage_record":
		return n.usage(e.Payload)
	case "compacted":
		return n.emit(session.Event{Kind: session.Note, Text: "Codex compacted context"})
	default:
		return nil
	}
}

type tagged struct {
	Type string `json:"type"`
}

func tag(raw jsontext.Value) (string, error) {
	var v tagged
	if raw.Kind() != '{' || decode(raw, &v) != nil || v.Type == "" {
		return "", errRollout
	}
	return v.Type, nil
}

func (n *normalizer) response(raw jsontext.Value) error {
	kind, err := tag(raw)
	if err != nil {
		return err
	}
	switch kind {
	case "function_call", "custom_tool_call":
		var call struct {
			Name      string         `json:"name"`
			ID        string         `json:"call_id"`
			Arguments *string        `json:"arguments"`
			Input     jsontext.Value `json:"input"`
		}
		if decode(raw, &call) != nil || call.Name == "" || call.ID == "" {
			return errRollout
		}
		input := call.Input
		if kind == "function_call" {
			if call.Arguments == nil {
				return errRollout
			}
			input = jsontext.Value(*call.Arguments)
			if !input.IsValid() {
				return errRollout
			}
		} else if input.Kind() != '"' {
			return errRollout
		}
		n.calls[call.ID] = call.Name
		return n.emit(session.Event{Kind: session.ToolCall, Tool: &session.Tool{Name: call.Name, Input: input}})
	case "function_call_output", "custom_tool_call_output":
		return n.result(raw, kind == "custom_tool_call_output")
	default:
		return nil
	}
}

func (n *normalizer) result(raw jsontext.Value, requiresID bool) error {
	var result struct {
		ID      string         `json:"call_id"`
		Name    string         `json:"name"`
		Output  jsontext.Value `json:"output"`
		Success *bool          `json:"success"`
	}
	if decode(raw, &result) != nil || requiresID && result.ID == "" {
		return errRollout
	}
	var text string
	switch result.Output.Kind() {
	case '"':
		if err := decode(result.Output, &text); err != nil {
			return err
		}
	case '[':
		var err error
		text, _, err = textParts(result.Output, "input_text")
		if err != nil {
			return err
		}
	default:
		return errRollout
	}
	name := result.Name
	if result.ID != "" {
		if pending := n.calls[result.ID]; pending != "" {
			name = pending
			delete(n.calls, result.ID)
		}
	}
	if name == "" {
		return nil
	}
	tool := &session.Tool{Name: name, Output: text}
	if result.Success != nil {
		failed := !*result.Success
		tool.Error = &failed
	}
	const outputLimit = 64 << 10
	truncated := len(text) > outputLimit
	if truncated {
		end := outputLimit
		for !utf8.RuneStart(text[end]) {
			end--
		}
		tool.Output = text[:end]
	}
	return n.emit(session.Event{Kind: session.ToolResult, Tool: tool, Truncated: truncated})
}

func textParts(raw jsontext.Value, textKind string) (string, bool, error) {
	var parts []jsontext.Value
	if raw.Kind() != '[' || decode(raw, &parts) != nil {
		return "", false, errRollout
	}
	var texts []string
	for _, part := range parts {
		kind, err := tag(part)
		if err != nil {
			return "", false, err
		}
		if kind == textKind {
			var value struct {
				Text *string `json:"text"`
			}
			if decode(part, &value) != nil || value.Text == nil {
				return "", false, errRollout
			}
			texts = append(texts, *value.Text)
		}
	}
	return strings.Join(texts, "\n"), len(texts) != 0, nil
}

func (n *normalizer) event(raw jsontext.Value) error {
	kind, err := tag(raw)
	if err != nil {
		return err
	}
	switch kind {
	case "user_message", "agent_message":
		if n.mode != "legacy" {
			return nil
		}
		var msg struct {
			Message *string `json:"message"`
		}
		if decode(raw, &msg) != nil || msg.Message == nil {
			return errRollout
		}
		role := "user"
		if kind == "agent_message" {
			role = "assistant"
		}
		return n.emit(session.Event{Kind: session.Message, Role: role, Text: *msg.Message})
	case "patch_apply_end":
		if n.mode != "legacy" {
			return nil
		}
		var patch struct {
			Success *bool                 `json:"success"`
			Changes map[string]fileChange `json:"changes"`
		}
		if decode(raw, &patch) != nil || patch.Success == nil {
			return errRollout
		}
		if *patch.Success {
			return n.fileChanges(patch.Changes)
		}
	case "item_completed":
		if n.mode == "paginated" {
			return n.completed(raw)
		}
	}
	return nil
}

func (n *normalizer) completed(raw jsontext.Value) error {
	var event struct {
		Item jsontext.Value `json:"item"`
	}
	if err := decode(raw, &event); err != nil {
		return err
	}
	kind, err := tag(event.Item)
	if err != nil {
		return err
	}
	switch kind {
	case "UserMessage", "AgentMessage":
		var item struct {
			Content jsontext.Value `json:"content"`
		}
		if err := decode(event.Item, &item); err != nil {
			return err
		}
		role, textKind := "user", "text"
		if kind == "AgentMessage" {
			role, textKind = "assistant", "Text"
		}
		text, present, err := textParts(item.Content, textKind)
		if err != nil || !present {
			return err
		}
		return n.emit(session.Event{Kind: session.Message, Role: role, Text: text})
	case "FileChange":
		var item struct {
			Status  string                `json:"status"`
			Changes map[string]fileChange `json:"changes"`
		}
		if err := decode(event.Item, &item); err != nil {
			return err
		}
		if item.Status == "completed" {
			return n.fileChanges(item.Changes)
		}
	}
	return nil
}

type fileChange struct {
	Type string `json:"type"`
	Move string `json:"move_path"`
}

func (n *normalizer) fileChanges(changes map[string]fileChange) error {
	if changes == nil {
		return errRollout
	}
	paths := make([]string, 0, len(changes))
	for path := range changes {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	for _, path := range paths {
		change := changes[path]
		if path == "" {
			return errRollout
		}
		kind := "edit"
		switch change.Type {
		case "add":
			kind = "create"
		case "delete":
			kind = "delete"
		case "update":
			if change.Move != "" && change.Move != path {
				if err := n.emit(session.Event{Kind: session.FileChange, Path: path, Change: "delete"}); err != nil {
					return err
				}
				path, kind = change.Move, "create"
			}
		default:
			return errRollout
		}
		if err := n.emit(session.Event{Kind: session.FileChange, Path: path, Change: kind}); err != nil {
			return err
		}
	}
	return nil
}

func (n *normalizer) usage(raw jsontext.Value) error {
	var record struct {
		Thread string `json:"thread_id"`
		ID     string `json:"response_id"`
		Usage  struct {
			Input  *int64 `json:"input_tokens"`
			Output *int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if decode(raw, &record) != nil || record.Thread == "" || record.ID == "" {
		return errRollout
	}
	if record.Thread != n.thread {
		return nil
	}
	input, output := record.Usage.Input, record.Usage.Output
	if input == nil || output == nil || *input < 0 || *output < 0 {
		return errRollout
	}
	if n.responses[record.ID] {
		return nil
	}
	n.responses[record.ID] = true
	return n.emit(session.Event{Kind: session.Usage, InputTokens: input, OutputTokens: output})
}
