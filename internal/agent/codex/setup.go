package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/pelletier/go-toml/v2" // Read and validate config.toml only. Never serialize it.
)

const (
	hooksFile    = ".codex/hooks.json"
	inlineFile   = ".codex/config.toml"
	instructions = "AGENTS.md"
	override     = "AGENTS.override.md"
	hookCommand  = "erga capture --hook codex"
)

var hookEvents = []string{"Stop", "SessionEnd"}

// HookSetupRequirement requires the release verified for capture.hook. The
// instruction target is release-independent, so protocol-only setup has no
// release requirement.
func (Adapter) HookSetupRequirement(d agent.Detection) error {
	if d.Version != release {
		return fmt.Errorf("hook setup requires Codex %s", release)
	}
	return nil
}

// PlanProjectSetup uses the caller's snapshots for all reads, so a change
// observed during planning can invalidate the whole proposal before approval.
// A protocol-only request never reads hook configuration, so its contents
// cannot affect the result.
func (Adapter) PlanProjectSetup(read func(string) ([]byte, error), req agent.SetupRequest) ([]agent.SetupEdit, error) {
	remove := req.Remove
	standard, err := read(instructions)
	if err != nil {
		return nil, err
	}
	over, err := read(override)
	if err != nil {
		return nil, err
	}
	standardRemoved, err := agent.EditProtocol(standard, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", instructions, err)
	}
	overrideRemoved, err := agent.EditProtocol(over, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", override, err)
	}
	hasStandard := !bytes.Equal(standard, standardRemoved)
	hasOverride := !bytes.Equal(over, overrideRemoved)
	// The recovery command keeps the selection: a full removal would also
	// delete erga's hook entries, which a protocol-only request keeps.
	removal := "erga agent setup codex --remove"
	if req.ProtocolOnly {
		removal += " --protocol-only"
	}
	if hasStandard && hasOverride {
		return nil, fmt.Errorf("both instruction files contain an erga protocol block; manually remove one marked block, then rerun %s", removal)
	}
	if !remove && hasStandard && len(over) > 0 {
		return nil, fmt.Errorf("%s shadows the protocol in %s; run %s before reinstalling", override, instructions, removal)
	}
	target, data := instructions, standard
	if hasOverride || (!hasStandard && len(over) > 0) {
		target, data = override, over
	}

	protocol, err := agent.EditProtocol(data, remove)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	if req.ProtocolOnly {
		return []agent.SetupEdit{{Path: target, After: protocol}}, nil
	}

	inline, err := read(inlineFile)
	if err != nil {
		return nil, err
	}
	if inline != nil {
		var config map[string]any
		if toml.Unmarshal(inline, &config) != nil {
			return nil, fmt.Errorf("%s: malformed TOML", inlineFile)
		}
		if inline, ok := config["hooks"]; ok {
			if err := checkInlineHooks(inline); err != nil {
				return nil, fmt.Errorf("%s: %w", inlineFile, err)
			}
		}
	}
	hooks, err := read(hooksFile)
	if err != nil {
		return nil, err
	}
	edited, err := editHooks(hooks, remove)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", hooksFile, err)
	}
	return []agent.SetupEdit{
		{Path: target, After: protocol},
		{Path: hooksFile, After: edited, Exclude: hooks == nil && edited != nil},
	}, nil
}

func checkInlineHooks(value any) error {
	hooks, ok := value.(map[string]any)
	if !ok {
		return errMalformedHooks
	}
	// The inline configuration also stores review and enablement state. It
	// affects Codex's permissions and is not part of the hook declaration.
	delete(hooks, "state")
	data, err := json.Marshal(map[string]any{"hooks": preserveTOMLFloats(hooks)})
	if err != nil {
		return errMalformedHooks
	}
	tree, err := parseHooks(data)
	if errors.Is(err, errConflictingHook) {
		return errors.New("erga hook is also configured inline")
	}
	if err != nil {
		return err
	}
	for _, event := range hookEvents {
		for _, group := range tree.groups[event] {
			if exactGroup(data[group.start:group.end]) {
				return errors.New("erga hook is also configured inline")
			}
		}
	}
	return nil
}

