package providers

import (
	"os"
	"os/exec"
	"syscall"
)

func validCloudflaredName(name string) bool {
	return name == "cloudflared.exe" || name == "cloudflared-x86_64-pc-windows-msvc.exe"
}

func configureCloudflared(cmd *exec.Cmd, temp string) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "WINDIR=" + os.Getenv("WINDIR")}
	if temp != "" {
		cmd.Env = append(cmd.Env, "TEMP="+temp, "TMP="+temp)
	}
}
