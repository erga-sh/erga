package repository

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/storage/gitstore"
)

func TestDiscover(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outer := filepath.Join(root, "outer")
	inner := filepath.Join(outer, "inner")
	start := filepath.Join(inner, "a", "b")
	other := filepath.Join(root, "other")
	for _, dir := range []string{start, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	outerErga := filepath.Join(outer, ".erga")
	innerErga := filepath.Join(inner, ".erga")
	for _, dir := range []string{outerErga, innerErga} {
		if _, err := gitstore.Init(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	relativeOuter, err := filepath.Rel(start, outerErga)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, start, override, want string
		overrideSet                 bool
	}{
		{name: "nested directory", start: start, want: innerErga},
		{name: "outer repository", start: outer, want: outerErga},
		{name: "absolute override", start: other, override: innerErga, overrideSet: true, want: innerErga},
		{name: "relative override wins", start: start, override: relativeOuter, overrideSet: true, want: outerErga},
		{name: "empty override", start: start, overrideSet: true},
		{name: "missing override", start: start, override: "missing", overrideSet: true},
		{name: "outside a repository", start: other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, err := Discover(t.Context(), tc.start, tc.override, tc.overrideSet)
			if tc.want == "" {
				if !errors.Is(err, storage.ErrRepositoryNotFound) || errors.Is(err, storage.ErrNotFound) {
					t.Fatalf("Discover error = %v, want ErrRepositoryNotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := repo.WorkTree().Path(); got != filepath.Join(tc.want, "work") {
				t.Errorf("work tree = %q, want %q", got, filepath.Join(tc.want, "work"))
			}
		})
	}
}
