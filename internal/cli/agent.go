package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/spf13/pflag"
)

const agentUsage = "erga agent list [--json]\n       erga agent setup <agent> [--scope <project|user>] [--protocol-only] [--remove] [--dry-run | --yes]"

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
	// CapabilityStatus has one member for every capability.
	CapabilityStatus map[string]string `json:"capability_status"`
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
	table := tabwriter.NewWriter(in.stdout, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		state := "not installed"
		if row.Installed {
			state = "installed"
		}
		groups := make([]string, 0, 3)
		for _, status := range []string{agent.Supported, agent.Unverified, agent.Unsupported} {
			var names []string
			for _, capability := range agent.Capabilities {
				if row.CapabilityStatus[capability] == status {
					names = append(names, capability)
				}
			}
			groups = append(groups, status+": "+cmp.Or(strings.Join(names, ","), "-"))
		}
		if _, err := fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", row.Name, state,
			cmp.Or(row.Version, "-"), cmp.Or(row.SessionStore, "-"), strings.Join(groups, "  ")); err != nil {
			return err
		}
	}
	return table.Flush()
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
		row := agentDetection{
			Name: adapter.Name(), Installed: detected.Installed, Version: detected.Version,
			SessionStore: detected.SessionStore, Capabilities: []string{},
			CapabilityStatus: make(map[string]string, len(agent.Capabilities)),
		}
		// agent.Capabilities is in ascending byte order, so the supported
		// list is sorted and distinct.
		for _, capability := range agent.Capabilities {
			status := detected.Status(capability)
			row.CapabilityStatus[capability] = status
			if status == agent.Supported {
				row.Capabilities = append(row.Capabilities, capability)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
