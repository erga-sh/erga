package cli

import (
	"context"
	"fmt"

	"github.com/erga-sh/erga/internal/repository"
)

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
