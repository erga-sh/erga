package claudecode

import (
	"bytes"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
)

// hookCommand is the fixed command of erga's reserved SessionEnd group.
const hookCommand = "erga capture --hook claude-code"

// settingsFile is the project-local, untracked Claude Code settings file.
const settingsFile = ".claude/settings.local.json"

var errSettings = errors.New(name + ": cannot edit " + settingsFile)

// reservedGroup is erga's hook group compared by parsed JSON value.
var reservedGroup = map[string]any{"hooks": []any{map[string]any{"type": "command", "command": hookCommand}}}

// span locates one object member (from its name) or array item in a document.
type span struct {
	start, end int // the member name or item start, and the value end
	name       string
	value      []byte
}

// container is a parsed object or array with byte offsets into the document.
type container struct {
	open, close int // offsets of the opening and closing bracket
	entries     []span
}

// editSettings installs or removes erga's SessionEnd group, changing no other
// bytes. data is nil for a missing file; a nil result deletes the file.
func editSettings(data []byte, remove bool) ([]byte, error) {
	created := markerExistingEvent
	if data == nil {
		if remove {
			return nil, nil
		}
		data, created = []byte("{}\n"), markerCreatedFile
	}
	root, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	hooks, events, err := locateEvent(root, "SessionEnd")
	if err != nil {
		return nil, err
	}
	index := -1
	if events != nil {
		if index, err = findReserved(events); err != nil {
			return nil, err
		}
	}
	switch {
	case remove && index < 0:
		return data, nil
	case remove:
		return removeGroup(data, root, *hooks, *events, index), nil
	case index >= 0:
		return data, nil
	}
	group := func(marker int) value {
		return value{marker: strings.Repeat("\t", marker), object: []member{{"hooks", value{array: []value{{object: []member{
			{"type", value{text: "command"}}, {"command", value{text: hookCommand}},
		}}}}}}}
	}
	switch {
	case events != nil:
		return insert(data, *events, "", group(markerExistingEvent)), nil
	case hooks != nil:
		return insert(data, *hooks, "SessionEnd", value{array: []value{group(markerCreatedEvent)}}), nil
	default:
		created = max(created, markerCreatedHooks)
		return insert(data, root, "hooks", value{object: []member{{"SessionEnd", value{array: []value{group(created)}}}}}), nil
	}
}

// Tabs right after the installed group's opening brace record which
// containers setup created. JSON and Claude Code ignore them, and group
// recognition compares parsed values. Removal deletes only those containers,
// so pre-existing empty ones come back byte for byte.
const (
	markerExistingEvent = iota
	markerCreatedEvent
	markerCreatedHooks
	markerCreatedFile
)

func groupMarker(group []byte) int {
	tabs := 0
	for tabs < markerCreatedFile && 1+tabs < len(group) && group[1+tabs] == '\t' {
		tabs++
	}
	if next := 1 + tabs; tabs > 0 && next < len(group) && strings.IndexByte("\r\n\"", group[next]) < 0 {
		return markerExistingEvent
	}
	return tabs
}

func parseDocument(data []byte) (container, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	raw, err := decoder.ReadValue()
	if err != nil {
		return container{}, fmt.Errorf("%w: malformed JSON", errSettings)
	}
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return container{}, fmt.Errorf("%w: malformed JSON", errSettings)
	}
	end := int(decoder.InputOffset())
	start := end - len(raw)
	if data[start] != '{' {
		return container{}, fmt.Errorf("%w: settings are not a JSON object", errSettings)
	}
	return parseContainer(data[start:end], start)
}

// parseContainer reads the entries of a valid object or array at base.
func parseContainer(raw []byte, base int) (container, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.ReadToken(); err != nil {
		return container{}, err
	}
	object := raw[0] == '{'
	c := container{open: base}
	for decoder.PeekKind() != '}' && decoder.PeekKind() != ']' {
		var entry span
		if object {
			key, err := decoder.ReadValue()
			if err != nil {
				return container{}, err
			}
			end := int(decoder.InputOffset())
			entry.start = base + end - len(key)
			if err := json.Unmarshal(raw[end-len(key):end], &entry.name); err != nil {
				return container{}, err
			}
		}
		item, err := decoder.ReadValue()
		if err != nil {
			return container{}, err
		}
		end := int(decoder.InputOffset())
		entry.end = base + end
		if !object {
			entry.start = entry.end - len(item)
		}
		entry.value = raw[end-len(item) : end]
		c.entries = append(c.entries, entry)
	}
	if _, err := decoder.ReadToken(); err != nil {
		return container{}, err
	}
	c.close = base + int(decoder.InputOffset()) - 1
	return c, nil
}

