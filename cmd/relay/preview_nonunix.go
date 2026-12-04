//go:build !unix

package main

import "os/exec"

func configurePreviewProcess(_ *exec.Cmd) {}
