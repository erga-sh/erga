package repository

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSessionCaptureRejectsUnexpectedWindowsACE(t *testing.T) {
	repo := sessionRepo(t)
	first := capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	normalized := filepath.Join(dir, first.ID, "normalized")

	owner, err := sessionUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := owner.String()
	setDACL := func(sddl string) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		err = windows.SetNamedSecurityInfo(normalized, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	setDACL("D:P(A;;FA;;;" + sid + ")(A;;FR;;;WD)")
	_, err = repo.CaptureSession(t.Context(), "codex", "../opaque-key", true,
		func(context.Context, string, io.Writer, io.Writer) error {
			t.Fatal("started reading the transcript with an insecure session directory")
			return nil
		})
	if !errors.Is(err, ErrSessionProtection) {
		t.Fatalf("capture with an extra DACL entry = %v", err)
	}
	setDACL("D:P(A;;FA;;;" + sid + ")")
	entries, err := repo.ListSessions(t.Context())
	if err != nil || len(entries) != 1 || entries[0].Revision != first.Revision || !entries[0].Available {
		t.Fatalf("previous capture after restoring DACL = %+v, %v", entries, err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("failed capture left files: %v, %v", files, err)
	}
}

func TestSessionObjectsDoNotInheritWindowsParentDACL(t *testing.T) {
	root := t.TempDir()
	user, err := sessionUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.String() + ")(A;OICI;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	repo, err := Init(t.Context(), root, InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate the empty sessions directory created by older releases.
	dir := filepath.Join(repo.Dir(), "sessions")
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := verifySessionPath(dir, true); !errors.Is(err, ErrSessionProtection) {
		t.Fatalf("legacy directory unexpectedly private: %v", err)
	}

	const absentID = "s_00000000000000000000000000"
	if removed, err := repo.RemoveSession(t.Context(), absentID); removed || !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("removing from the legacy empty catalog: removed=%v, err=%v", removed, err)
	}

	_, err = repo.CaptureSession(t.Context(), "codex", "private", true, func(ctx context.Context, id string, normalized, raw io.Writer) error {
		for _, writer := range []io.Writer{normalized, raw} {
			file := writer.(*sessionOutput).file
			info, err := file.Stat()
			if err != nil || info.Size() != 0 {
				t.Fatalf("unexpected temporary file state: %v, %v", info, err)
			}
			if err := verifySessionHandle(windows.Handle(file.Fd())); err != nil {
				t.Fatalf("temporary file inherited another principal's grant: %v", err)
			}
		}
		return normalize(repo.Root(), privateText, strings.NewReader("raw private data"))(ctx, id, normalized, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(filepath.Join(repo.Dir(), "sessions"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return verifySessionPath(path, entry.IsDir())
	})
	if err != nil {
		t.Fatal(err)
	}
}
