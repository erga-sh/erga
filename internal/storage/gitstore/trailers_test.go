package gitstore

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/storage"
)

func fullMetadata() *storage.Metadata {
	dirty := true
	return &storage.Metadata{
		Version:      1,
		Kind:         storage.KindHandoff,
		Task:         "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V",
		Agents:       []string{"codex", "claude-code/2.1.0"},
		Models:       []string{"model-b", "model-a"},
		Sessions:     []string{"s_2", "s_1", "s_3"},
		HandoffTo:    "codex",
		CodeCommit:   "9b8e7d6c5b4a39281706f5e4d3c2b1a098765432",
		CodeBranch:   "fix/login-timeout",
		CodeDirty:    &dirty,
		CodeSnapshot: "0123456789abcdef0123456789abcdef01234567",
		CodeRemotes:  []string{"https://example.invalid/team/repo.git", "example.invalid:team/repo.git"},
		CodeRoots:    []string{"1234567890abcdef1234567890abcdef12345678", "2234567890abcdef2234567890abcdef22345678"},
		CodePath:     "../code workspace",
	}
}

func TestMetadataRoundTrip(t *testing.T) {
	cases := map[string]*storage.Metadata{
		"every key, repeated values": fullMetadata(),
		"minimal":                    metadata(storage.KindCheckpoint),
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			raw, err := encodeMessage("subject\n\nbody paragraph", m)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			msg, got, err := decodeMessage(raw)
			if err != nil {
				t.Fatalf("decode: %v\n%s", err, raw)
			}
			if msg != "subject\n\nbody paragraph" {
				t.Errorf("message = %q", msg)
			}
			if !reflect.DeepEqual(got, m) {
				t.Errorf("metadata = %+v, want %+v", got, m)
			}
		})
	}
}

func TestEncodeOrder(t *testing.T) {
	raw, err := encodeMessage("subject", fullMetadata())
	if err != nil {
		t.Fatal(err)
	}
	want := `subject

Erga-Version: 1
Erga-Kind: handoff
Erga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V
Erga-Agent: codex
Erga-Agent: claude-code/2.1.0
Erga-Model: model-b
Erga-Model: model-a
Erga-Session: s_2
Erga-Session: s_1
Erga-Session: s_3
Erga-Handoff-To: codex
Erga-Code-Commit: 9b8e7d6c5b4a39281706f5e4d3c2b1a098765432
Erga-Code-Branch: fix/login-timeout
Erga-Code-Dirty: true
Erga-Code-Snapshot: 0123456789abcdef0123456789abcdef01234567
Erga-Code-Remote: https://example.invalid/team/repo.git
Erga-Code-Remote: example.invalid:team/repo.git
Erga-Code-Root: 1234567890abcdef1234567890abcdef12345678
Erga-Code-Root: 2234567890abcdef2234567890abcdef22345678
Erga-Code-Path: ../code workspace
`
	if raw != want {
		t.Errorf("encoded message:\n%s\nwant:\n%s", raw, want)
	}
}

func TestMetadataTaskIDCanonicalization(t *testing.T) {
	const upperID = "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V"
	const mixedID = "t_01Jd6x3Q8y9K2M4n5p6r7s8t9v"
	m := fullMetadata()
	m.Task = mixedID
	raw, err := encodeMessage("subject", m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, "Erga-Task: "+upperID+"\n") {
		t.Errorf("expected uppercase task id in message:\n%s", raw)
	}
	if m.Task != mixedID {
		t.Errorf("encoding changed caller's task id to %q", m.Task)
	}

	// Older commits can contain mixed-case task IDs.
	legacy := buildMessage("subject", m)
	_, decoded, err := decodeMessage(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Task != upperID {
		t.Errorf("decoded task id = %q, want %q", decoded.Task, upperID)
	}
}

func TestEncodeRejectsRemoteCredentials(t *testing.T) {
	for _, remote := range []string{
		"https://fixture-user:fixture-password@example.invalid/team/repo.git",
		"https://example.invalid/team/repo.git?token=fixture-password",
		"fixture-user@example.invalid:team/repo.git",
	} {
		m := metadata(storage.KindManual)
		m.CodeRemotes = []string{remote}
		raw, err := encodeMessage("subject", m)
		if !errors.Is(err, storage.ErrInvalidMetadata) || raw != "" {
			t.Fatal("credential-bearing remote was not rejected before encoding")
		}
		if strings.Contains(err.Error(), "fixture-") {
			t.Fatal("validation error contains a remote credential")
		}
	}
}

func TestCodeReferenceTrailersOmitCredentials(t *testing.T) {
	root := t.TempDir()
	runGit(t, nil, "-C", root, "init", "-b", "main")
	runGit(t, nil, "-C", root, "remote", "add", "origin",
		"https://fixture-user:fixture-password@example.invalid/team/repo.git")
	repo, err := code.Discover(t.Context(), root, "")
	if err != nil || repo == nil {
		t.Fatalf("discover = %v, %v", repo, err)
	}
	ref, err := repo.Reference(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := metadata(storage.KindManual)
	m.CodeCommit, m.CodeBranch, m.CodeDirty = ref.Commit, ref.Branch, &ref.Dirty
	m.CodeRemotes, m.CodeRoots, m.CodePath = ref.Remotes, ref.Roots, ref.Path
	raw, err := encodeMessage("subject", m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "fixture-") ||
		!strings.Contains(raw, "Erga-Code-Remote: https://example.invalid/team/repo.git\n") {
		t.Fatal("expected only the sanitized URL in the code remote trailer")
	}
	_, got, err := decodeMessage(raw)
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatalf("decoded metadata = %+v, %v, want %+v", got, err, m)
	}
}

func TestDecodeWithoutMetadata(t *testing.T) {
	cases := map[string]string{
		"single line":                                      "fix it\n",
		"body without trailers":                            "fix it\n\nbecause it was broken\n",
		"final paragraph of other keys":                    "fix it\n\nSigned-off-by: someone <a@b.c>\n",
		"trailer-like text earlier, plain final paragraph": "fix it\n\nErga-Task: not metadata\n\nthe end\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			msg, m, err := decodeMessage(raw)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if m != nil {
				t.Errorf("metadata = %+v, want nil", m)
			}
			if msg != strings.TrimRight(raw, "\n") {
				t.Errorf("message = %q", msg)
			}
		})
	}
}

