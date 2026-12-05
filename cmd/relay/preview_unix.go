//go:build unix

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func previewCommand(ctx context.Context, executable string, args []string) (*exec.Cmd, error) {
	process := exec.CommandContext(ctx, executable, args...)
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	process.Cancel = func() error {
		err := syscall.Kill(-process.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return process, nil
}

func runPreviewProcess(_ context.Context, process *exec.Cmd) error { return process.Run() }
