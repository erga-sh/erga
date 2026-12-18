// Package codex imports local Codex rollouts.
package codex

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/erga-sh/erga/internal/agent"
)

const release = "0.174.0"

var (
	errProbe       = errors.New("could not probe codex version")
	errStore       = agent.CaptureDiagnostic("could not read codex session store")
	errRecordLimit = agent.CaptureDiagnostic("codex rollout record exceeds 4 MiB")
	errRollout     = agent.CaptureDiagnostic("invalid codex-rollout-jsonl/1 record")
	errFormat      = agent.CaptureDiagnostic("unsupported codex rollout format (supported: codex-rollout-jsonl/1)")
	errSource      = agent.CaptureDiagnostic("could not identify codex rollout")
	versionRE      = regexp.MustCompile(`^codex-cli ([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+-]+)?)(?:\s|$)`)
	uuidRE         = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	rolloutRE      = regexp.MustCompile(`^rollout-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-[0-9a-f-]{36}\.jsonl$`)
	dateRE         = regexp.MustCompile(`^[0-9]{4}/[0-9]{2}/[0-9]{2}$`)
)

// Adapter reads the verified single-file Codex rollout profile.
type Adapter struct{}

// Name returns the adapter id.
func (Adapter) Name() string { return "codex" }

// HookResponse returns the neutral Codex hook response.
func (Adapter) HookResponse() string { return "{}" }

// Launch reports that launching is unavailable in M2.
func (Adapter) Launch(context.Context, agent.Handoff) (agent.Command, error) {
	return agent.Command{}, agent.ErrNotSupported
}

// Detect probes the locally installed Codex CLI.
func (Adapter) Detect(ctx context.Context) (agent.Detection, error) {
	if err := ctx.Err(); err != nil {
		return agent.Detection{}, err
	}
	path, err := exec.LookPath("codex")
	if errors.Is(err, exec.ErrNotFound) {
		return agent.Detection{}, nil
	}
	if err != nil {
		return agent.Detection{}, errProbe
	}
	output, err := exec.CommandContext(ctx, path, "--version").Output()
	if ctx.Err() != nil {
		return agent.Detection{}, ctx.Err()
	}
	if err != nil {
		return agent.Detection{}, errProbe
	}
	d := agent.Detection{Installed: true, Capabilities: []string{"protocol"}}
	if m := versionRE.FindSubmatch(output); m != nil {
		d.Version = string(m[1])
	}
	home, err := codexHome()
	if err == nil {
		d.SessionStore = home
		d.Capabilities = append(d.Capabilities, "capture.import", "usage")
	}
	// capture.hook is release-specific; protocol is release-independent.
	switch {
	case d.Version != release:
		d.Unverified = append(d.Unverified, "capture.hook")
	case err == nil:
		d.Capabilities = append(d.Capabilities, "capture.hook")
	}
	return d, nil
}

func codexHome() (string, error) {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return "", errStore
		}
		home = filepath.Join(user, ".codex")
	}
	home, err := physicalDir(home)
	if err != nil {
		return "", errStore
	}
	dir, err := os.Open(home)
	if err != nil {
		return "", errStore
	}
	defer func() { _ = dir.Close() }()
	if _, err := dir.Readdirnames(1); err != nil && err != io.EOF {
		return "", errStore
	}
	return home, nil
}

func physicalDir(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", errSource
	}
	physical, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", errSource
	}
	info, err := os.Stat(physical)
	if err != nil || !info.IsDir() {
		return "", errSource
	}
	return physical, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// rolloutPath recognizes the two supported layouts relative to Codex home.
func rolloutPath(rel string) (archived bool, supported bool) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	name := parts[len(parts)-1]
	if !rolloutRE.MatchString(name) || !uuidRE.MatchString(name[len(name)-len(".jsonl")-36:len(name)-len(".jsonl")]) {
		return false, false
	}
	if len(parts) == 2 && parts[0] == "archived_sessions" {
		return true, true
	}
	return false, len(parts) == 5 && parts[0] == "sessions" && dateRE.MatchString(strings.Join(parts[1:4], "/"))
}

