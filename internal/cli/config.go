package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/erga-sh/erga/internal/repository"
)

func runConfig(in invocation, args []string) error {
	flags := newCommandFlags("config")
	list := flags.Bool("list", false, "list stored settings")
	asJSON := flags.Bool("json", false, "print settings as JSON")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	n := flags.NArg()
	switch {
	case *list && n != 0:
		return usageError("config --list takes no positional arguments")
	case !*list && (n < 1 || n > 2):
		return usageError("config requires a key and accepts at most one value")
	case *asJSON && n == 2:
		return usageError("config --json requires a read or --list")
	}
	key := flags.Arg(0)
	if !*list {
		if err := repository.ValidateConfigKey(key); err != nil {
			return err
		}
	}

	dir, override, err := in.repositoryPaths()
	if err != nil {
		return err
	}
	ctx := context.Background()
	repo, err := repository.Discover(ctx, dir, override, in.ergaDirSet)
	if err != nil {
		return err
	}
	if *list {
		settings, err := repo.Config(ctx)
		if err != nil {
			return err
		}
		if *asJSON {
			return writeJSON(in.stdout, settings)
		}
		for _, key := range slices.Sorted(maps.Keys(settings)) {
			if _, err := fmt.Fprintf(in.stdout, "%s=%s\n", key, settings[key]); err != nil {
				return err
			}
		}
		return nil
	}

	if n == 2 {
		return repo.SetConfig(ctx, key, flags.Arg(1))
	}
	value, found, err := repo.GetConfig(ctx, key)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("configuration key %q is unset", key)
	}
	if *asJSON {
		return writeJSON(in.stdout, struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}{key, value})
	}
	_, err = fmt.Fprintln(in.stdout, value)
	return err
}
