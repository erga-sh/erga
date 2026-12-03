package gitstore

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

func fullMetadata() *storage.Metadata {
	dirty := true
	return &storage.Metadata{
		Version:      1,
		Kind:         storage.KindHandoff,
		Task:         "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V",
		Agents:       []string{"codex/1.4.0", "claude-code/2.1.0"},
		Models:       []string{"model-b", "model-a"},
		Sessions:     []string{"s_2", "s_1", "s_3"},
		HandoffTo:    "codex",
		CodeCommit:   "9b8e7d6c5b4a39281706f5e4d3c2b1a098765432",
		CodeBranch:   "fix/login-timeout",
		CodeDirty:    &dirty,
		CodeSnapshot: "0123456789abcdef0123456789abcdef01234567",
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
Erga-Agent: codex/1.4.0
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
`
	if raw != want {
		t.Errorf("encoded message:\n%s\nwant:\n%s", raw, want)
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
