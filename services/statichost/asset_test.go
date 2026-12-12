package statichost

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func testPNG(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 3, 3))
	img.Set(1, 1, color.RGBA{R: shade, A: 255})
	var blob bytes.Buffer
	if err := png.Encode(&blob, img); err != nil {
		t.Fatal(err)
	}
	return blob.Bytes()
}

func TestAssetPolicy(t *testing.T) {
	valid := testPNG(t, 210)
	for _, test := range []struct {
		name, code string
		asset      []byte
	}{
		{"opengraph-image", "", valid},
		{"blog/opengraph-image", "", valid},
		{"site.png", "", valid},
		{"opengraph-image", "invalid_image", valid[:8]},
		{"opengraph-image", "invalid_image", append(bytes.Clone(valid), []byte("<html>")...)},
		{"site.png", "invalid_image", []byte("not a PNG")},
		{"settings", "unsupported_asset", valid},
		{".env", "unsupported_asset", valid},
	} {
		t.Run(test.name+"/"+test.code, func(t *testing.T) {
			folder := t.TempDir()
			payload := filepath.Join(folder, filepath.FromSlash(test.name))
			if err := os.MkdirAll(filepath.Dir(payload), 0700); err != nil {
				t.Fatal(err)
			}
			index := []byte("<title>Relay</title>")
			if err := os.WriteFile(filepath.Join(folder, "index.html"), index, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(payload, test.asset, 0600); err != nil {
				t.Fatal(err)
			}
			var packaged bytes.Buffer
			packErr := Pack(t.Context(), folder, &packaged)
			var uploaded bytes.Buffer
			archive := zip.NewWriter(&uploaded)
			for name, content := range map[string][]byte{"index.html": index, test.name: test.asset} {
				w, err := archive.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write(content); err != nil {
					t.Fatal(err)
				}
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			_, snapshotErr := Snapshot(t.Context(), t.TempDir(), "owner", "site", &uploaded)
			for _, err := range []error{packErr, snapshotErr} {
				if test.code == "" {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				var problem *AssetError
				if !errors.As(err, &problem) || problem.Code != test.code || problem.Path != test.name {
					t.Fatalf("want safe structured %s error for %s, got %#v", test.code, test.name, err)
				}
			}
		})
	}
}

func TestServeOriginalMetadataAfterUpdateAndRollback(t *testing.T) {
	storage := t.TempDir()
	folder := t.TempDir()
	index := []byte(`<meta property="og:image" content="/opengraph-image?build=original">`)
	if err := os.WriteFile(filepath.Join(folder, "index.html"), index, 0600); err != nil {
		t.Fatal(err)
	}
	publish := func(blob []byte) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, "opengraph-image"), blob, 0600); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := Pack(t.Context(), folder, &output); err != nil {
			t.Fatal(err)
		}
		version, err := Snapshot(t.Context(), storage, "owner", "site", &output)
		if err != nil {
			t.Fatal(err)
		}
		return version
	}
	old, newImage := testPNG(t, 112), testPNG(t, 223)
	version1, version2 := publish(old), publish(newImage)
	version := version1
	handler := Handler(storage, "owner", "site", func(context.Context, string, string) (string, bool, error) {
		return version, false, nil
	})
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, recorder.Code)
		}
		return recorder
	}
	for i, blob := range [][]byte{old, newImage, old} {
		if i == 1 {
			version = version2
		} else {
			version = version1
		}
		response := get("/opengraph-image?build=original")
		if response.Header().Get("Content-Type") != "image/png" || response.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!bytes.Equal(response.Body.Bytes(), blob) {
			t.Fatalf("incorrect metadata response for version %s", version)
		}
		if !bytes.Equal(get("/").Body.Bytes(), index) {
			t.Fatal("index changed during publication")
		}
	}
}

func TestServeFlatNextPageWithMatchingSegmentDirectory(t *testing.T) {
	storage := t.TempDir()
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, "auth"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"index.html":           "<title>Home</title>",
		"auth.html":            "<title>Auth</title>",
		"auth/__next.auth.txt": "next payload",
	} {
		if err := os.WriteFile(filepath.Join(folder, filepath.FromSlash(name)), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if err := Pack(t.Context(), folder, &output); err != nil {
		t.Fatal(err)
	}
	version, err := Snapshot(t.Context(), storage, "owner", "site", &output)
	if err != nil {
		t.Fatal(err)
	}
	handler := Handler(storage, "owner", "site", func(context.Context, string, string) (string, bool, error) {
		return version, false, nil
	})
	for path, content := range map[string]string{
		"/auth?mode=register":   "<title>Auth</title>",
		"/auth/__next.auth.txt": "next payload",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || response.Body.String() != content {
			t.Fatalf("%s: got HTTP %d with body %q", path, response.Code, response.Body.String())
		}
	}
}
