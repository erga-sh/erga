package agenttest

import (
	"context"
	"io"

	"github.com/erga-sh/erga/internal/agent"
)

// Fake is a configurable adapter for tests. By default it is absent and
// supports no operations beyond detection.
type Fake struct {
	ID              string
	Response        string
	DetectFunc      func(context.Context) (agent.Detection, error)
	SessionsFunc    func(context.Context, string) ([]agent.SessionRef, error)
	ResolveHookFunc func(context.Context, string, []byte) (agent.SessionRef, error)
	CaptureFunc     func(context.Context, agent.SessionRef, string, io.Reader, io.Writer) error
	LaunchFunc      func(context.Context, agent.Handoff) (agent.Command, error)
}

var _ agent.Adapter = Fake{}

// Name returns the configured adapter ID.
func (f Fake) Name() string { return f.ID }

// HookResponse returns the configured neutral response.
func (f Fake) HookResponse() string { return f.Response }

// Detect calls the configured probe or reports an absent installation.
func (f Fake) Detect(ctx context.Context) (agent.Detection, error) {
	if f.DetectFunc != nil {
		return f.DetectFunc(ctx)
	}
	return agent.Detection{}, nil
}

// Sessions calls the configured discovery function.
func (f Fake) Sessions(ctx context.Context, project string) ([]agent.SessionRef, error) {
	if f.SessionsFunc != nil {
		return f.SessionsFunc(ctx, project)
	}
	return nil, agent.ErrNotSupported
}

// ResolveHook calls the configured hook resolver.
func (f Fake) ResolveHook(ctx context.Context, project string, payload []byte) (agent.SessionRef, error) {
	if f.ResolveHookFunc != nil {
		return f.ResolveHookFunc(ctx, project, payload)
	}
	return agent.SessionRef{}, agent.ErrNotSupported
}

// Capture calls the configured capture function.
func (f Fake) Capture(ctx context.Context, ref agent.SessionRef, id string, source io.Reader, normalized io.Writer) error {
	if f.CaptureFunc != nil {
		return f.CaptureFunc(ctx, ref, id, source, normalized)
	}
	return agent.ErrNotSupported
}

// Launch calls the configured launch function.
func (f Fake) Launch(ctx context.Context, h agent.Handoff) (agent.Command, error) {
	if f.LaunchFunc != nil {
		return f.LaunchFunc(ctx, h)
	}
	return agent.Command{}, agent.ErrNotSupported
}
