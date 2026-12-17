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

func TestMCPHookAcceptsRepresentableInput(t *testing.T) {
	const input = `{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","server":"local","tool":"inspect","input":{"values":[true,9223372036854775807,9223372036854775808.0,{"label":"fixture"}]}}]}]}}`
	edited, err := editHooks([]byte(input), false)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := editHooks(edited, true)
	if err != nil || string(removed) != input {
		t.Fatalf("valid MCP input changed after setup and removal: %s (%v)", removed, err)
	}
}

func TestPlanProjectSetupAcceptsTOMLFloatMCPInput(t *testing.T) {
	const input = `[[hooks.Stop]]
[[hooks.Stop.hooks]]
type = "mcp_tool"
server = "local"
tool = "inspect"
input = { metadata = { count = 9223372036854775808.0 } }
`
	_, err := (Adapter{}).PlanProjectSetup(func(name string) ([]byte, error) {
		if name == inlineFile {
			return []byte(input), nil
		}
		return nil, nil
	}, false)
	if err != nil {
		t.Fatal(err)
	}
}
