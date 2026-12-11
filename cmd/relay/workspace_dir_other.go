//go:build !linux

package main

import "os"

func desktopDataDir() (string, error) {
	return os.UserConfigDir()
}
