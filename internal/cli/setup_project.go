package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/code"
	"github.com/erga-sh/erga/internal/diff"
)

type setupTarget struct {
	root             *os.Root
	dir, name, label string
	before           instructionSnapshot
	after            []byte
	gitState         string
	exclude          bool
}

func setupProject(ctx context.Context, in invocation, root *os.Root, project string, adapter agent.ProjectSetup, req agent.SetupRequest, dryRun, yes bool) error {
	remove := req.Remove
	if req.ProtocolOnly && adapter != nil {
		// The adapter has hook targets; state that this selection leaves
		// all of them unchanged, so coverage is not overstated.
		if _, err := fmt.Fprintln(in.stderr, "protocol-only: this leaves hook configuration unchanged. it neither installs nor removes hooks, "+
			"and hook entries already present, including erga's own from an earlier setup, can still run and capture sessions. "+
			"--remove without --protocol-only also removes erga's hook entries."); err != nil {
			return err
		}
	}
	readTargets := make(map[string]*setupTarget)
	read := func(path string) ([]byte, error) {
		path = filepath.FromSlash(path)
		if prior := readTargets[path]; prior != nil {
			return prior.before.data, nil
		}
		target := &setupTarget{root: root, dir: filepath.Dir(path), name: filepath.Base(path), label: filepath.ToSlash(path)}
		before, err := target.read()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", target.label, err)
		}
		target.before = before
		readTargets[path] = target
		return before.data, nil
	}
	var edits []agent.SetupEdit
	if adapter == nil {
		before, err := read(genericInstructions)
		if err != nil {
			return err
		}
		after, err := agent.EditProtocol(before, remove)
		if err != nil {
			return fmt.Errorf("%s: %w", genericInstructions, err)
		}
		edits = []agent.SetupEdit{{Path: genericInstructions, After: after}}
	} else {
		var err error
		edits, err = adapter.PlanProjectSetup(read, req)
		if err != nil {
			return err
		}
	}
	var targets, generated []*setupTarget
	var excludePath string
	var excludeRules []string
	for _, edit := range edits {
		path := filepath.FromSlash(edit.Path)
		target := readTargets[path]
		if target == nil {
			return fmt.Errorf("setup target was not read: %s", path)
		}
		target.after = edit.After
		var err error
		target.gitState, err = code.PathState(ctx, project, path)
		if err != nil {
			return err
		}
		if edit.Exclude && remove {
			// Removal keeps local exclusions as they are and never adds
			// one, but it must not delete or edit a tracked local file.
			if target.gitState == "tracked" {
				return fmt.Errorf("%s: generated file is tracked", target.label)
			}
		} else if edit.Exclude {
			generated = append(generated, target)
			excludeFile, rule, err := code.SetupExclude(ctx, project, path)
			if err != nil {
				return fmt.Errorf("%s: %w", target.label, err)
			}
			if excludeFile != "" {
				excludePath = excludeFile
				excludeRules = append(excludeRules, rule)
			}
		}
		targets = append(targets, target)
	}
	if excludePath != "" {
		target, err := planSetupExclude(project, excludePath, excludeRules)
		if err != nil {
			return fmt.Errorf("%s: %w", excludePath, err)
		}
		defer func() { _ = target.root.Close() }()
		// Install the exclude before creating the files it protects.
		targets = append([]*setupTarget{target}, targets...)
	}
	var changes []*setupTarget
	for _, target := range targets {
		action := instructionAction(target.before.data, target.after, remove)
		if _, err := fmt.Fprintf(in.stderr, "%s: %s (project, %s)\n", target.label, action, target.gitState); err != nil {
			return err
		}
		if action == "unchanged" {
			continue
		}
		changes = append(changes, target)
		patchMode := uint32(0o100644)
		if target.mode()&0o100 != 0 {
			patchMode = 0o100755
		}
		if err := diff.WriteTextPatch(in.stdout, target.label, patchMode, target.before.data, target.after); err != nil {
			return err
		}
		if target.before.info != nil {
			if err := target.checkWritable(); err != nil {
				if !dryRun || !errors.Is(err, fs.ErrPermission) {
					return fmt.Errorf("%s: %w", target.label, err)
				}
				if _, err := fmt.Fprintf(in.stderr, "warning: %s is read-only\n", target.label); err != nil {
					return err
				}
			}
		}
	}
	if adapter != nil && !remove && !req.ProtocolOnly {
		if _, err := exec.LookPath("erga"); err != nil {
			if _, err := fmt.Fprintln(in.stderr, "warning: erga is not on PATH; installed hooks will not run until it is"); err != nil {
				return err
			}
		}
	}
	if dryRun || len(changes) == 0 {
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
	// Recheck both edited files and the read-only inputs that selected them.
	for _, target := range readTargets {
		if err := target.verify(); err != nil {
			return fmt.Errorf("%s: %w", target.label, err)
		}
	}
	for _, target := range targets {
		if target.exclude {
			if err := target.verify(); err != nil {
				return fmt.Errorf("%s: %w", target.label, err)
			}
			continue
		}
		if state, err := code.PathState(ctx, project, filepath.FromSlash(target.label)); err != nil {
			return err
		} else if state != target.gitState {
			return fmt.Errorf("%s: target changed Git state after the proposal", target.label)
		}
	}
	var rules []string
	for _, target := range generated {
		path, rule, err := code.SetupExclude(ctx, project, filepath.FromSlash(target.label))
		if err != nil {
			return fmt.Errorf("%s: %w", target.label, err)
		}
		if path != "" {
			if path != excludePath {
				return errors.New("approved Git exclusion changed after the proposal")
			}
			rules = append(rules, rule)
		}
	}
	if !slices.Equal(rules, excludeRules) {
		return errors.New("approved Git exclusion changed after the proposal")
	}

	// Prepare every replacement before publishing any approved target.
	// Keep the destination directories pinned and any exclude lock held.
	prepared := make([]*preparedSetupTarget, 0, len(changes))
	for _, target := range changes {
		item, err := target.prepare()
		if err != nil {
			return fmt.Errorf("%s: %w", target.label, err)
		}
		defer item.close()
		prepared = append(prepared, item)
	}
	for _, item := range prepared {
		if err := checkInstructions(item.dir, item.path, item.target.before); err != nil {
			return fmt.Errorf("%s: %w", item.target.label, err)
		}
	}
	for _, item := range prepared {
		target := item.target
		if err := publishSetupFile(item.dir, item.path, item.temp, target.before, target.after, target.mode()); err != nil {
			return fmt.Errorf("%s: %w", target.label, err)
		}
	}
	return nil
}

