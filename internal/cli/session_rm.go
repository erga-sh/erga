package cli

import (
	"context"
	"fmt"

	"github.com/erga-sh/erga/internal/repository"
	"github.com/spf13/pflag"
)

func runSessionCommand(in invocation, args []string) error {
	if len(args) == 0 {
		return usageError("session requires a subcommand")
	}
	switch args[0] {
	case "-h", "--help":
		return pflag.ErrHelp
	case "rm":
		return runSessionRemove(in, args[1:])
	default:
		return usageError(fmt.Sprintf("unknown session subcommand %q", args[0]))
	}
}

func runSessionRemove(in invocation, args []string) error {
	flags := newCommandFlags("session rm")
	jsonOut := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 || !repository.ValidSessionID(flags.Arg(0)) {
		return usageError("session rm requires one full erga session id")
	}

	id := flags.Arg(0)
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	// Catalog replacement is the success point, including if its final
	// directory sync fails.
	if removed, err := repo.RemoveSession(ctx, id); !removed {
		return fmt.Errorf("remove session %s: %w", id, err)
	}
	if *jsonOut {
		return writeJSON(in.stdout, struct {
			ID      string `json:"id"`
			Removed bool   `json:"removed"`
		}{ID: id, Removed: true})
	}
	_, err = fmt.Fprintln(in.stdout, "removed", id)
	return err
}
