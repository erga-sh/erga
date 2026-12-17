package codex

import (
	"bytes"
	"testing"
)

func TestEditHooksPreservesEmptyContainers(t *testing.T) {
	for _, original := range []string{
		" { }\n", `{"hooks": { }}`, `{"hooks":{"Stop":[ ],"SessionEnd":[ ]}}`,
		`{"hooks":{"Stop":[ ]},"description":"other"}`, `{"description": "hooks.Stop"}`,
	} {
		t.Run(original, func(t *testing.T) {
			first, err := editHooks([]byte(original), false)
			if err != nil {
				t.Fatal(err)
			}
			again, err := editHooks(first, false)
			if err != nil || !bytes.Equal(again, first) {
				t.Fatalf("second setup = %q, %v", again, err)
			}
			removed, err := editHooks(first, true)
			if err != nil || string(removed) != original {
				t.Fatalf("removed = %q, %v, want %q", removed, err, original)
			}
		})
	}
}
