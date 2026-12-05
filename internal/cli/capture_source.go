package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/agent"
)

const manualCaptureSourceLimit = 512 << 20

var (
	errCaptureSource        = errors.New("could not verify or read session source")
	errCaptureSourceChanged = errors.New("session source changed during capture")
	errCaptureSourceLimit   = errors.New("session source exceeds limit")
)

func captureSnapshot(ctx context.Context, adapter agent.Adapter, ref agent.SessionRef, id string, normalized, raw io.Writer, limit int64) error {
	root, rel, err := captureSourcePath(ctx, adapter, ref)
	if err != nil {
		return err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return errCaptureSource
	}
	defer func() { _ = dir.Close() }()
	before, err := dir.Stat(rel)
	if err != nil || !before.Mode().IsRegular() {
		return errCaptureSource
	}
	f, err := dir.OpenFile(rel, captureReadFlags, 0)
	if err != nil {
		return errCaptureSource
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return errCaptureSourceChanged
	}
	if opened.Size() > limit {
		return fmt.Errorf("%w of %d MiB", errCaptureSourceLimit, limit>>20)
	}
	snapshot := io.NewSectionReader(f, 0, opened.Size())
	source := &captureSourceReader{ctx: ctx, snapshot: snapshot, raw: raw}
	adapterErr := adapter.Capture(ctx, ref, id, source, normalized)
	if source.err != nil {
		return source.err
	}
	if adapterErr != nil {
		return adapterErr
	}
	if raw != nil {
		// Retain the entire selected prefix, even if the adapter skipped a tail.
		if _, err := io.Copy(io.Discard, source); err != nil {
			return err
		}
	}

	// A later append belongs to a later capture. Detect observed replacement,
	// truncation and same-length rewrites before publication.
	after, err := f.Stat()
	if err != nil || after.Size() < opened.Size() ||
		(after.Size() == opened.Size() && !after.ModTime().Equal(opened.ModTime())) {
		return errCaptureSourceChanged
	}
	current, err := os.Stat(ref.Source)
	if err != nil || !os.SameFile(opened, current) {
		return errCaptureSourceChanged
	}
	return ctx.Err()
}

func captureSourcePath(ctx context.Context, adapter agent.Adapter, ref agent.SessionRef) (root, rel string, err error) {
	if !filepath.IsAbs(ref.Source) {
		return "", "", errCaptureSource
	}
	source, err := filepath.EvalSymlinks(ref.Source)
	if err != nil {
		return "", "", errCaptureSource
	}
	if rel, ok := captureRelativePath(ref.Project, source); ok {
		return ref.Project, rel, nil
	}
	detection, err := adapter.Detect(ctx)
	if err != nil || !filepath.IsAbs(detection.SessionStore) {
		return "", "", errCaptureSource
	}
	store, err := changeDir("", detection.SessionStore)
	if err != nil {
		return "", "", errCaptureSource
	}
	if rel, ok := captureRelativePath(store, source); ok {
		return store, rel, nil
	}
	return "", "", errCaptureSource
}

type captureSourceReader struct {
	ctx      context.Context
	snapshot *io.SectionReader
	raw      io.Writer
	err      error
}

func (r *captureSourceReader) Read(p []byte) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, err
	}
	n, err := r.snapshot.Read(p)
	if errors.Is(err, io.EOF) {
		position, seekErr := r.snapshot.Seek(0, io.SeekCurrent)
		if seekErr != nil || position < r.snapshot.Size() {
			r.err = errCaptureSourceChanged
			return n, r.err
		}
	} else if err != nil {
		r.err = errCaptureSource
		return n, r.err
	}
	if r.raw != nil && n > 0 {
		written, writeErr := r.raw.Write(p[:n])
		if writeErr != nil || written != n {
			r.err = errors.New("could not write retained raw snapshot")
			return 0, r.err
		}
	}
	return n, err
}
