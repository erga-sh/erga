package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/diff"
)

const genericInstructions = "AGENTS.md"

func runAgentSetup(in invocation, args []string) error {
	flags := newCommandFlags("agent setup")
	scope := flags.String("scope", "project", "")
	remove := flags.Bool("remove", false, "")
	dryRun := flags.Bool("dry-run", false, "")
	yes := flags.Bool("yes", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return usageError("agent setup requires one adapter name")
	}
	if *dryRun && *yes {
		return usageError("--dry-run and --yes cannot be used together")
	}
	registry, err := builtinAdapters()
	if err != nil {
		return err
	}
	adapter, found := registry.Lookup(flags.Arg(0))
	if !found {
		return usageError(fmt.Sprintf("unknown adapter %q", flags.Arg(0)))
	}
	// The generic adapter is the only one with setup targets in this release.
	if adapter.Name() != "generic" || *scope != "project" {
		return usageError(fmt.Sprintf("adapter %s does not support setup with scope %q", adapter.Name(), *scope))
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	project, err := filepath.EvalSymlinks(repo.Root())
	if err != nil {
		return fmt.Errorf("resolve setup project directory: %w", err)
	}
	root, err := os.OpenRoot(project)
	if err != nil {
		return fmt.Errorf("open setup project directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	if err := setupInstructions(ctx, in, root, project, *remove, *dryRun, *yes); err != nil {
		var usage usageError
		if errors.As(err, &usage) {
			return err
		}
		return fmt.Errorf("%s: %w", genericInstructions, err)
	}
	return nil
}

type instructionSnapshot struct {
	data []byte
	info fs.FileInfo
}

func readInstructions(root *os.Root) (instructionSnapshot, error) {
	info, err := root.Lstat(genericInstructions)
	if errors.Is(err, fs.ErrNotExist) {
		return instructionSnapshot{}, nil
	}
	if err != nil {
		return instructionSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return instructionSnapshot{}, errors.New("target is not a regular file")
	}
	if info.Mode().Perm()&0o444 == 0 {
		return instructionSnapshot{}, errors.New("target is not readable")
	}
	file, err := root.Open(genericInstructions)
	if err != nil {
		return instructionSnapshot{}, fmt.Errorf("target is not readable: %w", err)
	}
	defer func() { _ = file.Close() }()
	opened, err := file.Stat()
	if err != nil {
		return instructionSnapshot{}, err
	}
	if !os.SameFile(info, opened) || opened.Mode() != info.Mode() {
		return instructionSnapshot{}, errors.New("target changed while opening it")
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return instructionSnapshot{}, err
	}
	return instructionSnapshot{data: data, info: opened}, nil
}

func setupInstructions(ctx context.Context, in invocation, root *os.Root, project string, remove, dryRun, yes bool) error {
	before, err := readInstructions(root)
	if err != nil {
		return err
	}
	after, err := agent.EditProtocol(before.data, remove)
	if err != nil {
		return err
	}
	gitState, err := code.PathState(ctx, project, genericInstructions)
	if err != nil {
		return err
	}
	action := instructionAction(before.data, after, remove)
	if _, err := fmt.Fprintf(in.stderr, "%s: %s (project, %s)\n", genericInstructions, action, gitState); err != nil {
		return err
	}
	if action == "unchanged" {
		return nil
	}
	mode := fs.FileMode(0o666)
	if before.info != nil {
		mode = before.info.Mode().Perm()
	}
	patchMode := uint32(0o100644)
	if mode&0o100 != 0 {
		patchMode = 0o100755
	}
	if err := diff.WriteTextPatch(in.stdout, genericInstructions, patchMode, before.data, after); err != nil {
		return err
	}
	if before.info != nil {
		if err := checkInstructionWritable(root, before.info); err != nil {
			if dryRun && errors.Is(err, fs.ErrPermission) {
				_, err := fmt.Fprintf(in.stderr, "warning: %s is read-only\n", genericInstructions)
				return err
			}
			return err
		}
	}
	if dryRun {
		return nil
	}
	if !yes {
		if !in.stdinIsTerminal() {
			return usageError("pending setup changes require --yes or --dry-run")
		}
		if err := approveSetup(in); err != nil {
			return err
		}
	}
	if current, err := code.PathState(ctx, project, genericInstructions); err != nil {
		return err
	} else if current != gitState {
		return errors.New("target changed Git state after the proposal")
	}
	return applyInstructions(root, project, before, after, mode)
}

// Opening without truncation checks write permissions without changing bytes.
func checkInstructionWritable(root *os.Root, expected fs.FileInfo) error {
	if expected.Mode().Perm()&0o222 == 0 {
		return fmt.Errorf("target is read-only: %w", fs.ErrPermission)
	}
	file, err := root.OpenFile(genericInstructions, os.O_WRONLY, 0)
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("target is read-only: %w", err)
	}
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, expected) || info.Mode() != expected.Mode() {
		return errors.New("target changed while checking write permissions")
	}
	return nil
}

