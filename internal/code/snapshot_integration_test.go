package code

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func takeSnapshot(t *testing.T, root string) string {
	t.Helper()
	ref, err := discover(t, root, "").snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref, "refs/erga/") {
		t.Fatalf("snapshot ref = %q", ref)
	}
	return ref
}

func TestSnapshotPreservesCheckout(t *testing.T) {
	root := initCode(t)
	commitFile(t, root)
	makeFile(t, filepath.Join(root, ".gitignore"), "ignored\n")
	makeFile(t, filepath.Join(root, "deleted"), "at HEAD")
	git(t, root, "add", ".gitignore", "deleted")
	git(t, root, "commit", "-m", "baseline")

	makeFile(t, filepath.Join(root, "tracked"), "staged")
	git(t, root, "add", "tracked")
	git(t, root, "update-index", "--chmod=+x", "tracked")
	git(t, root, "config", "core.filemode", "false")
	git(t, root, "config", "core.autocrlf", "true")
	makeFile(t, filepath.Join(root, "tracked"), "unstaged\r\n")
	git(t, root, "rm", "deleted")
	work := map[string]string{
		"tracked": "unstaged\r\n", "deleted": "untracked replacement",
		"with spaces": "untracked", "ignored": "ignored", "intent": "intent to add",
		".gitignore": "ignored\n",
	}
	for name, content := range work {
		makeFile(t, filepath.Join(root, name), content)
	}
	git(t, root, "add", "-N", "intent")

	head := git(t, root, "rev-parse", "HEAD")
	branch := git(t, root, "symbolic-ref", "HEAD")
	branches := git(t, root, "for-each-ref", "refs/heads")
	status := snapshotStatus(t, root)
	index := readSnapshotIndex(t, root)
	ref := takeSnapshot(t, root)

	if got := git(t, root, "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD changed to %s", got)
	}
	if got := git(t, root, "symbolic-ref", "HEAD"); got != branch {
		t.Fatalf("HEAD branch changed to %s", got)
	}
	if got := git(t, root, "for-each-ref", "refs/heads"); got != branches {
		t.Fatalf("branches changed to %s", got)
	}
	if got := snapshotStatus(t, root); got != status {
		t.Fatalf("status changed from %q to %q", status, got)
	}
	if !bytes.Equal(index, readSnapshotIndex(t, root)) {
		t.Fatal("index bytes changed")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(work)+1 { // .git plus the fixture files
		t.Fatalf("worktree paths changed: %v", entries)
	}
	for name, want := range work {
		got, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(got) != want {
			t.Fatalf("worktree %s changed to %q (%v)", name, got, err)
		}
	}

	// These are the inputs a future restore would use for the index and
	// worktree independently. No restore is performed against the checkout.
	expectSnapshotBlob(t, root, ref+"^:tracked", "staged")
	expectSnapshotBlob(t, root, ref+":tracked", "unstaged")
	if got := git(t, root, "cat-file", "-s", ref+":tracked"); got != "9" {
		t.Fatalf("expected Git-normalized LF blob, size = %s", got)
	}
	for _, revision := range []string{ref, ref + "^"} {
		if got := git(t, root, "ls-tree", revision, "tracked"); !strings.HasPrefix(got, "100755 blob ") {
			t.Fatalf("Git index executable mode was lost: %s", got)
		}
	}
	expectSnapshotBlob(t, root, ref+":deleted", "untracked replacement")
	expectSnapshotBlob(t, root, ref+":with spaces", "untracked")
	expectSnapshotBlob(t, root, ref+":intent", "intent to add")
	if got := git(t, root, "ls-tree", "-r", "--name-only", ref+"^"); got != ".gitignore\ntracked" {
		t.Fatalf("staged tree paths = %q", got)
	}
	if got := git(t, root, "ls-tree", ref, "ignored"); got != "" {
		t.Fatalf("ignored file captured: %s", got)
	}

	// Reconstruct both layers using Git in a disposable checkout. A
	// worktree reset installs the combined tree before read-tree installs
	// the staged tree into the probe index.
	probe := filepath.Join(t.TempDir(), "restore probe")
	git(t, root, "clone", "--no-local", root, probe)
	git(t, probe, "fetch", root, ref)
	git(t, probe, "read-tree", "--reset", "-u", "FETCH_HEAD")
	git(t, probe, "read-tree", "FETCH_HEAD^")
	if got := git(t, probe, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all"); !strings.Contains(got, "MM tracked") || !strings.Contains(got, "?? deleted") {
		t.Fatalf("reconstructed status = %q", got)
	}
}

