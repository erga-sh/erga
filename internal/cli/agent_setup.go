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
)

const genericInstructions = "AGENTS.md"

func runAgentSetup(in invocation, args []string) error {
	flags := newCommandFlags("agent setup")
	scope := flags.String("scope", "project", "")
	protocolOnly := flags.Bool("protocol-only", false, "")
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
	planner, supportsProject := adapter.(agent.ProjectSetup)
	if *scope != "project" || (!supportsProject && adapter.Name() != "generic") {
		return usageError(fmt.Sprintf("adapter %s does not support setup with scope %q", adapter.Name(), *scope))
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	req := agent.SetupRequest{Remove: *remove, ProtocolOnly: *protocolOnly}
	if !req.Remove {
		if err := checkSetupCapabilities(ctx, adapter, planner, req); err != nil {
			return err
		}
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
	return setupProject(ctx, in, root, project, planner, req, *dryRun, *yes)
}

// checkSetupCapabilities enforces the capability requirements before any
// target is read or proposed. Setup never falls back to protocol-only setup:
// a full request whose hook setup requirement is unmet fails. Removal runs
// no detection. Only adapters with hook targets (planner != nil) have hook
// setup requirements.
func checkSetupCapabilities(ctx context.Context, adapter agent.Adapter, planner agent.ProjectSetup, req agent.SetupRequest) error {
	d, err := adapter.Detect(ctx)
	if err != nil {
		return fmt.Errorf("detect %s: %w", adapter.Name(), err)
	}
	if status := d.Status("protocol"); status != agent.Supported {
		return fmt.Errorf("agent setup %s: protocol is %s for the detected installation%s; nothing was written",
			adapter.Name(), status, detectedVersion(d))
	}
	if planner == nil || req.ProtocolOnly {
		return nil
	}
	if err := planner.HookSetupRequirement(d); err != nil {
		return fmt.Errorf("agent setup %s: %w (capture.hook is %s for the detected installation%s); nothing was written. "+
			"--protocol-only installs only the protocol section and leaves hook configuration unchanged",
			adapter.Name(), err, d.Status("capture.hook"), detectedVersion(d))
	}
	return nil
}

func detectedVersion(d agent.Detection) string {
	switch {
	case !d.Installed:
		return ", which is not installed"
	case d.Version == "":
		return ", whose version is unknown"
	default:
		return ", version " + d.Version
	}
}

type instructionSnapshot struct {
	name string
	data []byte
	info fs.FileInfo
}

func readSetupFile(root *os.Root, name string) (instructionSnapshot, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return instructionSnapshot{name: name}, nil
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
	file, err := root.Open(name)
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
	return instructionSnapshot{name: name, data: data, info: opened}, nil
}

// Opening without truncation checks write permissions without changing bytes.
func checkInstructionWritable(root *os.Root, before instructionSnapshot) error {
	expected := before.info
	if expected.Mode().Perm()&0o222 == 0 {
		return fmt.Errorf("target is read-only: %w", fs.ErrPermission)
	}
	file, err := root.OpenFile(before.name, os.O_WRONLY, 0)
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

func prepareSetupFile(root *os.Root, before instructionSnapshot, after []byte, mode fs.FileMode) (string, error) {
	if after == nil {
		if err := checkSetupDeleteAccess(root, before.name); err != nil {
			return "", fmt.Errorf("check target deletion: %w", err)
		}
	}
	tempName := ".erga-setup-" + rand.Text()
	tempMode := mode
	if before.info != nil {
		tempMode = 0o600
	}
	replacing := before.info != nil && after != nil
	file, err := createInstructionTemp(root, tempName, tempMode, replacing)
	if err != nil {
		return "", err
	}
	var writeErr error
	if after != nil {
		_, writeErr = file.Write(after)
		if writeErr == nil {
			writeErr = preserveSetupPermissions(root, before, file)
		}
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(tempName)
		return "", err
	}
	return tempName, nil
}

func publishSetupFile(root *os.Root, project, tempName string, before instructionSnapshot, after []byte, mode fs.FileMode) error {
	// Recheck the approved bytes immediately before replacing the target.
	if err := checkInstructions(root, project, before); err != nil {
		return err
	}
	if after == nil {
		return root.Remove(before.name)
	}
	if before.info == nil {
		return publishNewSetupFile(root, tempName, before.name, after, mode)
	}
	return root.Rename(tempName, before.name)
}

// newFilePublisher creates a missing instruction file without replacing a
// target that another process creates concurrently. It tries an exclusive
// rename, then a hard link, then an exclusive create. Each step falls back only
// when the previous one is unsupported. Tests replace the steps to reach the
// fallbacks that CI filesystems do not need.
type newFilePublisher struct {
	rename func(root *os.Root, name, target string) error
	link   func(root *os.Root, name, target string) error
	write  func(file *os.File, data []byte) (int, error)
}

var systemNewFilePublisher = newFilePublisher{
	rename: renameNewInstructions,
	link:   (*os.Root).Link,
	write:  (*os.File).Write,
}

func publishNewSetupFile(root *os.Root, name, target string, data []byte, mode fs.FileMode) error {
	return systemNewFilePublisher.publish(root, name, target, data, mode)
}

func (p newFilePublisher) publish(root *os.Root, name, target string, data []byte, mode fs.FileMode) error {
	err := p.rename(root, name, target)
	if !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	err = p.link(root, name, target)
	if !errors.Is(err, syscall.ENOTSUP) && !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	return p.writeExclusive(root, target, data, mode)
}

// Some filesystems (including exFAT on macOS) provide neither exclusive
// rename nor hard links. O_EXCL still guarantees that a concurrent create
// is never overwritten. Unlike the earlier steps, the file is written in
// place, so a concurrent reader can briefly see it partly written. If writing
// fails, check that the target is still our file and attempt to remove it.
// This is best effort: Remove can fail and leave the partial file, and another
// process can replace the target between the check and the removal.
func (p newFilePublisher) writeExclusive(root *os.Root, name string, data []byte, mode fs.FileMode) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	info, statErr := file.Stat()
	if statErr != nil {
		return errors.Join(statErr, file.Close())
	}
	_, writeErr := p.write(file, data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		if current, statErr := root.Lstat(name); statErr == nil && os.SameFile(info, current) {
			return errors.Join(err, root.Remove(name))
		}
		return err
	}
	return nil
}

func preserveSetupPermissions(root *os.Root, before instructionSnapshot, dest *os.File) error {
	expected := before.info
	if expected == nil {
		return nil
	}
	source, err := root.Open(before.name)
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
	current, err := readSetupFile(root, before.name)
	if err != nil {
		return err
	}
	return checkSetupSnapshot(before, current)
}

func checkSetupSnapshot(before, current instructionSnapshot) error {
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
