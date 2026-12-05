package gitstore

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

func TestPackedRenameSizeReadsOnlyDeltaPrefix(t *testing.T) {
	// A REF_DELTA header followed by two size varints and an instruction
	// stream with an invalid checksum. Reading the full delta would fail.
	var pack bytes.Buffer
	pack.WriteByte(0xf0)
	pack.WriteByte(0x80)
	pack.WriteByte(0x20) // REF_DELTA with 65536 inflated bytes
	pack.Write(make([]byte, 20))
	writer := zlib.NewWriter(&pack)
	var delta [65536]byte
	n := binary.PutUvarint(delta[:], 500)
	binary.PutUvarint(delta[n:], 600)
	if _, err := writer.Write(delta[:]); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := pack.Bytes()
	raw[len(raw)-1] ^= 0xff

	size, err := packedBlobSize(bytes.NewReader(raw), 0)
	if err != nil || size != 600 {
		t.Fatalf("packed size = %d, %v, want 600 from the prefix alone", size, err)
	}
}

func TestDiffScoresRenamesFromPackedBlobs(t *testing.T) {
	r, w := newRepo(t)
	var shared strings.Builder
	for i := range 500 {
		fmt.Fprintf(&shared, "shared item %04d\n", i)
	}
	writeFile(t, w, "old.txt", shared.String()+"before\n")
	base := commitAll(t, w, "base")
	removeFile(t, w, "old.txt")
	writeFile(t, w, "new.txt", shared.String()+"after\n")
	head := commitAll(t, w, "head")

	store := r.StorePath()
	runGit(t, nil, "--git-dir", store, "repack", "-ad")
	packPaths, err := filepath.Glob(filepath.Join(store, "objects", "pack", "*.idx"))
	if err != nil || len(packPaths) != 1 {
		t.Fatalf("want one Git pack index, got %v, %v", packPaths, err)
	}
	verified := runGit(t, nil, "verify-pack", "-v", packPaths[0])
	var delta bool
	for line := range strings.SplitSeq(verified, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 7 && fields[1] == "blob" {
			delta = true
		}
	}
	if !delta {
		t.Fatal("expected Git to pack one candidate as a delta")
	}
	reopened, err := Open(ctx, r.dir)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := reopened.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	got, err := tree.Diff(ctx, commitState(base), commitState(head))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Change != storage.Renamed || got[0].OldPath != "old.txt" || got[0].Path != "new.txt" {
		t.Fatalf("packed diff = %+v, want old.txt renamed to new.txt", got)
	}
}