// Keep TOML floats distinct from integers when validating the converted
// hook declarations. The default JSON encoder can omit the decimal point.
func preserveTOMLFloats(value any) any {
	switch value := value.(type) {
	case float64:
		return json.Number(strconv.FormatFloat(value, 'e', -1, 64))
	case map[string]any:
		for key, child := range value {
			value[key] = preserveTOMLFloats(child)
		}
	case []any:
		for i, child := range value {
			value[i] = preserveTOMLFloats(child)
		}
	}
	return value
}

// An inserted group's JSON whitespace records which containers setup created.
// It is ignored by Codex and by group recognition. Removal can then preserve
// preexisting empty objects and arrays, while discarding its own empty ones.
const (
	existingEvent = ""
	createdEvent  = "\t"
	createdHooks  = "\t\t"
	createdFile   = "\t\t\t"
)

const commandHandler = `{"type":"command","command":"` + hookCommand + `","timeout":1}`

func installedGroup(indent string) string {
	return `{` + indent + `"hooks":[` + commandHandler + `]}`
}

func installedEvent(event, indent string) string {
	return `"` + event + `":[` + installedGroup(indent) + `]`
}

func installedHooks(indent string) string {
	return `"hooks":{` + installedEvent("Stop", indent) + "," + installedEvent("SessionEnd", indent) + "}"
}

var (
	errMalformedHooks  = errors.New("malformed hook configuration")
	errConflictingHook = errors.New("erga hook is configured in a different group shape")
)

func editHooks(data []byte, remove bool) ([]byte, error) {
	if data == nil {
		if remove {
			return nil, nil
		}
		return []byte("{" + installedHooks(createdFile) + "}\n"), nil
	}

	tree, err := parseHooks(data)
	if err != nil {
		return nil, err
	}
	if tree.hooks.end == 0 {
		if remove {
			return data, nil
		}
		return appendJSONEntry(data, tree.root, tree.members, installedHooks(createdHooks)), nil
	}

	hooksStyle := 0
	for _, event := range hookEvents {
		entries := tree.groups[event]
		var owned []int
		style := 0
		for i, entry := range entries {
			group := data[entry.start:entry.end]
			if exactGroup(group) {
				owned = append(owned, i)
				tabs := len(group[1:]) - len(bytes.TrimLeft(group[1:], "\t"))
				if bytes.Equal(group, []byte(installedGroup(strings.Repeat("\t", tabs)))) {
					style = max(style, tabs)
				}
			}
		}
		hooksStyle = max(hooksStyle, style)
		eventField := namedEntry(tree.events, event)
		switch {
		case remove && len(owned) > 0:
			if len(owned) == len(entries) && style > 0 {
				data = removeJSONEntries(data, tree.events, []int{eventField})
			} else {
				data = removeJSONEntries(data, entries, owned)
			}
		case !remove && eventField < 0:
			data = appendJSONEntry(data, tree.hooks, tree.events, installedEvent(event, createdEvent))
		case !remove && len(owned) == 0:
			data = appendJSONEntry(data, tree.events[eventField], entries, installedGroup(existingEvent))
		default:
			continue
		}
		tree, err = parseHooks(data)
		if err != nil {
			return nil, err
		}
	}
	if remove && len(tree.events) == 0 && hooksStyle >= len(createdHooks) {
		if len(tree.members) == 1 && hooksStyle == len(createdFile) {
			return nil, nil
		}
		data = removeJSONEntries(data, tree.members, []int{namedEntry(tree.members, "hooks")})
	}
	return data, nil
}

type hookTree struct {
	root, hooks     jsonEntry
	members, events []jsonEntry
	groups          map[string][]jsonEntry
}

