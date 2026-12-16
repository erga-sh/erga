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

func captureSnapshot(ctx context.Context, adapter agent.Adapter, ref agent.SessionRef, project captureDirectory, id string, normalized, raw io.Writer, limit int64) error {
	root, rel, err := captureSourcePath(ctx, adapter, ref, project)
	if err != nil {
		return err
	}
	dir, err := root.open()
	if err != nil {
		return err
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
	openedRef := ref
	openedRef.Source = filepath.Join(root.path, rel)
	adapterErr := adapter.Capture(ctx, openedRef, id, source, normalized)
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

// captureDirectory ties a canonical path to the directory observed during
// validation. Subsequent source reads use a handle to that same directory.
type captureDirectory struct {
	path string
	info os.FileInfo
}

func verifyCaptureDirectory(path string) (captureDirectory, error) {
	physical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return captureDirectory{}, errCaptureSource
	}
	root, err := os.OpenRoot(physical)
	if err != nil {
		return captureDirectory{}, errCaptureSource
	}
	defer func() { _ = root.Close() }()
	// Record the identity now. On Windows a path-based stat can defer
	// looking up the file ID until SameFile, after the path has changed.
	info, err := root.Stat(".")
	if err != nil || !info.IsDir() {
		return captureDirectory{}, errCaptureSource
	}
	return captureDirectory{path: physical, info: info}, nil
}

func (d captureDirectory) open() (*os.Root, error) {
	root, err := os.OpenRoot(d.path)
	if err != nil {
		return nil, errCaptureSource
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(d.info, info) {
		_ = root.Close()
		return nil, errCaptureSourceChanged
	}
	// Detect a symlink introduced in an ancestor while establishing the
	// recorded identity. Later lookups stay confined to the opened handle.
	physical, err := filepath.EvalSymlinks(d.path)
	if err != nil || !sameCapturePath(d.path, physical) {
		_ = root.Close()
		return nil, errCaptureSourceChanged
	}
	return root, nil
}

func captureSourcePath(ctx context.Context, adapter agent.Adapter, ref agent.SessionRef, project captureDirectory) (captureDirectory, string, error) {
	if !filepath.IsAbs(ref.Source) {
		return captureDirectory{}, "", errCaptureSource
	}
	source, err := filepath.EvalSymlinks(ref.Source)
	if err != nil {
		return captureDirectory{}, "", errCaptureSource
	}
	if rel, ok := captureRelativePath(project.path, source); ok {
		return project, rel, nil
	}
	detection, err := adapter.Detect(ctx)
	if err != nil || !filepath.IsAbs(detection.SessionStore) {
		return captureDirectory{}, "", errCaptureSource
	}
	store, err := verifyCaptureDirectory(detection.SessionStore)
	if err != nil {
		return captureDirectory{}, "", err
	}
	source, err = filepath.EvalSymlinks(ref.Source)
	if err != nil {
		return captureDirectory{}, "", errCaptureSource
	}
	if rel, ok := captureRelativePath(store.path, source); ok {
		return store, rel, nil
	}
	return captureDirectory{}, "", errCaptureSource
}

type captureSourceReader struct {
	ctx      context.Context
	snapshot *io.SectionReader
	raw      io.Writer
	err      error
}

// ReadAt lets an adapter inspect metadata in the same bounded snapshot before
// emitting its header. Raw retention is tied to the sequential pass.
func (r *captureSourceReader) ReadAt(p []byte, offset int64) (int, error) {
	if r.err != nil {
		return 0, r.err
	}
	if err := r.ctx.Err(); err != nil {
		r.err = err
		return 0, err
	}
	n, err := r.snapshot.ReadAt(p, offset)
	if errors.Is(err, io.EOF) && offset+int64(n) < r.snapshot.Size() {
		r.err = errCaptureSourceChanged
		return n, r.err
	}
	if err != nil && !errors.Is(err, io.EOF) {
		r.err = errCaptureSource
		return n, r.err
	}
	return n, err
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