func planSetupExclude(project, path string, rules []string) (*setupTarget, error) {
	parent := filepath.Dir(path)
	root, err := os.OpenRoot(filepath.Dir(parent))
	if err != nil {
		return nil, err
	}
	label, err := filepath.Rel(project, path)
	if err != nil {
		label = path
	}
	target := &setupTarget{root: root, dir: filepath.Base(parent), name: filepath.Base(path), label: filepath.ToSlash(label), gitState: "not in Git", exclude: true}
	target.before, err = target.read()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	target.after = bytes.Clone(target.before.data)
	if len(target.after) > 0 && target.after[len(target.after)-1] != '\n' {
		target.after = append(target.after, '\n')
	}
	for _, rule := range rules {
		target.after = append(target.after, rule+"\n"...)
	}
	return target, nil
}

func (t *setupTarget) mode() fs.FileMode {
	if t.before.info == nil {
		return 0o666
	}
	return t.before.info.Mode().Perm()
}

func (t *setupTarget) openDir() (*os.Root, error) {
	if t.dir != "." {
		info, err := t.root.Lstat(t.dir)

		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("target parent is not a real directory")
		}
		dir, err := t.root.OpenRoot(t.dir)
		if err != nil {
			return nil, err
		}
		pinned, err := dir.Stat(".")
		if err != nil || !os.SameFile(info, pinned) {
			_ = dir.Close()
			return nil, errors.New("target parent changed while opening it")
		}
		return dir, nil
	}
	return t.root.OpenRoot(".")
}

func (t *setupTarget) read() (instructionSnapshot, error) {
	dir, err := t.openDir()
	if errors.Is(err, fs.ErrNotExist) {
		return instructionSnapshot{name: t.name}, nil
	}
	if err != nil {
		return instructionSnapshot{}, err
	}
	defer func() { _ = dir.Close() }()
	return readSetupFile(dir, t.name)
}

func (t *setupTarget) verify() error {
	current, err := t.read()
	if err != nil {
		return err
	}
	return checkSetupSnapshot(t.before, current)
}

func (t *setupTarget) checkWritable() error {
	dir, err := t.openDir()
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return checkInstructionWritable(dir, t.before)
}

type preparedSetupTarget struct {
	target           *setupTarget
	dir              *os.Root
	path, temp, lock string
	createdDir       fs.FileInfo
}

func (t *setupTarget) prepare() (_ *preparedSetupTarget, err error) {
	item := &preparedSetupTarget{target: t, path: filepath.Join(t.root.Name(), t.dir)}
	defer func() {
		if err != nil {
			item.close()
		}
	}()
	item.dir, err = t.openDir()
	if errors.Is(err, fs.ErrNotExist) && t.after != nil {
		if err = t.root.Mkdir(t.dir, 0o777); err == nil {
			item.createdDir, err = t.root.Lstat(t.dir)
		}
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		item.dir, err = t.openDir()
	}
	if err != nil {
		return nil, err
	}
	if err := checkInstructions(item.dir, item.path, t.before); err != nil {
		return nil, err
	}
	if t.exclude {
		// Respect the lock used by erga init to change this same file.
		name := t.name + ".lock"
		lock, err := item.dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		item.lock = name
		if err := lock.Close(); err != nil {
			return nil, err
		}
	}
	item.temp, err = prepareSetupFile(item.dir, t.before, t.after, t.mode())
	if err != nil {
		return nil, err
	}
	return item, nil
}

func (p *preparedSetupTarget) close() {
	if p.dir != nil {
		if p.temp != "" {
			_ = p.dir.Remove(p.temp)
		}
		if p.lock != "" {
			_ = p.dir.Remove(p.lock)
		}
		_ = p.dir.Close()
	}
	if p.createdDir != nil {
		if current, err := p.target.root.Lstat(p.target.dir); err == nil && os.SameFile(p.createdDir, current) {
			_ = p.target.root.Remove(p.target.dir)
		}
	}
}
