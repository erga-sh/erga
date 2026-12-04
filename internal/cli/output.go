package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

// Exit codes, as defined in spec/CLI.md.
const (
	ExitOK           = 0
	ExitFailure      = 1
	ExitUsage        = 2
	ExitNoRepository = 3
)

type usageError string

func (e usageError) Error() string { return string(e) }

func exitCode(err error) int {
	var usage usageError
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &usage), errors.Is(err, repository.ErrUnknownConfigKey):
		return ExitUsage
	case errors.Is(err, storage.ErrRepositoryNotFound):
		return ExitNoRepository
	default:
		return ExitFailure
	}
}

func reportError(stderr io.Writer, usage string, err error) int {
	code := exitCode(err)
	if err != nil {
		fmt.Fprintf(stderr, "erga: %v\n", err)
	}
	if code == ExitUsage {
		fmt.Fprintf(stderr, "usage: %s\n", usage)
	}
	return code
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}
