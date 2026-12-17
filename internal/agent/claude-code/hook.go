package claudecode

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/agent"
)

const maxHookPayload = 64 << 10

// ResolveHook validates a Stop or SessionEnd payload and resolves it to the
// same reference manual discovery returns. It never opens the transcript.
func (Adapter) ResolveHook(ctx context.Context, project string, data []byte) (agent.SessionRef, error) {
	if err := ctx.Err(); err != nil {
		return agent.SessionRef{}, err
	}
	var payload struct {
		Event      string `json:"hook_event_name"`
		ID         string `json:"session_id"`
		Transcript string `json:"transcript_path"`
		CWD        string `json:"cwd"`
	}
	if len(data) > maxHookPayload || decodeObject(data, &payload) != nil ||
		payload.Event != "SessionEnd" && payload.Event != "Stop" || !uuid.MatchString(payload.ID) ||
		!filepath.IsAbs(payload.Transcript) || filepath.Clean(payload.Transcript) != payload.Transcript ||
		!filepath.IsAbs(payload.CWD) {
		return agent.SessionRef{}, errSource
	}
	project, err := filepath.EvalSymlinks(project)
	if err != nil || !filepath.IsAbs(project) {
		return agent.SessionRef{}, errOrigin
	}
	cwd, err := filepath.EvalSymlinks(payload.CWD)
	if err != nil || !inProject(project, cwd) {
		return agent.SessionRef{}, errOrigin
	}
	store, err := sessionStore()
	if err != nil || store == "" {
		return agent.SessionRef{}, errSource
	}
	// The reported path must name the primary transcript for this session in
	// the project's folder. Its directory may be reached through a configured
	// link, but must resolve to that folder; the file itself is not a link.
	want := filepath.Join(store, projectFolder(project), payload.ID+".jsonl")
	dir, err := filepath.EvalSymlinks(filepath.Dir(payload.Transcript))
	if err != nil || filepath.Base(payload.Transcript) != filepath.Base(want) || !samePath(dir, filepath.Dir(want)) {
		return agent.SessionRef{}, errSource
	}
	info, err := os.Lstat(want)
	if err != nil || !info.Mode().IsRegular() {
		return agent.SessionRef{}, errSource
	}
	return reference(store, project, want, payload.ID), nil
}

// SnapshotSource restricts the core's reopen to the configured store. Claude
// Code appends to live transcripts.
func (Adapter) SnapshotSource(agent.SessionRef) (string, bool, error) {
	store, err := sessionStore()
	if err != nil || store == "" {
		return "", false, errSource
	}
	return store, true, nil
}

// decodeObject rejects duplicate names, invalid UTF-8, and trailing values.
func decodeObject(data []byte, target any) error {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))
	value, err := decoder.ReadValue()
	if err != nil {
		return err
	}
	if value.Kind() != '{' {
		return errSource
	}
	if err := json.Unmarshal(value, target); err != nil {
		return err
	}
	if _, err := decoder.ReadToken(); !errors.Is(err, io.EOF) {
		return errSource
	}
	return nil
}
