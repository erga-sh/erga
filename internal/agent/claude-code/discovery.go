package claudecode

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/erga-sh/erga/internal/agent"
)

func inspect(ctx context.Context, root *os.Root, filename string, ref agent.SessionRef) (time.Time, error) {
	before, err := root.Lstat(filename)
	if err != nil || !before.Mode().IsRegular() {
		return time.Time{}, errSource
	}
	f, err := root.OpenFile(filename, readFlags, 0)
	if err != nil {
		return time.Time{}, errSource
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return time.Time{}, errSource
	}
	if opened.Size() > maxSourceSize {
		return time.Time{}, errSize
	}
	snapshot := io.NewSectionReader(f, 0, opened.Size())
	p := parser{ref: ref}
	if err := p.read(ctx, snapshot); err != nil {
		return time.Time{}, err
	}
	after, err := root.Lstat(filename)
	if err != nil || !os.SameFile(opened, after) || after.Size() < opened.Size() ||
		after.Size() == opened.Size() && !after.ModTime().Equal(opened.ModTime()) {
		return time.Time{}, errSource
	}
	return p.start, nil
}
