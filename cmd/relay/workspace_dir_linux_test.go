//go:build linux

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopDataDirLinux(t *testing.T) {
	t.Run("absolute XDG_DATA_HOME", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", "/tmp/custom-xdg-data")
		t.Setenv("HOME", "/tmp/h")
		dir, err := desktopDataDir()
		if err != nil {
			t.Fatalf("desktopDataDir() error = %v", err)
		}
		if dir != "/tmp/custom-xdg-data" {
			t.Fatalf("desktopDataDir() = %q, want %q", dir, "/tmp/custom-xdg-data")
		}
	})

	t.Run("relative XDG_DATA_HOME falls back to HOME", func(t *testing.T) {
		t.Setenv("XDG_DATA_HOME", "relative/path")
		t.Setenv("HOME", "/tmp/h")
		dir, err := desktopDataDir()
		if err != nil {
			t.Fatalf("desktopDataDir() error = %v", err)
		}
		want := filepath.Join("/tmp/h", ".local", "share")
		if dir != want {
			t.Fatalf("desktopDataDir() = %q, want %q", dir, want)
		}
	})

	t.Run("controlSocket default path", func(t *testing.T) {
		t.Setenv("RELAY_DESKTOP_SOCKET", "")
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("HOME", "/tmp/h")
		sock, err := controlSocket()
		if err != nil {
			t.Fatalf("controlSocket() error = %v", err)
		}
		wantSuffix := filepath.Join("dev.relay.desktop", "control.sock")
		if !strings.HasSuffix(sock, wantSuffix) {
			t.Fatalf("controlSocket() = %q, want suffix %q", sock, wantSuffix)
		}
		want := filepath.Join("/tmp/h", ".local", "share", "dev.relay.desktop", "control.sock")
		if sock != want {
			t.Fatalf("controlSocket() = %q, want %q", sock, want)
		}
	})
}
