// Package generic defines the protocol-only adapter.
package generic

import (
	"context"
	"io"

	"github.com/erga-sh/erga/internal/agent"
)

// Adapter supplies the generic integration without probing a vendor tool.
type Adapter struct{}

var _ agent.Adapter = Adapter{}

// Name returns the stable generic adapter ID.
func (Adapter) Name() string { return "generic" }

// Detect reports the protocol-only integration as available.
func (Adapter) Detect(context.Context) (agent.Detection, error) {
	return agent.Detection{Installed: true, Capabilities: []string{"protocol"}}, nil
}

// Sessions reports that generic does not list sessions.
func (Adapter) Sessions(context.Context, string) ([]agent.SessionRef, error) {
	return nil, agent.ErrNotSupported
}

// ResolveHook reports that generic does not support capture hooks.
func (Adapter) ResolveHook(context.Context, string, []byte) (agent.SessionRef, error) {
	return agent.SessionRef{}, agent.ErrNotSupported
}

// Capture reports that generic does not capture sessions.
func (Adapter) Capture(context.Context, agent.SessionRef, string, io.Reader, io.Writer) error {
	return agent.ErrNotSupported
}

// Launch reports that generic does not launch agents.
func (Adapter) Launch(context.Context, agent.Handoff) (agent.Command, error) {
	return agent.Command{}, agent.ErrNotSupported
}
