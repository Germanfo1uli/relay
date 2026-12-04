package statichost

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func archive(t *testing.T, name string, mode os.FileMode) *bytes.Reader {
	t.Helper()
	var data bytes.Buffer
	zw := zip.NewWriter(&data)
	for _, entry := range []struct {
		name, body string
		mode       os.FileMode
	}{
		{"index.html", "<h1>Deployed</h1>", 0644},
		{name, "body{color:red}", mode},
	} {
		h := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		h.SetMode(entry.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data.Bytes())
}

func TestUploadAndServe(t *testing.T) {
	storage := t.TempDir()
	version, err := Snapshot(t.Context(), storage, "owner", "preview", archive(t, "site.css", 0644))
	if err != nil {
		t.Fatal(err)
	}
	release := func(context.Context, string, string) (string, bool, error) { return version, true, nil }
	handler := Handler(storage, "owner", "preview", release)
	get := func(path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("If-None-Match", etag)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	css := get("/site.css", "")
	if css.Code != 200 || !strings.HasPrefix(css.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("stylesheet response: %v", css.Result())
	}
	if cached := get("/site.css", css.Header().Get("ETag")); cached.Code != 304 {
		t.Errorf("conditional response: %d", cached.Code)
	}
	if get("/route/details", "").Code != 200 || get("/missing.js", "").Code != 404 {
		t.Error("SPA fallback must only apply to HTML navigation")
	}
	if get("/../secret", "").Code != 404 {
		t.Error("path traversal")
	}
	for _, name := range []string{"../outside.html", "sub/../../escape.html", ".env.txt", "node_modules/payload.js", "config/server.ts", "server-key.pem"} {
		if _, err := Snapshot(t.Context(), storage, "owner", "preview", archive(t, name, 0644)); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := Snapshot(t.Context(), storage, "owner", "preview", archive(t, "symlink.js", os.ModeSymlink|0777)); err == nil {
		t.Error("accepted a symlink")
	}
}
