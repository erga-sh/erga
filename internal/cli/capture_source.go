package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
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
	root, rel, appendable, err := captureSourcePath(ctx, adapter, ref, project)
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
	source := &captureSourceReader{ctx: ctx, snapshot: snapshot, raw: raw, digest: sha256.New()}
	openedRef := ref
	openedRef.Source = filepath.Join(root.path, rel)
	adapterErr := adapter.Capture(ctx, openedRef, id, source, normalized)
	if source.err != nil {
		return source.err
	}
	if adapterErr != nil {
		return adapterErr
	}
	// Complete the selected prefix for the digest and optional raw copy.
	if _, err := io.Copy(io.Discard, source); err != nil {
		return err
	}
	verification := sha256.New()
	reread := &captureSourceReader{ctx: ctx, snapshot: io.NewSectionReader(f, 0, opened.Size())}
	if _, err := io.Copy(verification, reread); err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil || after.Size() < opened.Size() || !appendable && after.Size() != opened.Size() ||
		!bytes.Equal(source.digest.Sum(nil), verification.Sum(nil)) {
		return errCaptureSourceChanged
	}
	physical, err := filepath.EvalSymlinks(ref.Source)
	if err != nil || !sameCapturePath(physical, filepath.Join(root.path, rel)) {
		return errCaptureSourceChanged
	}
	current, err := os.Lstat(physical)
	if err != nil || !os.SameFile(opened, current) || current.Size() < opened.Size() || !appendable && current.Size() != opened.Size() {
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

func captureSourcePath(ctx context.Context, adapter agent.Adapter, ref agent.SessionRef, project captureDirectory) (captureDirectory, string, bool, error) {
	if !filepath.IsAbs(ref.Source) {
		return captureDirectory{}, "", false, errCaptureSource
	}
	if policy, ok := adapter.(agent.SnapshotSource); ok {
		storePath, appendable, err := policy.SnapshotSource(ref)
		if err != nil {
			return captureDirectory{}, "", false, err
		}
		store, err := verifyCaptureDirectory(storePath)
		if err != nil {
			return captureDirectory{}, "", false, err
		}
		source, err := filepath.EvalSymlinks(ref.Source)
		if err != nil || !sameCapturePath(source, ref.Source) {
			return captureDirectory{}, "", false, errCaptureSource
		}
		if rel, ok := captureRelativePath(store.path, source); ok {
			return store, rel, appendable, nil
		}
		return captureDirectory{}, "", false, errCaptureSource
	}
	source, err := filepath.EvalSymlinks(ref.Source)
	if err != nil {
		return captureDirectory{}, "", false, errCaptureSource
	}
	if rel, ok := captureRelativePath(project.path, source); ok {
		return project, rel, true, nil
	}
	detection, err := adapter.Detect(ctx)
	if err != nil || !filepath.IsAbs(detection.SessionStore) {
		return captureDirectory{}, "", false, errCaptureSource
	}
	store, err := verifyCaptureDirectory(detection.SessionStore)
	if err != nil {
		return captureDirectory{}, "", false, err
	}
	source, err = filepath.EvalSymlinks(ref.Source)
	if err != nil {
		return captureDirectory{}, "", false, errCaptureSource
	}
	if rel, ok := captureRelativePath(store.path, source); ok {
		return store, rel, true, nil
	}
	return captureDirectory{}, "", false, errCaptureSource
}

type captureSourceReader struct {
	ctx      context.Context
	snapshot *io.SectionReader
	raw      io.Writer
	digest   hash.Hash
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
	if r.digest != nil {
		_, _ = r.digest.Write(p[:n])
	}
	return n, err
}