// locateEvent returns the hooks object and an event's array, when present.
func locateEvent(root container, event string) (*container, *container, error) {
	member, found := lookup(root, "hooks")
	if !found {
		return nil, nil, nil
	}
	if member.value[0] != '{' {
		return nil, nil, fmt.Errorf("%w: \"hooks\" is not an object", errSettings)
	}
	hooks, err := parseContainer(member.value, member.end-len(member.value))
	if err != nil {
		return nil, nil, err
	}
	member, found = lookup(hooks, event)
	if !found {
		return &hooks, nil, nil
	}
	if member.value[0] != '[' {
		return nil, nil, fmt.Errorf("%w: \"hooks.%s\" is not an array", errSettings, event)
	}
	events, err := parseContainer(member.value, member.end-len(member.value))
	if err != nil {
		return nil, nil, err
	}
	return &hooks, &events, nil
}

func lookup(c container, name string) (span, bool) {
	for _, entry := range c.entries {
		if entry.name == name {
			return entry, true
		}
	}
	return span{}, false
}

// findReserved returns the index of erga's group in an event array. A
// group that runs erga's command but differs from it makes ownership ambiguous.
func findReserved(events *container) (int, error) {
	index := -1
	for i, entry := range events.entries {
		var group any
		if err := json.Unmarshal(entry.value, &group); err != nil {
			return -1, err
		}
		if object, ok := group.(map[string]any); !ok {
			return -1, fmt.Errorf("%w: hook group is not an object", errSettings)
		} else if _, ok := object["hooks"].([]any); !ok {
			return -1, fmt.Errorf("%w: hook group has no \"hooks\" array", errSettings)
		}
		if reflect.DeepEqual(group, reservedGroup) {
			if index >= 0 {
				return -1, fmt.Errorf("%w: duplicate erga hook group", errSettings)
			}
			index = i
		} else if runsErga(group) {
			return -1, fmt.Errorf("%w: modified erga hook group", errSettings)
		}
	}
	return index, nil
}

func runsErga(group any) bool {
	object, _ := group.(map[string]any)
	handlers, _ := object["hooks"].([]any)
	for _, handler := range handlers {
		if fields, ok := handler.(map[string]any); ok && fields["command"] == hookCommand {
			return true
		}
	}
	return false
}

// removeGroup deletes erga's group and the containers its marker says setup
// created, as long as they hold nothing else.
func removeGroup(data []byte, root, hooks, events container, index int) []byte {
	level := groupMarker(events.entries[index].value)
	if level >= markerCreatedEvent && len(events.entries) > 1 {
		level = markerExistingEvent
	}
	if level >= markerCreatedHooks && len(hooks.entries) > 1 {
		level = markerCreatedEvent
	}
	if level == markerCreatedFile && len(root.entries) > 1 {
		level = markerCreatedHooks
	}
	switch level {
	case markerCreatedFile:
		return nil
	case markerCreatedHooks:
		return removeEntry(data, root, entryIndex(root, "hooks"))
	case markerCreatedEvent:
		return removeEntry(data, hooks, entryIndex(hooks, "SessionEnd"))
	}
	return removeEntry(data, events, index)
}

// removeEntry reverses insert: it cuts one of several entries, or strips a
// sole entry with the line break and indentation insert added around it.
func removeEntry(data []byte, c container, i int) []byte {
	if len(c.entries) > 1 {
		return cut(data, c, i)
	}
	entry := c.entries[0]
	end := entry.end
	leading := string(data[c.open+1 : entry.start])
	for _, newline := range []string{"\r\n", "\n"} {
		if strings.HasPrefix(leading, newline) {
			if trailing := newline + lineIndent(data, c.open); bytes.HasPrefix(data[end:c.close], []byte(trailing)) {
				end += len(trailing)
			}
			break
		}
	}
	return append(append([]byte{}, data[:c.open+1]...), data[end:]...)
}

