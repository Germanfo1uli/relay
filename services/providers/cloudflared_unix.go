//go:build !windows

package providers

import (
	"os/exec"
	"runtime"
	"syscall"
)

func validCloudflaredName(name string) bool {
	if runtime.GOOS == "linux" {
		switch name {
		case "relay-cloudflared",
			"relay-cloudflared-x86_64-unknown-linux-gnu",
			"relay-cloudflared-aarch64-unknown-linux-gnu":
			return true
		}
	}
	return name == "cloudflared" || name == "cloudflared-aarch64-apple-darwin" || name == "cloudflared-x86_64-apple-darwin"
}

func configureCloudflared(cmd *exec.Cmd, temp string) {
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if temp != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+temp)
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
}
