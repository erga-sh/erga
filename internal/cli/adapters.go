package cli

import (
	"github.com/erga-sh/erga/internal/agent"
	claudecode "github.com/erga-sh/erga/internal/agent/claude-code"
	"github.com/erga-sh/erga/internal/agent/generic"
)

func builtinAdapters() (agent.Registry, error) {
	return agent.NewRegistry(claudecode.Adapter{}, generic.Adapter{})
}
