package repository

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkSessionRevisionRead isolates the streaming cost of SHA-256 on
// warm local files. It excludes JSON decoding and repository operations.
// Run with go test ./internal/repository -run '^$' -bench BenchmarkSessionRevisionRead.
func BenchmarkSessionRevisionRead(b *testing.B) {
	for _, size := range []int{2 << 20, maxSessionBytes - (1 << 20)} {
		b.Run(fmt.Sprintf("%dMiB", size>>20), func(b *testing.B) {
			file, expected := makeBenchmarkRevision(b, size)
			for _, name := range []string{"read", "sha256"} {
				b.Run(name, func(b *testing.B) {
					hash := sha256.New()
					// Use the same buffered read loop for both cases and
					// avoid io.Copy fast paths on the file and io.Discard.
					dst := struct{ io.Writer }{io.Discard}
					if name == "sha256" {
						dst.Writer = hash
					}
					buf := make([]byte, 128<<10)
					b.SetBytes(int64(size))
					b.ReportAllocs()
					for b.Loop() {
						if _, err := file.Seek(0, io.SeekStart); err != nil {
							b.Fatal(err)
						}
						n, err := io.CopyBuffer(dst, struct{ io.Reader }{file}, buf)
						if err != nil || n != int64(size) {
							b.Fatalf("read %d bytes: %v", n, err)
						}
						if name == "sha256" {
							if !bytes.Equal(hash.Sum(nil), expected) {
								b.Fatal("digest mismatch")
							}
							hash.Reset()
						}
					}
				})
			}
		})
	}
}

func makeBenchmarkRevision(b *testing.B, size int) (*os.File, []byte) {
	b.Helper()
	file, err := os.Create(filepath.Join(b.TempDir(), "revision.jsonl"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := file.Close(); err != nil {
			b.Error(err)
		}
	})
	hash := sha256.New()
	writer := io.MultiWriter(file, hash)
	write := func(s string) {
		if _, err := io.WriteString(writer, s); err != nil {
			b.Fatal(err)
		}
	}
	const header = `{"type":"session","version":"0.1","id":"s_01JD6X4A1B2C3D4E5F6G7H8J9K","agent":"codex","vendor_format":"synthetic","project":"/work/project"}` + "\n"
	const suffix = "\"}\n"
	write(header)

	text := strings.Repeat("x", 1<<20)
	remaining := size - len(header)
	records := size >> 20
	for seq := 1; seq <= records; seq++ {
		length := remaining / (records - seq + 1)
		prefix := fmt.Sprintf(`{"type":"event","seq":%d,"kind":"note","text":"`, seq)
		write(prefix)
		write(text[:length-len(prefix)-len(suffix)])
		write(suffix)
		remaining -= length
	}
	return file, hash.Sum(nil)
}