func entryIndex(c container, name string) int {
	for i, entry := range c.entries {
		if entry.name == name {
			return i
		}
	}
	return -1
}

// cut removes one entry of several, reversing an append: the separator before
// it, or after it when it is the first.
func cut(data []byte, c container, i int) []byte {
	start, end := c.entries[i].start, c.entries[i].end
	if i > 0 {
		start = c.entries[i-1].end
	} else {
		end = c.entries[i+1].start
	}
	return append(append([]byte{}, data[:start]...), data[end:]...)
}

// insert appends a member (or an array item when key is empty) following the
// container's existing layout.
func insert(data []byte, c container, key string, v value) []byte {
	var text, prefix string
	unit := indentUnit(data)
	if len(c.entries) == 0 {
		newline := "\n"
		if line, _, found := bytes.Cut(data, []byte("\n")); found && bytes.HasSuffix(line, []byte("\r")) {
			newline = "\r\n"
		}
		indent := lineIndent(data, c.open)
		f := format{newline: newline, unit: unit}
		text = newline + indent + unit + f.entry(key, v, indent+unit) + newline + indent
		return splice(data, c.open+1, c.open+1, text)
	}
	last := c.entries[len(c.entries)-1]
	space := precedingSpace(data, last.start)
	f := format{unit: unit}
	if newline := strings.LastIndexByte(space, '\n'); newline >= 0 {
		f.newline = "\n"
		if strings.HasSuffix(space[:newline], "\r") {
			f.newline = "\r\n"
		}
		prefix = space[newline+1:]
	}
	text = "," + space + f.entry(key, v, prefix)
	return splice(data, last.end, last.end, text)
}

func splice(data []byte, start, end int, text string) []byte {
	result := append([]byte{}, data[:start]...)
	result = append(result, text...)
	return append(result, data[end:]...)
}

func precedingSpace(data []byte, at int) string {
	start := at
	for start > 0 && strings.IndexByte(" \t\r\n", data[start-1]) >= 0 {
		start--
	}
	return string(data[start:at])
}

func lineIndent(data []byte, at int) string {
	start := bytes.LastIndexByte(data[:at], '\n') + 1
	end := start
	for end < at && (data[end] == ' ' || data[end] == '\t') {
		end++
	}
	return string(data[start:end])
}

// indentUnit is the leading whitespace of the first indented line, or two spaces.
func indentUnit(data []byte) string {
	for _, line := range bytes.Split(data, []byte("\n"))[1:] {
		end := 0
		for end < len(line) && (line[end] == ' ' || line[end] == '\t') {
			end++
		}
		if end > 0 && end < len(line) {
			return string(line[:end])
		}
	}
	return "  "
}

// value is the small JSON tree that setup writes.
type value struct {
	marker string // whitespace right after an object's opening brace
	text   string
	object []member
	array  []value
}

type member struct {
	name  string
	value value
}

// format renders a value inline when newline is empty, otherwise one entry per line.
type format struct{ newline, unit string }

func (f format) entry(key string, v value, indent string) string {
	if key == "" {
		return f.render(v, indent)
	}
	quoted, _ := json.Marshal(key)
	separator := ":"
	if f.newline != "" {
		separator = ": "
	}
	return string(quoted) + separator + f.render(v, indent)
}

func (f format) render(v value, indent string) string {
	var opening, closing string
	var entries []string
	inner := indent + f.unit
	switch {
	case v.object != nil:
		opening, closing = "{"+v.marker, "}"
		for _, m := range v.object {
			entries = append(entries, f.entry(m.name, m.value, inner))
		}
	case v.array != nil:
		opening, closing = "[", "]"
		for _, item := range v.array {
			entries = append(entries, f.render(item, inner))
		}
	default:
		quoted, _ := json.Marshal(v.text)
		return string(quoted)
	}
	if f.newline == "" {
		return opening + strings.Join(entries, ",") + closing
	}
	lead := f.newline + inner
	return opening + lead + strings.Join(entries, ","+lead) + f.newline + indent + closing
}
