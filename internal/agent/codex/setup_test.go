package codex

import (
	"bytes"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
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
	}, agent.SetupRequest{})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHookSetupRequirement(t *testing.T) {
	if err := (Adapter{}).HookSetupRequirement(agent.Detection{Installed: true, Version: release}); err != nil {
		t.Fatalf("verified release rejected: %v", err)
	}
	for _, version := range []string{"0.175.0", ""} {
		if err := (Adapter{}).HookSetupRequirement(agent.Detection{Installed: true, Version: version}); err == nil {
			t.Fatalf("release %q accepted", version)
		}
	}
}

func TestPlanProjectSetupProtocolOnlyIgnoresHookConfiguration(t *testing.T) {
	// Hook files are never read, so malformed or unreadable hook
	// configuration neither blocks nor changes protocol-only setup.
	files := map[string][]byte{}
	read := func(name string) ([]byte, error) {
		if name == hooksFile || name == inlineFile {
			return nil, fs.ErrPermission
		}
		return files[name], nil
	}
	edits, err := (Adapter{}).PlanProjectSetup(read, agent.SetupRequest{ProtocolOnly: true})
	if err != nil || len(edits) != 1 || edits[0].Path != instructions || edits[0].Exclude ||
		!bytes.Contains(edits[0].After, []byte("<!-- erga:protocol begin version=1 -->")) {
		t.Fatalf("protocol-only setup = %+v, %v", edits, err)
	}
	files[override] = []byte("override\n")
	edits, err = (Adapter{}).PlanProjectSetup(read, agent.SetupRequest{ProtocolOnly: true})
	if err != nil || len(edits) != 1 || edits[0].Path != override {
		t.Fatalf("protocol-only setup with an override = %+v, %v", edits, err)
	}
	files[override] = edits[0].After
	edits, err = (Adapter{}).PlanProjectSetup(read, agent.SetupRequest{Remove: true, ProtocolOnly: true})
	if err != nil || len(edits) != 1 || edits[0].Path != override || string(edits[0].After) != "override\n" {
		t.Fatalf("protocol-only removal = %+v, %v", edits, err)
	}
}

func TestDetectCapabilityStatus(t *testing.T) {
	prepareFixture(t, "metadata")
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct {
		version string
		noStore bool
		want    map[string]string
	}{
		{release, false, map[string]string{"protocol": agent.Supported, "capture.hook": agent.Supported, "capture.import": agent.Supported, "usage": agent.Supported}},
		{"0.175.0", false, map[string]string{"protocol": agent.Supported, "capture.hook": agent.Unverified, "capture.import": agent.Supported, "usage": agent.Supported}},
		{release, true, map[string]string{"protocol": agent.Supported, "capture.hook": agent.Unsupported, "capture.import": agent.Unsupported, "usage": agent.Unsupported}},
		{"0.175.0", true, map[string]string{"protocol": agent.Supported, "capture.hook": agent.Unverified, "capture.import": agent.Unsupported, "usage": agent.Unsupported}},
	} {
		t.Setenv("ERGA_TEST_CODEX_VERSION", tc.version)
		if tc.noStore {
			t.Setenv("CODEX_HOME", missing)
		}
		d, err := (Adapter{}).Detect(t.Context())
		if err != nil || d.Version != tc.version {
			t.Fatalf("detect %s = %+v, %v", tc.version, d, err)
		}
		tc.want["launch"] = agent.Unsupported
		for capability, want := range tc.want {
			if got := d.Status(capability); got != want {
				t.Errorf("%s, no store %v: %s is %s, want %s", tc.version, tc.noStore, capability, got, want)
			}
		}
	}
}

func TestPlanProjectSetupRecoveryKeepsSelection(t *testing.T) {
	block, err := agent.EditProtocol(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, files := range []map[string][]byte{
		{instructions: block, override: []byte("override\n")},
		{instructions: block, override: block},
	} {
		read := func(name string) ([]byte, error) { return files[name], nil }
		for _, protocolOnly := range []bool{false, true} {
			_, err := (Adapter{}).PlanProjectSetup(read, agent.SetupRequest{ProtocolOnly: protocolOnly})
			if err == nil {
				t.Fatal("conflicting instruction files accepted")
			}
			// A full removal would also delete erga's hook entries, so a
			// protocol-only request recommends protocol-only removal.
			if got := strings.Contains(err.Error(), "--remove --protocol-only"); got != protocolOnly {
				t.Fatalf("protocol-only %v: %v", protocolOnly, err)
			}
		}
	}
}
