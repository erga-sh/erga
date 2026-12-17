package codex

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/erga-sh/erga/internal/agent"
)

// AuthorizeProjectHook requires the resolved project to own a matching hook.
// The fixed command and the vendor payload do not identify their config layer.
func (Adapter) AuthorizeProjectHook(ctx context.Context, project string, data []byte) bool {
	var payload struct {
		Event string `json:"hook_event_name"`
	}
	if ctx.Err() != nil || decode(data, &payload) != nil || !slices.Contains(hookEvents, payload.Event) {
		return false
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	parent := filepath.Dir(hooksFile)
	info, err := root.Lstat(parent)
	if err != nil || !info.IsDir() {
		return false
	}
	dir, err := root.OpenRoot(parent)
	if err != nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	pinned, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, pinned) {
		return false
	}
	name := filepath.Base(hooksFile)
	f, opened, err := openRegular(dir, name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	config, err := io.ReadAll(f)
	if err != nil || ctx.Err() != nil {
		return false
	}
	current, err := root.Lstat(hooksFile)
	if err != nil || !os.SameFile(current, opened) || current.Size() != opened.Size() ||
		!current.ModTime().Equal(opened.ModTime()) {
		return false
	}
	tree, err := parseHooks(config)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(tree.groups[payload.Event], func(group jsonEntry) bool {
		return exactGroup(config[group.start:group.end])
	})
}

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
	if err := walkRollouts(ctx, root, func(candidate string) error {
		if candidate == rel || !matchesFilename(candidate, meta.ID) {
			return nil
		}
		other, err := sourceIdentity(ctx, root, candidate)
		if err != nil {
			return err
		}
		if other.ID == meta.ID {
			otherOrigin, err := physicalDir(other.CWD)
			if err == nil && within(project, otherOrigin) {
				return errSource
			}
		}
		return nil
	}); err != nil {
		return agent.SessionRef{}, err
	}
	return meta.ref(origin, path), nil
}

func samePath(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && rel == "."
}
