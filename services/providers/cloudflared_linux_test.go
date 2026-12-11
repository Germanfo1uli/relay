//go:build linux

package providers

import "testing"

func TestValidCloudflaredNameLinux(t *testing.T) {
	valid := []string{
		"relay-cloudflared",
		"relay-cloudflared-x86_64-unknown-linux-gnu",
		"relay-cloudflared-aarch64-unknown-linux-gnu",
		"cloudflared",
	}
	for _, name := range valid {
		if !validCloudflaredName(name) {
			t.Errorf("validCloudflaredName(%q) = false, want true", name)
		}
	}
	invalid := []string{
		"cloudflared.exe",
		"relay-cloudflared.exe",
		"other-binary",
		"",
	}
	for _, name := range invalid {
		if validCloudflaredName(name) {
			t.Errorf("validCloudflaredName(%q) = true, want false", name)
		}
	}
}
