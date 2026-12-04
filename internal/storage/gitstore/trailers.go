package gitstore

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

// Trailer keys of metadata version 1, in the order they are written.
// See spec/CORE.md#commit.
const (
	keyVersion      = "Erga-Version"
	keyKind         = "Erga-Kind"
	keyTask         = "Erga-Task"
	keyAgent        = "Erga-Agent"
	keyModel        = "Erga-Model"
	keySession      = "Erga-Session"
	keyHandoffTo    = "Erga-Handoff-To"
	keyCodeCommit   = "Erga-Code-Commit"
	keyCodeBranch   = "Erga-Code-Branch"
	keyCodeDirty    = "Erga-Code-Dirty"
	keyCodeSnapshot = "Erga-Code-Snapshot"
	keyCodeRemote   = "Erga-Code-Remote"
	keyCodeRoot     = "Erga-Code-Root"
	keyCodePath     = "Erga-Code-Path"
)

const ergaKeyPrefix = "Erga-"

// encodeMessage returns the Git commit message for msg and m: the message,
// a blank line, and one trailer per metadata value. m may be nil.
func encodeMessage(msg string, m *storage.Metadata) (string, error) {
	msg = strings.TrimRight(msg, "\n")
	if strings.TrimSpace(msg) == "" {
		return "", fmt.Errorf("commit message is empty")
	}
	if m != nil {
		if err := m.Validate(); err != nil {
			return "", err
		}
		canonical := *m
		canonical.Task = task.CanonicalID(m.Task)
		m = &canonical
	}
	raw := buildMessage(msg, m)
	// the message must read back exactly as given, or the commit would be
	// written and then fail to read. this rejects, for example, a message
	// whose last paragraph would be parsed as erga metadata.
	gotMsg, gotMeta, err := decodeMessage(raw)
	if err != nil {
		return "", err
	}
	if gotMsg != msg || !sameMetadata(gotMeta, m) {
		return "", fmt.Errorf("%w: the message's last paragraph would be read as erga metadata", storage.ErrInvalidMetadata)
	}
	return raw, nil
}

// sameMetadata reports whether a and b mean the same. Empty and nil lists
// both mean "no values".
func sameMetadata(a, b *storage.Metadata) bool {
	if a == nil || b == nil {
		return a == b
	}
	norm := func(m storage.Metadata) storage.Metadata {
		for _, l := range []*[]string{&m.Agents, &m.Models, &m.Sessions, &m.CodeRemotes, &m.CodeRoots} {
			if len(*l) == 0 {
				*l = nil
			}
		}
		return m
	}
	return reflect.DeepEqual(norm(*a), norm(*b))
}

// buildMessage formats msg and m without validating them.
func buildMessage(msg string, m *storage.Metadata) string {
	if m == nil {
		return msg + "\n"
	}

	var b strings.Builder
	b.WriteString(msg)
	b.WriteString("\n\n")
	add := func(key, value string) {
		if value != "" {
			b.WriteString(key + ": " + value + "\n")
		}
	}
	add(keyVersion, strconv.Itoa(m.Version))
	add(keyKind, string(m.Kind))
	add(keyTask, m.Task)
	for _, v := range m.Agents {
		add(keyAgent, v)
	}
	for _, v := range m.Models {
		add(keyModel, v)
	}
	for _, v := range m.Sessions {
		add(keySession, v)
	}
	add(keyHandoffTo, m.HandoffTo)
	add(keyCodeCommit, m.CodeCommit)
	add(keyCodeBranch, m.CodeBranch)
	if m.CodeDirty != nil {
		add(keyCodeDirty, strconv.FormatBool(*m.CodeDirty))
	}
	add(keyCodeSnapshot, m.CodeSnapshot)
	for _, v := range m.CodeRemotes {
		add(keyCodeRemote, v)
	}
	for _, v := range m.CodeRoots {
		add(keyCodeRoot, v)
	}
	add(keyCodePath, m.CodePath)
	return b.String()
}

// decodeMessage splits a Git commit message into the message and its erga
// metadata. Only the final paragraph can hold metadata. A final paragraph
// without Erga- keys is part of the message, and metadata is nil.
func decodeMessage(raw string) (string, *storage.Metadata, error) {
	text := strings.TrimRight(raw, "\n")
	cut := strings.LastIndex(text, "\n\n")
	if cut < 0 {
		return text, nil, nil
	}
	body, block := text[:cut], text[cut+2:]
	lines := strings.Split(block, "\n")

	hasErga := false
	for _, line := range lines {
		if strings.HasPrefix(line, ergaKeyPrefix) {
			hasErga = true
			break
		}
	}
	if !hasErga {
		return text, nil, nil
	}

	m := &storage.Metadata{}
	seen := map[string]bool{}
	for _, line := range lines {
		key, value, ok := strings.Cut(line, ": ")
		switch {
		case !ok || strings.TrimSpace(key) == "":
			return "", nil, fmt.Errorf("%w: malformed trailer %q", storage.ErrInvalidMetadata, line)
		case !strings.HasPrefix(key, ergaKeyPrefix):
			return "", nil, fmt.Errorf("%w: trailer %q mixed with erga metadata", storage.ErrInvalidMetadata, key)
		}
		repeatable := key == keyAgent || key == keyModel || key == keySession || key == keyCodeRemote || key == keyCodeRoot
		if seen[key] && !repeatable {
			return "", nil, fmt.Errorf("%w: %s appears more than once", storage.ErrInvalidMetadata, key)
		}
		seen[key] = true

		switch key {
		case keyVersion:
			v, err := strconv.Atoi(value)
			if err != nil {
				return "", nil, fmt.Errorf("%w: version %q", storage.ErrInvalidMetadata, value)
			}
			m.Version = v
		case keyKind:
			m.Kind = storage.Kind(value)
		case keyTask:
			m.Task = task.CanonicalID(value)
		case keyAgent:
			m.Agents = append(m.Agents, value)
		case keyModel:
			m.Models = append(m.Models, value)
		case keySession:
			m.Sessions = append(m.Sessions, value)
		case keyHandoffTo:
			m.HandoffTo = value
		case keyCodeCommit:
			m.CodeCommit = value
		case keyCodeBranch:
			m.CodeBranch = value
		case keyCodeDirty:
			d, err := strconv.ParseBool(value)
			if err != nil || (value != "true" && value != "false") {
				return "", nil, fmt.Errorf("%w: %s %q", storage.ErrInvalidMetadata, keyCodeDirty, value)
			}
			m.CodeDirty = &d
		case keyCodeSnapshot:
			m.CodeSnapshot = value
		case keyCodeRemote:
			m.CodeRemotes = append(m.CodeRemotes, value)
		case keyCodeRoot:
			m.CodeRoots = append(m.CodeRoots, value)
		case keyCodePath:
			m.CodePath = value
		default:
			return "", nil, fmt.Errorf("%w: unknown key %s", storage.ErrInvalidMetadata, key)
		}
	}
	if !seen[keyVersion] {
		return "", nil, fmt.Errorf("%w: missing %s", storage.ErrInvalidMetadata, keyVersion)
	}
	if err := m.Validate(); err != nil {
		return "", nil, err
	}
	return body, m, nil
}