func TestOnlyFinalParagraphIsMetadata(t *testing.T) {
	raw := "fix it\n\nErga-Task: t_fake\nErga-Kind: manual\n\nErga-Version: 1\nErga-Kind: checkpoint\nErga-Task: t_real\n"
	msg, m, err := decodeMessage(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if m == nil || m.Task != "t_real" || m.Kind != storage.KindCheckpoint {
		t.Fatalf("metadata = %+v, want task t_real, kind checkpoint", m)
	}
	if msg != "fix it\n\nErga-Task: t_fake\nErga-Kind: manual" {
		t.Errorf("message = %q", msg)
	}
}

func TestDecodeRejectsInvalidMetadata(t *testing.T) {
	cases := map[string]string{
		"empty key":            "x\n\nErga-Version: 1\n: value\n",
		"no separator":         "x\n\nErga-Version: 1\nErga-Kind manual\n",
		"unknown key":          "x\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t\nErga-Color: blue\n",
		"unknown version":      "x\n\nErga-Version: 2\nErga-Kind: manual\nErga-Task: t\n",
		"missing version":      "x\n\nErga-Kind: manual\nErga-Task: t\n",
		"mixed with other key": "x\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t\nSigned-off-by: a <a@b.c>\n",
		"repeated single key":  "x\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t\nErga-Task: u\n",
		"repeated code path":   "x\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t\nErga-Code-Path: .\nErga-Code-Path: ..\n",
		"bad dirty flag":       "x\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t\nErga-Code-Dirty: yes\n",
		"missing task":         "x\n\nErga-Version: 1\nErga-Kind: manual\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, err := decodeMessage(raw); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("decode error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
}

func TestEncodeRejectsInvalidMetadata(t *testing.T) {
	multiLine := metadata(storage.KindManual)
	multiLine.Sessions = []string{"s_1\nErga-Task: injected"}
	unknownVersion := metadata(storage.KindManual)
	unknownVersion.Version = 2
	padded := metadata(storage.KindManual)
	padded.CodeBranch = " main"
	handoffOnManual := metadata(storage.KindManual)
	handoffOnManual.HandoffTo = "codex"

	cases := map[string]*storage.Metadata{
		"multi-line value":            multiLine,
		"unknown version":             unknownVersion,
		"leading space":               padded,
		"handoff target, manual kind": handoffOnManual,
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := encodeMessage("x", m); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("encode error = %v, want ErrInvalidMetadata", err)
			}
		})
	}
	if _, err := encodeMessage("  \n", nil); err == nil {
		t.Error("encode of an empty message succeeded")
	}
}

func TestRejectInvalidAgentTrailers(t *testing.T) {
	for _, value := range []string{"", "codex\nErga-Agent: injected", "codex\r", "code\tx", "code\x00x", "code\u0085x", "code\u2028x"} {
		t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
			m := &storage.Metadata{Version: storage.MetadataVersion, Kind: storage.KindManual, Task: "task", Agents: []string{value}}
			if err := m.Validate(); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("validate %q = %v, want ErrInvalidMetadata", value, err)
			}
			if _, err := encodeMessage("subject", m); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("encode %q = %v, want ErrInvalidMetadata", value, err)
			}
			// A newline followed by a valid trailer is read as two
			// separate values, so the injection must be rejected on write.
			if strings.Contains(value, "\n") {
				return
			}
			raw := "subject\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: task\nErga-Agent: " + value + "\n"
			if _, _, err := decodeMessage(raw); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("decode %q = %v, want ErrInvalidMetadata", value, err)
			}
		})
	}
}
