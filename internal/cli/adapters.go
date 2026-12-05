package cli

import (
	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/generic"
)

func builtinAdapters() (agent.Registry, error) {
	return agent.NewRegistry(generic.Adapter{})
}
