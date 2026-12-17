// Package agent defines the vendor-neutral adapter contract.
package agent

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrNotSupported marks an operation unavailable for the detected installation.
var ErrNotSupported = errors.New("agent operation not supported")

// Transcript error classes are safe to report with the adapter name. Callers
// must not expose the wrapped error because it may contain private input.
var (
	ErrTranscriptFormat = errors.New("unsupported format")
	ErrTranscriptOrigin = errors.New("invalid origin")
	ErrTranscriptRecord = errors.New("invalid record")
	ErrTranscriptLimit  = errors.New("transcript exceeds capture limit")
)

// Adapter probes an installation and reads local sessions. Operations honor
// cancellation during local I/O and parsing. An error leaves no usable result.
// The core sets the hook worker's 150 ms deadline and the wrapper owns the
// 200 ms caller budget, both measured from the wrapper's start.
type Adapter interface {
	Name() string
	Detect(ctx context.Context) (Detection, error)
	// Sessions lists matching sessions by newest known start time, unknown
	// starts last, with ties in ascending key order.
	Sessions(ctx context.Context, project string) ([]SessionRef, error)
	// ResolveHook resolves metadata only. The core validates the source before opening it.
	ResolveHook(ctx context.Context, project string, payload []byte) (SessionRef, error)
	// Capture reads the supplied snapshot and streams normalized JSON Lines.
	// The core owns both streams, validates the result, and publishes it.
	Capture(ctx context.Context, ref SessionRef, id string, source io.Reader, normalized io.Writer) error
	// Launch returns ErrNotSupported for every M2 adapter.
	Launch(ctx context.Context, h Handoff) (Command, error)
}

// Detection describes the detected installation and its available capabilities.
// Missing installations return a zero Detection.
type Detection struct {
	Installed    bool
	Version      string
	SessionStore string
	Capabilities []string
}

// HookResponder supplies an adapter's fixed, neutral vendor response. It must
// be independent of the installation, payload, and capture result. Adapters
// that leave stdout empty need not implement it.
type HookResponder interface {
	HookResponse() string
}

// SnapshotSource lets an adapter restrict the core's reopen to its vendor store
// and distinguish files that may grow from closed sources.
type SnapshotSource interface {
	SnapshotSource(ref SessionRef) (store string, appendable bool, err error)
}

// CaptureDiagnostic is a content-free adapter error suitable for CLI output.
type CaptureDiagnostic string

func (e CaptureDiagnostic) Error() string { return string(e) }

// SessionRef identifies one run within an adapter and erga repository.
// Key is opaque. Project and Source are absolute paths. Sessions sets
// Diagnostic, with empty Key and VendorID, for an associated run whose start
// is known but whose identity is unusable. Such a ref is never captured.
type SessionRef struct {
	Key        string
	VendorID   string
	Project    string
	Source     string
	StartedAt  time.Time
	Diagnostic CaptureDiagnostic
}

// Captured is the core's result after publishing a validated capture.
type Captured struct {
	ID       string
	Revision string
	Changed  bool
}

// Handoff points to the caller's project and brief using absolute paths.
type Handoff struct {
	Project   string
	BriefPath string
}

// Command describes an executable, its arguments, and its working directory.
type Command struct {
	Path string
	Args []string
	Dir  string
}

// ProjectSetup plans adapter-owned project edits without writing any files.
type ProjectSetup interface {
	PlanProjectSetup(read func(string) ([]byte, error), remove bool) ([]SetupEdit, error)
}

// SetupEdit is a proposed project-relative file replacement. A nil After
// deletes the target. Exclude marks a newly generated local file.
type SetupEdit struct {
	Path    string
	After   []byte
	Exclude bool
}

// ProjectHookAuthorizer checks adapter-specific configuration at the
// independently discovered erga project before vendor data is opened.
type ProjectHookAuthorizer interface {
	AuthorizeProjectHook(ctx context.Context, ergaRoot string, payload []byte) bool
}
