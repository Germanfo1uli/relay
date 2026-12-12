package statichost

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPackSkipsFolderMetadataAndRejectsOtherHiddenFiles(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("<title>fixture</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".DS_Store", "Thumbs.db", "desktop.ini"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("folder metadata"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := Pack(t.Context(), folder, &output); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(output.Bytes()), int64(output.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(archive.File) != 1 || archive.File[0].Name != "index.html" {
		t.Fatal("folder metadata was included in the archive")
	}
	if _, err := Snapshot(t.Context(), t.TempDir(), "owner", "release", bytes.NewReader(output.Bytes())); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, ".env"), []byte("RELAY=fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Pack(t.Context(), folder, &bytes.Buffer{}); err == nil {
		t.Fatal("Pack uploaded a hidden file")
	}
}

func TestScanRejectsSplitPrivateKeyMarker(t *testing.T) {
	var output bytes.Buffer
	writer := &screenedWriter{dst: &output}
	if _, err := writer.Write([]byte("asset before -----BEGIN OPENSSH PRI")); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("VATE KEY-----\nfixture")); err == nil {
		t.Fatal("split private key was accepted")
	}
}

func TestExtractionCountsImplicitDirectories(t *testing.T) {
	var body bytes.Buffer
	archive := zip.NewWriter(&body)
	for i := range 1600 {
		w, err := archive.Create(fmt.Sprintf("root%d/first/second/image.js", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte("asset")); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Snapshot(t.Context(), t.TempDir(), "account", "site", bytes.NewReader(body.Bytes())); err != ErrArchive {
		t.Fatalf("entry budget was not applied before index check: %v", err)
	}
}
