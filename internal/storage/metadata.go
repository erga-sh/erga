package storage

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// MetadataVersion is the commit metadata schema version this code writes.
const MetadataVersion = 1

// Kind is the kind of an erga commit. See spec/CORE.md.
type Kind string

// Commit kinds.
const (
	KindManual     Kind = "manual"
	KindCheckpoint Kind = "checkpoint"
	KindHandoff    Kind = "handoff"
)

// Metadata is the erga metadata of a commit, as listed in spec/CORE.md.
// Fields that hold several values keep their order.
type Metadata struct {
	Version   int
	Kind      Kind
	Task      string
	Agents    []string
	Models    []string
	Sessions  []string
	HandoffTo string
	// Code fields describe the code reference (ADR-0004). CodeDirty is nil
	// when no code reference was recorded.
	CodeCommit   string
	CodeBranch   string
	CodeDirty    *bool
	CodeSnapshot string
	CodeRemotes  []string
	CodeRoots    []string
	CodePath     string
}

// Validate reports whether m can be recorded. Every error wraps
// ErrInvalidMetadata.
func (m *Metadata) Validate() error {
	if m.Version != MetadataVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidMetadata, m.Version)
	}
	switch m.Kind {
	case KindManual, KindCheckpoint, KindHandoff:
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidMetadata, m.Kind)
	}
	if m.Task == "" {
		return fmt.Errorf("%w: missing task id", ErrInvalidMetadata)
	}
	if m.HandoffTo != "" && m.Kind != KindHandoff {
		return fmt.Errorf("%w: handoff target on a %s commit", ErrInvalidMetadata, m.Kind)
	}

	single := []struct {
		name, value string
	}{
		{"task", m.Task},
		{"handoff target", m.HandoffTo},
		{"code commit", m.CodeCommit},
		{"code branch", m.CodeBranch},
		{"code snapshot", m.CodeSnapshot},
		{"code path", m.CodePath},
	}
	for _, f := range single {
		if f.value == "" {
			continue
		}
		if err := checkValue(f.name, f.value); err != nil {
			return err
		}
	}
	for _, name := range m.Agents {
		if err := ValidateAgentName(name); err != nil {
			return err
		}
	}
	lists := []struct {
		name   string
		values []string
	}{
		{"model", m.Models},
		{"session", m.Sessions},
		{"code root", m.CodeRoots},
	}
	for _, l := range lists {
		for _, v := range l.values {
			if err := checkValue(l.name, v); err != nil {
				return err
			}
		}
	}
	for _, remote := range m.CodeRemotes {
		if !validCodeRemote(remote) {
			return fmt.Errorf("%w: code remote must be a sanitized URL or path", ErrInvalidMetadata)
		}
	}
	return nil
}

// ValidateAgentName checks a value for the repeatable Erga-Agent trailer.
func ValidateAgentName(name string) error {
	if strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
	}) {
		return fmt.Errorf("%w: agent name contains a control character or line break", ErrInvalidMetadata)
	}
	return checkValue("agent name", name)
}

func validCodeRemote(value string) bool {
	// Keep rejected remote values out of errors as well as commit messages.
	if value == "" || strings.TrimSpace(value) != value ||
		strings.ContainsAny(value, "?#") || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	if strings.Contains(value, "://") {
		u, err := url.Parse(value)
		return err == nil && u.User == nil && u.Opaque == "" && (u.Hostname() != "" || u.Scheme == "file")
	}
	authority, rest, _ := strings.Cut(value, ":")
	return !strings.Contains(value, "@") &&
		(!strings.HasPrefix(rest, ":") || strings.ContainsAny(authority, "/\\["))
}

func checkValue(name, value string) error {
	switch {
	case value == "":
		return fmt.Errorf("%w: empty %s", ErrInvalidMetadata, name)
	case strings.ContainsAny(value, "\r\n"):
		return fmt.Errorf("%w: %s %q spans several lines", ErrInvalidMetadata, name, value)
	case strings.TrimSpace(value) != value:
		return fmt.Errorf("%w: %s %q has leading or trailing space", ErrInvalidMetadata, name, value)
	}
	return nil
}