func parseHooks(data []byte) (hookTree, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return hookTree{}, errMalformedHooks
	}
	tree := hookTree{root: jsonEntry{end: len(bytes.TrimRight(data, " \t\r\n"))}, groups: make(map[string][]jsonEntry)}
	var err error
	tree.members, err = jsonEntries(data, tree.root, '{')
	if err != nil {
		return hookTree{}, err
	}
	for _, entry := range tree.members {
		switch entry.key {
		case "description":
			if data[entry.start] != '"' && string(data[entry.start:entry.end]) != "null" {
				return hookTree{}, errMalformedHooks
			}
		case "hooks":
		default:
			return hookTree{}, errMalformedHooks
		}
	}
	hooks := namedEntry(tree.members, "hooks")
	if hooks < 0 {
		return tree, nil
	}
	tree.hooks = tree.members[hooks]
	tree.events, err = jsonEntries(data, tree.hooks, '{')
	if err != nil {
		return hookTree{}, err
	}
	for _, event := range tree.events {
		groups, err := jsonEntries(data, event, '[')
		if err != nil {
			return hookTree{}, err
		}
		for _, entry := range groups {
			group := data[entry.start:entry.end]
			conflict, err := validateGroup(group)
			if err != nil {
				return hookTree{}, err
			}
			if conflict && (!slices.Contains(hookEvents, event.key) || !exactGroup(group)) {
				return hookTree{}, errConflictingHook
			}
		}
		tree.groups[event.key] = groups
	}
	return tree, nil
}

func validateGroup(group []byte) (bool, error) {
	fields, err := jsonEntries(group, jsonEntry{end: len(group)}, '{')
	if err != nil {
		return false, err
	}
	if i := namedEntry(fields, "matcher"); i >= 0 {
		if group[fields[i].start] != '"' && string(group[fields[i].start:fields[i].end]) != "null" {
			return false, errMalformedHooks
		}
	}
	i := namedEntry(fields, "hooks")
	if i < 0 {
		return false, nil
	}
	handlers, err := jsonEntries(group, fields[i], '[')
	if err != nil {
		return false, err
	}
	found := false
	for _, handler := range handlers {
		fields, err := jsonEntries(group, handler, '{')
		if err != nil {
			return false, err
		}
		var spec struct {
			Type                   string  `json:"type"`
			Command                *string `json:"command"`
			CommandWindows         *string `json:"commandWindows"`
			WindowsAlias           *string `json:"command_windows"`
			Server                 *string `json:"server"`
			Tool                   *string `json:"tool"`
			Timeout                *uint64 `json:"timeout"`
			Async                  bool    `json:"async"`
			StatusMessage          *string `json:"statusMessage"`
			OnFailure              *string `json:"onFailure"`
			AdditionalContextLimit *uint64 `json:"additionalContextLimit"`
		}
		// decode uses exact JSON property names, as Codex does.
		if decode(group[handler.start:handler.end], &spec) != nil ||
			(spec.OnFailure != nil && *spec.OnFailure != "continue" && *spec.OnFailure != "block") {
			return false, errMalformedHooks
		}
		switch spec.Type {
		case "command":
			if spec.Command == nil || (spec.CommandWindows != nil && spec.WindowsAlias != nil) {
				return false, errMalformedHooks
			}
			found = found || *spec.Command == hookCommand ||
				(spec.CommandWindows != nil && *spec.CommandWindows == hookCommand) ||
				(spec.WindowsAlias != nil && *spec.WindowsAlias == hookCommand)
		case "mcp_tool":
			if spec.Server == nil || spec.Tool == nil {
				return false, errMalformedHooks
			}
			if i := namedEntry(fields, "input"); i >= 0 && !validMCPInput(group[fields[i].start:fields[i].end]) {
				return false, errMalformedHooks
			}
		case "prompt", "agent":
		default:
			return false, errMalformedHooks
		}
	}
	return found, nil
}

// The tagged Codex deserializer requires values representable as TOML for
// trust hashing. In particular it rejects nulls and unsigned-only integers.
func validMCPInput(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var input map[string]any
	return d.Decode(&input) == nil && input != nil && representableMCPValue(input)
}

func representableMCPValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case json.Number:
		if unsigned, err := strconv.ParseUint(string(value), 10, 64); err == nil {
			return unsigned <= math.MaxInt64
		}
		// Codex parses numbers outside its integer range as finite floats.
		_, err := value.Float64()
		return err == nil
	case []any:
		for _, item := range value {
			if !representableMCPValue(item) {
				return false
			}
		}
	case map[string]any:
		for _, item := range value {
			if !representableMCPValue(item) {
				return false
			}
		}
	}
	return true
}

func exactGroup(data []byte) bool {
	var group map[string][]map[string]json.RawMessage
	if json.Unmarshal(data, &group) != nil || len(group) != 1 || len(group["hooks"]) != 1 {
		return false
	}
	handler := group["hooks"][0]
	var kind, command string
	var timeout int
	return len(handler) == 3 &&
		json.Unmarshal(handler["type"], &kind) == nil && kind == "command" &&
		json.Unmarshal(handler["command"], &command) == nil && command == hookCommand &&
		json.Unmarshal(handler["timeout"], &timeout) == nil && timeout == 1
}

// start and end bound the value. member also includes an object key and colon.
type jsonEntry struct {
	key                string
	member, start, end int
}

func jsonEntries(data []byte, container jsonEntry, opening json.Delim) ([]jsonEntry, error) {
	d := json.NewDecoder(bytes.NewReader(data[container.start:container.end]))
	token, err := d.Token()
	if err != nil || token != opening {
		return nil, errMalformedHooks
	}
	var entries []jsonEntry
	seen := make(map[string]bool)
	for d.More() {
		entry := jsonEntry{member: nextJSONByte(data, container.start+int(d.InputOffset()))}
		if opening == '{' {
			token, err = d.Token()
			key, ok := token.(string)
			if err != nil || !ok || seen[key] {
				return nil, errMalformedHooks
			}
			seen[key] = true
			entry.key = key
		}
		start := nextJSONByte(data, container.start+int(d.InputOffset()))
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, errMalformedHooks
		}
		entry.start = start
		entry.end = container.start + int(d.InputOffset())
		entries = append(entries, entry)
	}
	_, err = d.Token()
	if err != nil {
		return nil, errMalformedHooks
	}
	_, err = d.Token()
	if !errors.Is(err, io.EOF) {
		return nil, errMalformedHooks
	}
	return entries, nil
}

func nextJSONByte(data []byte, start int) int {
	for start < len(data) && strings.ContainsRune(" \t\r\n,:", rune(data[start])) {
		start++
	}
	return start
}

func namedEntry(entries []jsonEntry, key string) int {
	return slices.IndexFunc(entries, func(entry jsonEntry) bool { return entry.key == key })
}

func appendJSONEntry(data []byte, container jsonEntry, entries []jsonEntry, text string) []byte {
	pos := container.end - 1
	if len(entries) > 0 {
		pos = entries[len(entries)-1].end
		text = "," + text
	}
	return editJSONBytes(data, pos, pos, text)
}

func removeJSONEntries(data []byte, entries []jsonEntry, remove []int) []byte {
	// Keep the comma preceding each surviving item except the first survivor.
	// Delete just the other commas and the owned values, retaining whitespace.
	keepComma := make([]bool, len(entries))
	var haveSurvivor bool
	for i := range entries {
		if !slices.Contains(remove, i) {
			keepComma[i] = haveSurvivor
			haveSurvivor = true
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if slices.Contains(remove, i) {
			data = editJSONBytes(data, entries[i].member, entries[i].end, "")
		}
		if i > 0 && !keepComma[i] {
			comma := entries[i-1].end + bytes.IndexByte(data[entries[i-1].end:], ',')
			data = editJSONBytes(data, comma, comma+1, "")
		}
	}
	return data
}

func editJSONBytes(data []byte, start, end int, replacement string) []byte {
	var result []byte
	result = append(result, data[:start]...)
	result = append(result, replacement...)
	return append(result, data[end:]...)
}
