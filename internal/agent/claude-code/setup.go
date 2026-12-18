package claudecode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/agent"
)

const instructionFile = "CLAUDE.local.md"

// maxSettingsSize bounds the settings file that hook authorization reads.
const maxSettingsSize = 1 << 20

// HookSetupRequirement requires the release verified for SessionEnd dispatch.
func (Adapter) HookSetupRequirement(d agent.Detection) error {
	if d.Version != release {
		return fmt.Errorf("hook setup requires Claude Code %s", release)
	}
	return nil
}

// PlanProjectSetup edits CLAUDE.local.md and, unless the request is
// protocol-only, the local SessionEnd group. The caller checks the
// capability requirements before installing.
func (Adapter) PlanProjectSetup(read func(string) ([]byte, error), req agent.SetupRequest) ([]agent.SetupEdit, error) {
	remove := req.Remove
	instructions, err := read(instructionFile)
	if err != nil {
		return nil, err
	}
	protocol, err := agent.EditProtocol(instructions, remove)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", instructionFile, err)
	}
	protocolEdit := agent.SetupEdit{Path: instructionFile, After: protocol, Exclude: instructions == nil && protocol != nil}
	if req.ProtocolOnly {
		// The settings file is never read, so its contents and Git state
		// cannot affect protocol-only setup or removal.
		return []agent.SetupEdit{protocolEdit}, nil
	}
	settings, err := read(settingsFile)
	if err != nil {
		return nil, err
	}
	hooks, err := editSettings(settings, remove)
	if err != nil {
		return nil, err
	}
	if len(hooks) > maxSettingsSize {
		return nil, fmt.Errorf("%w: settings exceed %d bytes, the limit hook capture reads", errSettings, maxSettingsSize)
	}
	// The hook target must stay local. Marking every existing or written
	// settings file, including one removal deletes, lets the shared planner
	// reject a tracked target; on removal it adds no exclusion.
	return []agent.SetupEdit{
		protocolEdit,
		{Path: settingsFile, After: hooks, Exclude: hooks != nil || settings != nil},
	}, nil
}

// AuthorizeProjectHook requires erga's exact group for the payload's event in
// the project's own local settings. A user-level hook in another project
// finds no such group and captures nothing.
func (Adapter) AuthorizeProjectHook(ctx context.Context, project string, data []byte) bool {
	var payload struct {
		Event string `json:"hook_event_name"`
	}
	if ctx.Err() != nil || decodeObject(data, &payload) != nil || payload.Event != "SessionEnd" {
		return false
	}
	settings, err := readProjectSettings(project)
	if err != nil {
		return false
	}
	root, err := parseDocument(settings)
	if err != nil {
		return false
	}
	_, events, err := locateEvent(root, payload.Event)
	if err != nil || events == nil {
		return false
	}
	index, err := findReserved(events)
	return err == nil && index >= 0
}

// readProjectSettings reads a regular settings file inside the project
// without following links out of it.
func readProjectSettings(project string) ([]byte, error) {
	root, err := os.OpenRoot(project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	name := filepath.FromSlash(settingsFile)
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errSettings
	}
	f, err := root.OpenFile(name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil, errSettings
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSettingsSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSettingsSize {
		return nil, errors.New("settings too large")
	}
	return data, nil
}
