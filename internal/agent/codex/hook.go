package codex

import (
	"context"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/agent"
)

// ResolveHook maps a validated local hook event to its rollout.
func (Adapter) ResolveHook(ctx context.Context, project string, data []byte) (agent.SessionRef, error) {
	if err := ctx.Err(); err != nil {
		return agent.SessionRef{}, err
	}
	var payload struct {
		Event      string `json:"hook_event_name"`
		ID         string `json:"session_id"`
		CWD        string `json:"cwd"`
		Transcript string `json:"transcript_path"`
		TurnID     string `json:"turn_id"`
		StopActive *bool  `json:"stop_hook_active"`
		Reason     string `json:"reason"`
	}
	if len(data) > 64<<10 || decode(data, &payload) != nil || !uuidRE.MatchString(payload.ID) ||
		!filepath.IsAbs(payload.CWD) || !filepath.IsAbs(payload.Transcript) {
		return agent.SessionRef{}, errSource
	}
	switch payload.Event {
	case "Stop":
		if payload.TurnID == "" || payload.StopActive == nil {
			return agent.SessionRef{}, errSource
		}
	case "SessionEnd":
		if payload.Reason != "other" {
			return agent.SessionRef{}, errSource
		}
	default:
		return agent.SessionRef{}, errSource
	}
	project, err := physicalDir(project)
	if err != nil {
		return agent.SessionRef{}, err
	}
	invocation, err := physicalDir(".")
	if err != nil {
		return agent.SessionRef{}, err
	}
	cwd, err := physicalDir(payload.CWD)
	if err != nil || !within(project, cwd) || !samePath(invocation, cwd) {
		return agent.SessionRef{}, errSource
	}
	home, err := codexHome()
	if err != nil {
		return agent.SessionRef{}, agent.ErrNotSupported
	}
	path, err := filepath.EvalSymlinks(payload.Transcript)
	if err != nil || !within(home, path) {
		return agent.SessionRef{}, errSource
	}
	rel, err := filepath.Rel(home, path)
	if err != nil {
		return agent.SessionRef{}, errSource
	}
	if _, ok := rolloutPath(rel); !ok {
		return agent.SessionRef{}, errFormat
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return agent.SessionRef{}, errStore
	}
	defer func() { _ = root.Close() }()
	line, err := sourceHeader(ctx, root, rel)
	if err != nil {
		return agent.SessionRef{}, err
	}
	meta, err := parseMetadata(line)
	if err != nil {
		return agent.SessionRef{}, err
	}
	if !meta.supported() {
		return agent.SessionRef{}, errFormat
	}
	origin, err := physicalDir(meta.CWD)
	if err != nil || !within(project, origin) || meta.ID != payload.ID || !matchesFilename(path, meta.ID) {
		return agent.SessionRef{}, errSource
	}
	return meta.ref(origin, path), nil
}

func samePath(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}