func snapshotStatus(t *testing.T, root string) string {
	t.Helper()
	repo := discover(t, root, "")
	out, err := repo.git.run(t.Context(), "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func readSnapshotIndex(t *testing.T, root string) []byte {
	t.Helper()
	path := git(t, root, "rev-parse", "--path-format=absolute", "--git-path", "index")
	index, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return index
}

func expectSnapshotBlob(t *testing.T, root, object, want string) {
	t.Helper()
	if got := git(t, root, "cat-file", "blob", object); got != want {
		t.Fatalf("%s = %q, want %q", object, got, want)
	}
}

func TestSnapshotNeverWritesErgaContents(t *testing.T) {
	for _, exclude := range []bool{false, true} {
		name := "no-exclude"
		if exclude {
			name = "info-exclude"
		}
		t.Run(name, func(t *testing.T) {
			root := initCode(t)
			commitFile(t, root)
			if exclude {
				if err := discover(t, root, "").ExcludeErga(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			untracked := ".erga/sessions/untracked.jsonl"
			staged := "task/.erga/sessions/force-added.jsonl"
			makeFile(t, filepath.Join(root, staged), "already staged by the user")
			git(t, root, "add", "-f", "--", staged)
			git(t, root, "commit", "-m", "user committed a transcript")
			makeFile(t, filepath.Join(root, staged), "another version staged by the user")
			git(t, root, "add", "-f", "--", staged)
			makeFile(t, filepath.Join(root, staged), "private unstaged transcript")
			makeFile(t, filepath.Join(root, untracked), "private new transcript")
			makeFile(t, filepath.Join(root, ".ERGA", "sessions", "case.jsonl"), "private case variant")
			visible := git(t, root, "ls-files", "--others", "--exclude-standard")
			if strings.Contains(visible, untracked) == exclude {
				t.Fatalf("unexpected visibility for %s: %q", untracked, visible)
			}
			// Include unreachable objects. An exclusion applied after git add
			// could give a clean tree while still leaking a transcript blob.
			objects := func() []string {
				return strings.Fields(git(t, root, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)"))
			}
			ref := takeSnapshot(t, root)
			for _, oid := range objects() {
				kind := git(t, root, "cat-file", "-t", oid)
				if kind == "blob" {
					content := git(t, root, "cat-file", "blob", oid)
					if strings.HasPrefix(content, "private ") {
						t.Fatalf("private content reached object store in %s", oid)
					}
				}
			}
			if got := git(t, root, "rev-list", "--objects", ref); strings.Contains(strings.ToLower(got), ".erga") {
				t.Fatalf("snapshot reaches a reserved path: %s", got)
			}
		})
	}
}

func TestSnapshotUsesUserIgnoreAndAttributes(t *testing.T) {
	for _, source := range []string{"global", "system", "XDG defaults"} {
		t.Run(source, func(t *testing.T) {
			root := initCode(t)
			commitFile(t, root)
			git(t, root, "config", "core.autocrlf", "false")
			home := t.TempDir()
			xdg := filepath.Join(home, "xdg config")
			global := filepath.Join(home, ".gitconfig")
			system := filepath.Join(home, "system.gitconfig")
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", xdg)
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			t.Setenv("GIT_CONFIG_SYSTEM", system)
			t.Setenv("GIT_CONFIG_NOSYSTEM", "0")

			ignoreFile := filepath.Join(xdg, "git", "ignore")
			attributesFile := filepath.Join(xdg, "git", "attributes")
			if source != "XDG defaults" {
				configFile := global
				if source == "system" {
					configFile = system
				}
				ignoreFile = filepath.Join(home, "custom ignore")
				attributesFile = filepath.Join(home, "custom attributes")
				git(t, root, "config", "--file", configFile, "core.excludesFile", "~/custom ignore")
				git(t, root, "config", "--file", configFile, "core.attributesFile", "~/custom attributes")
				git(t, root, "config", "--file", configFile, "filter.probe.required", "true")
				git(t, root, "config", "--file", configFile, "filter.probe.clean", "exit 17")
			}
			makeFile(t, ignoreFile, "secret.env\n")
			makeFile(t, attributesFile, "tracked text eol=lf filter=probe\n")
			makeFile(t, filepath.Join(root, "secret.env"), "API_TOKEN=fixture")
			makeFile(t, filepath.Join(root, "tracked"), "new\r\n")

			repo := discover(t, root, "")
			userEnv := []string{
				"HOME=" + home, "XDG_CONFIG_HOME=" + xdg, "GIT_CONFIG_GLOBAL=" + global,
				"GIT_CONFIG_SYSTEM=" + system, "GIT_CONFIG_NOSYSTEM=0",
			}
			if _, err := repo.git.runWithEnv(t.Context(), userEnv, "check-ignore", "--quiet", "secret.env"); err != nil {
				t.Fatalf("ordinary Git must ignore the fixture: %v", err)
			}
			oid := git(t, root, "hash-object", "--no-filters", "secret.env")
			ref := takeSnapshot(t, root)
			if got := git(t, root, "ls-tree", "-r", "--name-only", ref); got != "tracked" {
				t.Errorf("snapshot working paths = %q, want tracked", got)
			}
			all := strings.Fields(git(t, root, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)"))
			if slices.Contains(all, oid) {
				t.Error("globally ignored file was written to the object store")
			}
			content, err := repo.git.run(t.Context(), "cat-file", "blob", ref+":tracked")
			if err != nil || string(content) != "new\n" {
				t.Errorf("snapshot blob = %q (%v), want LF-normalized content", content, err)
			}
		})
	}
}

func TestSnapshotRefRetainsObjectsUntilDeleted(t *testing.T) {
	root := initCode(t)
	commitFile(t, root)
	makeFile(t, filepath.Join(root, "tracked"), "new content for gc")
	ref := takeSnapshot(t, root)
	objects := strings.Fields(git(t, root, "rev-parse", ref, ref+"^{tree}", ref+":tracked", ref+"^"))
	git(t, root, "prune", "--expire=now")
	git(t, root, "gc", "--prune=now")
	for _, oid := range objects {
		git(t, root, "cat-file", "-t", oid)
	}
	git(t, root, "update-ref", "--no-deref", "-d", ref, objects[0])
	git(t, root, "gc", "--prune=now")
	all := strings.Fields(git(t, root, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)"))
	for _, oid := range objects {
		if slices.Contains(all, oid) {
			t.Errorf("snapshot-only object %s still exists", oid)
		}
	}
}

func TestSnapshotLinkedWorktreeAndIdentity(t *testing.T) {
	root := initCode(t)
	base := commitFile(t, root)
	git(t, root, "remote", "add", "origin", "https://user:example@host.invalid/team/code.git")
	linked := filepath.Join(t.TempDir(), "linked checkout")
	git(t, root, "worktree", "add", "--detach", linked, base)
	makeFile(t, filepath.Join(linked, "tracked"), "linked staged")
	git(t, linked, "add", "tracked")
	makeFile(t, filepath.Join(linked, "tracked"), "linked dirty")
	mainIndex, linkedIndex := readSnapshotIndex(t, root), readSnapshotIndex(t, linked)

	ref := takeSnapshot(t, linked)
	expectSnapshotBlob(t, root, ref+"^:tracked", "linked staged")
	expectSnapshotBlob(t, root, ref+":tracked", "linked dirty")
	if !bytes.Equal(mainIndex, readSnapshotIndex(t, root)) || !bytes.Equal(linkedIndex, readSnapshotIndex(t, linked)) {
		t.Fatal("linked snapshot changed an index")
	}
	mainRef, linkedRef := reference(t, root, ""), reference(t, linked, "")
	if !slices.Equal(mainRef.Roots, []string{base}) || !slices.Equal(mainRef.Roots, linkedRef.Roots) ||
		len(mainRef.Remotes) != 1 || strings.Contains(mainRef.Remotes[0], "example@") ||
		!slices.Equal(mainRef.Remotes, linkedRef.Remotes) || linkedRef.Commit != base || linkedRef.Branch != "" {
		t.Fatalf("identity hints differ: main=%+v linked=%+v", mainRef, linkedRef)
	}
}

func TestSnapshotShallowClone(t *testing.T) {
	root := initCode(t)
	commitFile(t, root)
	git(t, root, "commit", "--allow-empty", "-m", "shallow boundary")
	clone := filepath.Join(t.TempDir(), "shallow")
	git(t, root, "clone", "--depth=1", "--no-local", root, clone)
	if got := git(t, clone, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Fatalf("expected a shallow clone, got %q", got)
	}
	if hints := reference(t, clone, ""); len(hints.Roots) != 0 || hints.Commit == "" {
		t.Fatalf("unexpected shallow identity hints: %+v", hints)
	}
	makeFile(t, filepath.Join(clone, "tracked"), "shallow dirty")
	expectSnapshotBlob(t, clone, takeSnapshot(t, clone)+":tracked", "shallow dirty")
}

func TestSnapshotLFS(t *testing.T) {
	root := initCode(t)
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat("a", 64) + "\nsize 100\n"
	makeFile(t, filepath.Join(root, "asset.bin"), pointer)
	git(t, root, "add", "asset.bin")
	makeFile(t, filepath.Join(root, ".gitattributes"), "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	git(t, root, "add", ".gitattributes")
	git(t, root, "commit", "-m", "commit an LFS pointer")

	makeFile(t, filepath.Join(root, "asset.bin"), "edited binary payload")
	git(t, root, "config", "filter.lfs.clean", "exit 17")
	git(t, root, "config", "filter.lfs.process", "exit 18")
	git(t, root, "config", "filter.lfs.required", "true")
	ref := takeSnapshot(t, root)
	expectSnapshotBlob(t, root, ref+"^:asset.bin", strings.TrimSpace(pointer))
	expectSnapshotBlob(t, root, ref+":asset.bin", "edited binary payload")
}

func TestSnapshotSubmoduleGitlinks(t *testing.T) {
	child := initCode(t)
	first := commitFile(t, child)
	git(t, child, "commit", "--allow-empty", "-m", "second")
	second := git(t, child, "rev-parse", "HEAD")
	root := initCode(t)
	git(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "--", child, "library")
	git(t, root, "commit", "-m", "add library")
	module := filepath.Join(root, "library")
	git(t, module, "checkout", "--detach", first)
	git(t, root, "add", "library")
	git(t, module, "checkout", "--detach", second)
	makeFile(t, filepath.Join(module, "tracked"), "dirty nested worktree")
	makeFile(t, filepath.Join(module, "untracked"), "new nested file")
	ref := takeSnapshot(t, root)
	if got := git(t, root, "ls-tree", ref+"^", "library"); got != "160000 commit "+first+"\tlibrary" {
		t.Fatalf("staged gitlink = %q", got)
	}
	if got := git(t, root, "ls-tree", ref, "library"); got != "160000 commit "+second+"\tlibrary" {
		t.Fatalf("working gitlink = %q", got)
	}
	if got := git(t, root, "ls-tree", "-r", "--name-only", ref); got != ".gitmodules\nlibrary" {
		t.Fatalf("unexpected captured submodule paths: %q", got)
	}
}
