package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

func editCommitMessage(ctx context.Context, in invocation, dir string) (string, error) {
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		return "", usageError("set VISUAL or EDITOR, or pass -m")
	}
	file, err := os.CreateTemp("", "erga-commit-*.txt")
	if err != nil {
		return "", fmt.Errorf("create commit message file: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if err := file.Close(); err != nil {
		return "", err
	}

	// Honor editor commands with arguments on Unix. Pass the file name as
	// a separate shell argument so the shell does not interpret it as code.
	cmd := exec.CommandContext(ctx, editor, file.Name())
	if runtime.GOOS != "windows" && strings.ContainsAny(editor, " \t") {
		if _, err := exec.LookPath(editor); err != nil {
			cmd = exec.CommandContext(ctx, "sh", "-c", editor+` "$1"`, "erga-editor", file.Name())
		}
	}
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in.stdin, in.stderr, in.stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("run commit editor: %w", err)
	}
	data, err := os.ReadFile(file.Name())
	if err != nil {
		return "", fmt.Errorf("read commit message: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}
