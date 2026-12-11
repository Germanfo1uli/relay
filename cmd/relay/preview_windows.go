package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func previewCommand(ctx context.Context, executable string, args []string) (*exec.Cmd, error) {
	switch strings.ToLower(filepath.Ext(executable)) {
	case ".bat", ".cmd":
		system := os.Getenv("SystemRoot")
		if !filepath.IsAbs(system) || !filepath.IsAbs(executable) || strings.ContainsAny(executable, "\"%!\r\n") {
			return nil, errors.New("unsupported path for a Windows package-manager shim")
		}
		for _, arg := range args {
			if strings.ContainsAny(arg, " \"%&|<>()^!\r\n") || arg == "" {
				return nil, errors.New("unsupported Windows package-manager argument")
			}
		}
		shell := filepath.Join(system, "System32", "cmd.exe")
		process := exec.CommandContext(ctx, shell)
		process.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: syscall.EscapeArg(shell) + ` /d /v:off /s /c ""` + executable + `" ` + strings.Join(args, " ") + `"`,
		}
		return process, nil
	default:
		return exec.CommandContext(ctx, executable, args...), nil
	}
}

func runPreviewProcess(ctx context.Context, process *exec.Cmd) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(job)
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	if err := process.Start(); err != nil {
		return err
	}
	handle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(process.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, handle)
		windows.CloseHandle(handle)
	}
	if err != nil {
		_ = process.Process.Kill()
		_ = process.Wait()
		return err
	}
	terminated := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(terminated)
		_ = windows.TerminateJobObject(job, 1)
	})
	waitErr := process.Wait()
	if !stop() {
		<-terminated
		return ctx.Err()
	}
	return waitErr
}
