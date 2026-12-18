package claudecode

import (
	"context"
	"io"
	"os"

	"github.com/erga-sh/erga/internal/agent"
)

// inspect validates one candidate. It returns the parser, whose start and
// elsewhere fields remain meaningful when the candidate is rejected.
func inspect(ctx context.Context, root *os.Root, filename string, ref agent.SessionRef) (*parser, error) {
	before, err := root.Lstat(filename)
	if err != nil || !before.Mode().IsRegular() {
		return &parser{}, errSource
	}
	f, err := root.OpenFile(filename, readFlags, 0)
	if err != nil {
		return &parser{}, errSource
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return &parser{}, errSource
	}
	if opened.Size() > maxSourceSize {
		return &parser{}, errSize
	}
	snapshot := io.NewSectionReader(f, 0, opened.Size())
	p := &parser{ref: ref}
	if err := p.read(ctx, snapshot); err != nil {
		return p, err
	}
	after, err := root.Lstat(filename)
	if err != nil || !os.SameFile(opened, after) || after.Size() < opened.Size() ||
		after.Size() == opened.Size() && !after.ModTime().Equal(opened.ModTime()) {
		return p, errSource
	}
	return p, nil
}
