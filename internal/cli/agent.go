package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/spf13/pflag"
)

const agentUsage = "erga agent list [--json]\n       erga agent setup <agent> [--scope <project|user>] [--remove] [--dry-run | --yes]"

func runAgent(in invocation, args []string) error {
	if len(args) == 0 {
		return usageError("agent requires list or setup")
	}
	switch args[0] {
	case "-h", "--help":
		return pflag.ErrHelp
	case "list":
		return runAgentList(in, args[1:])
	case "setup":
		return runAgentSetup(in, args[1:])
	default:
		return usageError(fmt.Sprintf("unknown agent command %q", args[0]))
	}
}

type agentDetection struct {
	Name         string   `json:"name"`
	Installed    bool     `json:"installed"`
	Version      string   `json:"version"`
	SessionStore string   `json:"session_store"`
	Capabilities []string `json:"capabilities"`
}

func runAgentList(in invocation, args []string) error {
	flags := newCommandFlags("agent list")
	jsonOutput := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("agent list takes no arguments")
	}
	adapters, err := builtinAdapters()
	if err != nil {
		return err
	}
	rows, err := detectAgents(context.Background(), adapters)
	if err != nil {
		return err
	}
	if *jsonOutput {
		return writeJSON(in.stdout, rows)
	}
	for _, row := range rows {
		state := "not installed"
		if row.Installed {
			state = "installed"
		}
		if _, err := fmt.Fprintf(in.stdout, "%s\t%s\t%s\t%s\t%s\n", row.Name, state,
			cmp.Or(row.Version, "-"), cmp.Or(row.SessionStore, "-"), cmp.Or(strings.Join(row.Capabilities, ","), "-")); err != nil {
			return err
		}
	}
	return nil
}

func detectAgents(ctx context.Context, registry agent.Registry) ([]agentDetection, error) {
	adapters := registry.List()
	slices.SortFunc(adapters, func(a, b agent.Adapter) int { return strings.Compare(a.Name(), b.Name()) })
	rows := make([]agentDetection, 0, len(adapters))
	for _, adapter := range adapters {
		detected, err := adapter.Detect(ctx)
		if err != nil {
			return nil, fmt.Errorf("detect %s: %w", adapter.Name(), err)
		}
		capabilities := append([]string{}, detected.Capabilities...)
		slices.Sort(capabilities)
		rows = append(rows, agentDetection{
			Name: adapter.Name(), Installed: detected.Installed, Version: detected.Version,
			SessionStore: detected.SessionStore, Capabilities: slices.Compact(capabilities),
		})
	}
	return rows, nil
}