// Sessions lists project rollouts by descending start time.
func (Adapter) Sessions(ctx context.Context, project string) ([]agent.SessionRef, error) {
	home, err := codexHome()
	if err != nil {
		return nil, agent.ErrNotSupported
	}
	project, err = physicalDir(project)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, errStore
	}
	defer func() { _ = root.Close() }()
	var refs []agent.SessionRef
	var unidentified error
	if err := walkRollouts(ctx, root, func(rel string) error {
		meta, err := sourceMetadata(ctx, root, rel)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if unidentified == nil {
				unidentified = err
			}
			return nil
		}
		origin, err := physicalDir(meta.CWD)
		if err != nil || !within(project, origin) {
			return nil
		}
		ref := meta.ref(origin, filepath.Join(home, rel))
		if !uuidRE.MatchString(meta.ID) {
			// Keep the run's place in the order so --latest cannot fall back
			// past it, but never key or capture it.
			ref.Key, ref.VendorID, ref.Diagnostic = "", "", errSource
		}
		refs = append(refs, ref)
		return nil
	}); err != nil {
		return nil, err
	}
	if len(refs) == 0 && unidentified != nil {
		return nil, unidentified
	}
	slices.SortFunc(refs, func(a, b agent.SessionRef) int {
		if !a.StartedAt.Equal(b.StartedAt) {
			return b.StartedAt.Compare(a.StartedAt)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return refs, ctx.Err()
}

// walkRollouts enumerates plain rollout candidates without following links.
func walkRollouts(ctx context.Context, root *os.Root, visit func(string) error) error {
	for _, subtree := range []string{"sessions", "archived_sessions"} {
		info, err := root.Lstat(subtree)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return errStore
		}
		if !info.IsDir() {
			continue
		}
		err = fs.WalkDir(root.FS(), subtree, func(path string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil {
				return errStore
			}
			if entry.IsDir() || !entry.Type().IsRegular() {
				return nil
			}
			if !strings.HasPrefix(entry.Name(), "rollout-") {
				return nil
			}
			if strings.HasSuffix(path, ".jsonl.zst") {
				// Without readable metadata the archive cannot be associated
				// with this project. A plain sibling, when present, is preferred.
				return nil
			}
			if !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			return visit(filepath.FromSlash(path))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func matchesFilename(path, id string) bool {
	return strings.HasSuffix(filepath.Base(path), "-"+id+".jsonl")
}

// sourceIdentity reads only the fields needed for association and ordering.
// In particular, future and child rollouts can have a different source shape.
func sourceIdentity(ctx context.Context, root *os.Root, rel string) (metadataIdentity, error) {
	identity, err := sourceMetadata(ctx, root, rel)
	if err != nil {
		return metadataIdentity{}, err
	}
	if !uuidRE.MatchString(identity.ID) {
		return metadataIdentity{}, errRollout
	}
	return identity, nil
}

// sourceMetadata validates origin and start time but not the run identity.
func sourceMetadata(ctx context.Context, root *os.Root, rel string) (metadataIdentity, error) {
	line, err := sourceHeader(ctx, root, rel)
	if err != nil {
		return metadataIdentity{}, err
	}
	var e struct {
		Type    string         `json:"type"`
		Payload jsontext.Value `json:"payload"`
	}
	// The id is decoded separately so that a non-string id leaves the run
	// ordered but unidentified rather than unreadable.
	var meta struct {
		ID      jsontext.Value `json:"id"`
		CWD     string         `json:"cwd"`
		Started string         `json:"timestamp"`
	}
	if decode(line, &e) != nil || e.Type != "session_meta" || e.Payload.Kind() != '{' ||
		decode(e.Payload, &meta) != nil || !filepath.IsAbs(meta.CWD) {
		return metadataIdentity{}, errRollout
	}
	if _, err := parseTime(meta.Started); err != nil {
		return metadataIdentity{}, errRollout
	}
	identity := metadataIdentity{CWD: meta.CWD, Started: meta.Started}
	if meta.ID.Kind() == '"' && decode(meta.ID, &identity.ID) != nil {
		return metadataIdentity{}, errRollout
	}
	return identity, nil
}

func sourceHeader(ctx context.Context, root *os.Root, rel string) ([]byte, error) {
	f, after, err := openRegular(root, rel)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	line, err := readMetadataLine(ctx, bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	current, err := root.Lstat(rel)
	if err != nil || !os.SameFile(after, current) {
		return nil, errSource
	}
	return line, nil
}

func openRegular(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(rel)
	if err != nil || !before.Mode().IsRegular() {
		return nil, nil, errSource
	}
	f, err := root.OpenFile(rel, readFlags, 0)
	if err != nil {
		return nil, nil, errSource
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, nil, errSource
	}
	return f, after, nil
}

// SnapshotSource restricts reopening to the supported store layout.
func (Adapter) SnapshotSource(ref agent.SessionRef) (string, bool, error) {
	home, err := codexHome()
	if err != nil {
		return "", false, err
	}
	rel, err := filepath.Rel(home, ref.Source)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false, errSource
	}
	archived, ok := rolloutPath(rel)
	if !ok {
		return "", false, errFormat
	}
	return home, !archived, nil
}
