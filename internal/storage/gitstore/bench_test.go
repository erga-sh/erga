package gitstore

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// BenchmarkCommit1000Files measures staging and committing a work tree of
// 1,000 small files.
func BenchmarkCommit1000Files(b *testing.B) {
	for b.Loop() {
		b.StopTimer()
		r, err := Init(ctx, filepath.Join(b.TempDir(), ".erga"))
		if err != nil {
			b.Fatal(err)
		}
		w, err := r.DefaultWorkTree()
		if err != nil {
			b.Fatal(err)
		}
		for i := range 1000 {
			dir := filepath.Join(w.Path(), fmt.Sprintf("dir%02d", i%50))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file%04d.md", i)), []byte(fmt.Sprintf("content %d\n", i)), 0o644); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		if err := w.StageAll(ctx); err != nil {
			b.Fatal(err)
		}
		if _, err := w.Commit(ctx, storage.CommitRequest{Message: "1000 files", Author: testAuthor}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRead1000Commits measures reading back a history of 1,000
// commits, following first parents.
func BenchmarkRead1000Commits(b *testing.B) {
	r, err := Init(ctx, filepath.Join(b.TempDir(), ".erga"))
	if err != nil {
		b.Fatal(err)
	}
	w, err := r.DefaultWorkTree()
	if err != nil {
		b.Fatal(err)
	}
	var head storage.ID
	for i := range 1000 {
		c, err := w.Commit(ctx, storage.CommitRequest{
			Message: fmt.Sprintf("commit %d", i), Author: testAuthor, AllowEmpty: true,
			Metadata: metadata(storage.KindCheckpoint),
		})
		if err != nil {
			b.Fatal(err)
		}
		head = c.ID
	}
	for b.Loop() {
		fresh, err := Open(ctx, filepath.Dir(r.StorePath()))
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for id := head; id != ""; n++ {
			c, err := fresh.Commit(ctx, id)
			if err != nil {
				b.Fatal(err)
			}
			id = ""
			if len(c.Parents) > 0 {
				id = c.Parents[0]
			}
		}
		if n != 1000 {
			b.Fatalf("read %d commits", n)
		}
	}
}
