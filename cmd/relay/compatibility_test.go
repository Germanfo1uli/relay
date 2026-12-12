package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostingCompatibilityReadsWithoutRunningScripts(t *testing.T) {
	folder := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"dependencies":{"next":"16.4.0"},"scripts":{"build":"echo testing > build-ran"},"packageManager":"pnpm@11.25.0"}`)
	write("index.html", "<title>source must not be uploaded</title>")
	plan, err := inspectProject(t.Context(), folder)
	if err != nil || plan.Manager != "pnpm" || plan.Mode != "static" || plan.Digest == "" || plan.Output != "" {
		t.Fatalf("incorrect source plan: %#v, %v", plan, err)
	}
	if _, err := os.Stat(filepath.Join(folder, "build-ran")); !os.IsNotExist(err) {
		t.Fatal("inspection started a build script")
	}
	write("out/index.html", "<title>ready export</title>")
	plan, err = inspectProject(t.Context(), filepath.Join(folder, "out"))
	if err != nil || plan.Output != filepath.Join(folder, "out") {
		t.Fatalf("incorrect output selection: %#v, %v", plan, err)
	}
}
