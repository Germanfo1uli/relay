//go:build !windows

package providers

import (
	"os/exec"
	"syscall"
)

func validCloudflaredName(name string) bool {
	return name == "cloudflared" || name == "cloudflared-aarch64-apple-darwin" || name == "cloudflared-x86_64-apple-darwin"
}

func configureCloudflared(cmd *exec.Cmd, temp string) {
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if temp != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+temp)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
}
