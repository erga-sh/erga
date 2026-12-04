package cli

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/erga-sh/erga/internal/repository"
)

func runInit(in invocation, args []string) error {
	flags := newCommandFlags("init")
	title := flags.String("title", "", "set the first task's title")
	noExclude := flags.Bool("no-exclude", false, "skip adding .erga/ to Git's exclude file")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return usageError("init accepts at most one path")
	}

	path := flags.Arg(0)
	if in.dir != "" && !filepath.IsAbs(path) {
		path = filepath.Join(in.dir, path)
	}
	opts := repository.InitOptions{
		NoExclude: *noExclude,
		Warn: func(err error) {
			fmt.Fprintf(in.stderr, "erga: warning: %v\n", err)
		},
	}
	if flags.Changed("title") {
		opts.Title = title
	}
	_, err := repository.Init(context.Background(), path, opts)
	return err
}