func instructionAction(before, after []byte, remove bool) string {
	switch {
	case bytes.Equal(before, after):
		return "unchanged"
	case after == nil:
		return "delete"
	case before == nil:
		return "create"
	case remove:
		return "remove"
	default:
		return "update"
	}
}

func approveSetup(in invocation) error {
	if _, err := fmt.Fprint(in.stderr, "apply the proposed changes? [y/N] "); err != nil {
		return err
	}
	answer, err := bufio.NewReader(in.stdin).ReadString('\n')
	if errors.Is(err, io.EOF) {
		return errors.New("setup changes declined")
	}
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	default:
		return errors.New("setup changes declined")
	}
}

func applyInstructions(root *os.Root, project string, before instructionSnapshot, after []byte, mode fs.FileMode) error {
	if err := checkInstructions(root, project, before); err != nil {
		return err
	}
	if after == nil {
		return root.Remove(genericInstructions)
	}
	tempName := ".erga-setup-" + rand.Text()
	tempMode := mode
	if before.info != nil {
		tempMode = 0o600
	}
	file, err := createInstructionTemp(root, tempName, tempMode, before.info != nil)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tempName) }()
	_, writeErr := file.Write(after)
	if writeErr == nil {
		writeErr = preserveSetupPermissions(root, before.info, file)
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	// Recheck the approved bytes immediately before replacing the target.
	if err := checkInstructions(root, project, before); err != nil {
		return err
	}
	if before.info == nil {
		return publishNewInstructions(root, tempName, after, mode)
	}
	return root.Rename(tempName, genericInstructions)
}

func publishNewInstructions(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	err := renameNewInstructions(root, name)
	if !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	err = root.Link(name, genericInstructions)
	if !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return writeNewInstructions(root, data, mode)
}

// Some filesystems (including exFAT on macOS) provide neither exclusive
// rename nor hard links. O_EXCL still guarantees that a concurrent create
// cannot be overwritten. Remove our file if writing it fails.
func writeNewInstructions(root *os.Root, data []byte, mode fs.FileMode) error {
	file, err := root.OpenFile(genericInstructions, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	info, statErr := file.Stat()
	if statErr != nil {
		return errors.Join(statErr, file.Close())
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		if current, statErr := root.Lstat(genericInstructions); statErr == nil && os.SameFile(info, current) {
			return errors.Join(err, root.Remove(genericInstructions))
		}
		return err
	}
	return nil
}

func preserveSetupPermissions(root *os.Root, expected fs.FileInfo, dest *os.File) error {
	if expected == nil {
		return nil
	}
	source, err := root.Open(genericInstructions)
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, expected) || info.Mode() != expected.Mode() {
		return errors.New("target changed while reading permissions")
	}
	mode := expected.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if err := copyInstructionPermissions(source, dest, mode); err != nil {
		return fmt.Errorf("preserve target permissions: %w", err)
	}
	return nil
}

func checkInstructions(root *os.Root, project string, before instructionSnapshot) error {
	pinned, err := root.Stat(".")
	if err != nil {
		return err
	}
	currentProject, err := os.Stat(project)
	if err != nil {
		return err
	}
	if !os.SameFile(pinned, currentProject) {
		return errors.New("project directory changed after the proposal")
	}
	current, err := readInstructions(root)
	if err != nil {
		return err
	}
	if before.info == nil && current.info == nil {
		return nil
	}
	if before.info == nil || current.info == nil || !os.SameFile(before.info, current.info) ||
		before.info.Mode() != current.info.Mode() || !before.info.ModTime().Equal(current.info.ModTime()) ||
		!bytes.Equal(before.data, current.data) {
		return errors.New("target changed after the proposal")
	}
	return nil
}
