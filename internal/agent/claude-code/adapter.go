// Package claudecode imports the supported Claude Code local transcript profile.
package claudecode

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/erga-sh/erga/internal/agent"
)

const (
	name          = "claude-code"
	release       = "2.1.332"
	vendorFormat  = "claude-code-jsonl/1"
	maxSourceSize = 512 << 20
)

var (
	errFormat = fmt.Errorf("%s: %w", name, agent.ErrTranscriptFormat)
	errOrigin = fmt.Errorf("%s: %w", name, agent.ErrTranscriptOrigin)
	errRecord = fmt.Errorf("%s: %w", name, agent.ErrTranscriptRecord)
	errSize   = fmt.Errorf("%s: %w", name, agent.ErrTranscriptLimit)
	errSource = errors.New("claude-code: could not read stable transcript")
	// errUnverifiedOrigin marks a newer run that may belong to the project but
	// did not start at its root. It names no path from the transcript.
	errUnverifiedOrigin = agent.CaptureDiagnostic("claude-code: newest run did not start at the project root")
	versionOutput       = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+) \(Claude Code\)$`)
	uuid                = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Adapter detects Claude Code and imports supported local primary transcripts.
type Adapter struct{}

var _ agent.Adapter = Adapter{}

// Name returns the stable CLI adapter ID.
func (Adapter) Name() string { return name }

// Detect probes the installation independently of any transcript's writer version.
func (Adapter) Detect(ctx context.Context) (agent.Detection, error) {
	if err := ctx.Err(); err != nil {
		return agent.Detection{}, err
	}
	executable, err := exec.LookPath("claude")
	if errors.Is(err, exec.ErrNotFound) {
		return agent.Detection{}, nil
	}
	if err != nil {
		return agent.Detection{}, errors.New("could not resolve claude executable")
	}
	output, err := exec.CommandContext(ctx, executable, "--version").Output()
	if err != nil {
		if ctx.Err() != nil {
			return agent.Detection{}, ctx.Err()
		}
		return agent.Detection{}, errors.New("claude version probe failed")
	}
	d := agent.Detection{Installed: true}
	if match := versionOutput.FindStringSubmatch(strings.TrimSpace(string(output))); match != nil {
		d.Version = match[1]
	}
	// protocol and capture.hook are release-specific; import and usage
	// depend only on the local store and each transcript's own profile.
	verified := d.Version == release
	if verified {
		d.Capabilities = append(d.Capabilities, "protocol")
	} else {
		d.Unverified = append(d.Unverified, "protocol")
	}
	store, err := sessionStore()
	if err != nil {
		return agent.Detection{}, err
	}
	if store != "" {
		d.SessionStore = store
		d.Capabilities = append(d.Capabilities, "capture.import", "usage")
	}
	switch {
	case !verified:
		d.Unverified = append(d.Unverified, "capture.hook")
	case store != "":
		d.Capabilities = append(d.Capabilities, "capture.hook")
	}
	return d, nil
}

// Launch is deferred to M3.
func (Adapter) Launch(context.Context, agent.Handoff) (agent.Command, error) {
	return agent.Command{}, agent.ErrNotSupported
}

func sessionStore() (string, error) {
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", nil
		}
		config = filepath.Join(home, ".claude")
	}
	path, err := filepath.Abs(filepath.Join(config, "projects"))
	if err != nil {
		return "", errSource
	}
	path, err = filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errSource
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errSource
	}
	return path, nil
}

// projectFolder mirrors the 2.1.332 local writer's project key. The regular
// expression and hash in that release operate on UTF-16 code units.
func projectFolder(project string) string {
	var folder strings.Builder
	var hash int32
	for _, unit := range utf16.Encode([]rune(project)) {
		hash = 31*hash + int32(unit)
		if unit >= 'a' && unit <= 'z' || unit >= 'A' && unit <= 'Z' || unit >= '0' && unit <= '9' {
			folder.WriteByte(byte(unit))
		} else {
			folder.WriteByte('-')
		}
	}
	key := folder.String()
	if len(key) <= 200 {
		return key
	}
	number := int64(hash)
	if number < 0 {
		number = -number
	}
	return key[:200] + "-" + strconv.FormatInt(number, 36)
}

func reference(store, project, source, id string) agent.SessionRef {
	// The JSON tuple preserves the boundary between the store and the UUID.
	key, _ := json.Marshal([2]string{store, id})
	return agent.SessionRef{Key: string(key), Project: project, Source: source, VendorID: id}
}

// Sessions lists primary candidates in the project's Claude Code directory.
// A run that started in another directory belongs to a project whose key
// collides with this one and is skipped. Any other rejected candidate stays
// listed so that it cannot hide a valid one or be passed over by newest-first
// selection. Capture reports the rejection.
func (a Adapter) Sessions(ctx context.Context, project string) ([]agent.SessionRef, error) {
	d, err := a.Detect(ctx)
	if err != nil {
		return nil, err
	}
	if d.SessionStore == "" {
		return nil, agent.ErrNotSupported
	}
	project, err = filepath.EvalSymlinks(project)
	if err != nil || !filepath.IsAbs(project) {
		return nil, errOrigin
	}
	store, err := os.OpenRoot(d.SessionStore)
	if err != nil {
		return nil, errSource
	}
	defer func() { _ = store.Close() }()
	folder := projectFolder(project)
	info, err := store.Lstat(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errOrigin
	}
	root, err := store.OpenRoot(folder)
	if err != nil {
		return nil, errSource
	}
	defer func() { _ = root.Close() }()
	observed, err := root.Stat(".")
	if err != nil || !os.SameFile(info, observed) {
		return nil, errSource
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, errSource
	}
	defer func() { _ = dir.Close() }()
	var refs []agent.SessionRef
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := dir.ReadDir(128)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errSource
		}
		for _, entry := range entries {
			filename := entry.Name()
			id, ok := strings.CutSuffix(filename, ".jsonl")
			if !ok || !uuid.MatchString(id) {
				continue
			}
			ref := reference(d.SessionStore, project, filepath.Join(d.SessionStore, folder, filename), id)
			p, err := inspect(ctx, root, filename, ref)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if p.elsewhere != "" {
				// A run that started in another existing directory belongs to
				// another project. Any other origin, such as one that names the
				// project through a symlink or a case variant, or that no
				// longer names a directory, is not associated either, but it
				// may be a newer run of this project. Keep its place without
				// an identity so --latest cannot fall back past it.
				if otherDirectory(p.elsewhere, project) {
					continue
				}
				ref.Key, ref.VendorID, ref.Diagnostic = "", "", errUnverifiedOrigin
			}
			start := p.start
			if err != nil && start.IsZero() {
				// Keep a rejected run selectable so that capture reports it.
				// Without a readable start, its modification time, which is
				// no earlier than an unmodified run's start, orders it.
				info, err := entry.Info()
				if err != nil {
					return nil, errSource
				}
				start = info.ModTime()
			}
			ref.StartedAt = start
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, func(a, b agent.SessionRef) int {
		if a.StartedAt.IsZero() != b.StartedAt.IsZero() {
			if a.StartedAt.IsZero() {
				return 1
			}
			return -1
		}
		if order := b.StartedAt.Compare(a.StartedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return refs, nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// otherDirectory reports whether origin is an existing directory that is not
// the project root. It follows symlinks and compares filesystem identity, so
// an alias or a case variant of the root is not another directory.
func otherDirectory(origin, project string) bool {
	a, err := os.Stat(origin)
	if err != nil || !a.IsDir() {
		return false
	}
	b, err := os.Stat(project)
	return err == nil && !os.SameFile(a, b)
}
