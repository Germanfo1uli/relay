//go:build !unix && !windows

package main

import (
	"context"
	"os/exec"
)

func previewCommand(ctx context.Context, executable string, args []string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, executable, args...), nil
}

func runPreviewProcess(_ context.Context, process *exec.Cmd) error { return process.Run() }
