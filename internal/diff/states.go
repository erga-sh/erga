package diff

import (
	"context"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/storage"
)

// WriteStates writes the unified diff between two work tree states.
func WriteStates(ctx context.Context, w io.Writer, tree storage.WorkTree, from, to storage.State) error {
	changes, err := tree.Diff(ctx, from, to)
	if err != nil {
		return err
	}
	for _, c := range changes {
		var before, after []byte
		if c.Old.ID != "" {
			before, err = tree.ReadFile(ctx, from, c.SourcePath())
			if err != nil {
				return fmt.Errorf("read old version of %q: %w", c.SourcePath(), err)
			}
		}
		if c.New.ID != "" {
			after, err = tree.ReadFile(ctx, to, c.Path)
			if err != nil {
				return fmt.Errorf("read new version of %q: %w", c.Path, err)
			}
		}
		if err := Write(w, c, before, after); err != nil {
			return err
		}
	}
	return nil
}
