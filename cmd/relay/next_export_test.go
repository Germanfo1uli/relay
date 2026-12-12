package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNextSourcePlan(t *testing.T) {
	dir := t.TempDir()
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"dependencies":{"next":"16"},"scripts":{"build":"next build"}}`)
	write("next.config.ts", "export default {}")
	if err := os.Mkdir(filepath.Join(dir, "out"), 0700); err != nil {
		t.Fatal(err)
	}
	write("out/index.html", "old export")
	plan, err := inspectProject(t.Context(), dir)
	if err != nil || plan.Framework != "next" || plan.Digest == "" || plan.Output != "" {
		t.Fatalf("want a fresh build of the source project, got %+v, %v", plan, err)
	}
	write("next.config.ts", "export default { trailingSlash: true }")
	changed, err := inspectProject(t.Context(), dir)
	if err != nil || changed.Digest == plan.Digest {
		t.Fatalf("changing the Next config must invalidate the build plan, got %+v, %v", changed, err)
	}
}

func TestCopyNextProjectRejectsExternalSymlinkAndCopiesSource(t *testing.T) {
	source := t.TempDir()
	for _, dir := range []string{"app", ".next", "out", ".git"} {
		if err := os.Mkdir(filepath.Join(source, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"package.json":   `{"dependencies":{"next":"16"},"scripts":{"build":"next build"}}`,
		"app/page.jsx":   "export default function Page() { return null; }\n",
		".next/trace":    "ignored",
		"out/index.html": "ignored",
		".git/HEAD":      "ignored",
	} {
		if err := os.WriteFile(filepath.Join(source, filepath.FromSlash(name)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	dest := t.TempDir()
	if err := copyNextProject(t.Context(), source, dest); err != nil {
		t.Fatalf("copyNextProject failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "app", "page.jsx")); err != nil {
		t.Fatalf("expected source file to be copied: %v", err)
	}
	for _, skipped := range []string{".next", "out", ".git"} {
		if _, err := os.Stat(filepath.Join(dest, skipped)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be skipped, got err=%v", skipped, err)
		}
	}

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(source, "escape.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := copyNextProject(t.Context(), source, t.TempDir()); err == nil {
		t.Fatal("expected external symlink to be rejected")
	}
}

func TestNextBuildProject(t *testing.T) {
	source := os.Getenv("RELAY_TEST_NEXT_SOURCE")
	if source == "" {
		t.Skip("set RELAY_TEST_NEXT_SOURCE to a local Next.js project")
	}
	plan, err := inspectProject(t.Context(), source)
	if err != nil || plan.Framework != "next" || plan.Digest == "" {
		t.Fatalf("inspect Next project, got %+v, %v", plan, err)
	}
	output, cleanup, err := buildStatic(t.Context(), source, plan.Digest)
	defer cleanup()
	if os.Getenv("RELAY_TEST_NEXT_DYNAMIC") == "1" {
		if !errors.Is(err, errNextServer) {
			t.Fatalf("want Next.js to require a server, got %v", err)
		}
		testNextPreview(t, source)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(output, source+string(os.PathSeparator)) {
		t.Fatalf("output was generated in the source folder: %s", output)
	}
	for _, name := range []string{"index.html", "_next"} {
		if _, err := os.Stat(filepath.Join(output, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("validated export at %s", output)
}

func testNextPreview(t *testing.T, source string) {
	t.Helper()
	plan, err := planPreview(t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	ready := make(chan int, 1)
	exited := make(chan error, 1)
	go func() {
		exited <- runPreview(ctx, plan, 0, os.Stderr, func(status string, port int) {
			if status == "ready" {
				ready <- port
			}
		})
	}()
	var port int
	select {
	case port = <-ready:
	case err := <-exited:
		t.Fatalf("preview exited before readiness: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	for _, path := range []string{"/", "/auth?login=1"} {
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, path))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s returned %d", path, response.StatusCode)
		}
	}
	cancel()
	<-exited
}

func TestNextSecurityBuildMessage(t *testing.T) {
	log := &nextExportLog{}
	_, _ = log.Write([]byte("build output\nError [Security"))
	_, _ = log.Write([]byte("FatalError]: Your version of Next.js is affected by a known security vulnerability."))
	if !log.securityUpdate || log.requiresServer {
		t.Fatal("expected the Next.js security error to be classified separately")
	}
}
