package statichost

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"relay.local/relay/packages/protocol"
)

type Release func(context.Context, string, string) (string, bool, error)

func Handler(storage, account, site string, release Release) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !protocol.IsLabel(account) || !protocol.IsLabel(site) {
			http.NotFound(w, r)
			return
		}
		version, spa, err := release(r.Context(), account, site)
		if err != nil || len(version) != 64 || strings.Trim(version, "0123456789abcdef") != "" {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(filepath.Join(storage, account, site, version))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer root.Close()
		serveDirectory(w, r, root, version, spa)
	})
}

// ExportHandler serves an isolated Next.js export using the same routing and
// content-type rules as Permanent Hosting.
func ExportHandler(root *os.Root) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		serveDirectory(w, r, root, "", false)
	})
}

func serveDirectory(w http.ResponseWriter, r *http.Request, root *os.Root, version string, spa bool) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || strings.HasSuffix(name, "/") {
		name += "index.html"
	}
	if !safeName(name, true) {
		http.NotFound(w, r)
		return
	}
	file, info, err := openAsset(root, name)
	if err != nil && path.Ext(name) == "" {
		if page, pageInfo, pageErr := openAsset(root, name+".html"); pageErr == nil {
			name, file, info, err = name+".html", page, pageInfo, nil
		}
	}
	if err != nil && path.Ext(name) == "" {
		if page, pageInfo, pageErr := openAsset(root, name+"/index.html"); pageErr == nil {
			name, file, info, err = name+"/index.html", page, pageInfo, nil
		}
	}
	if err != nil && spa && path.Ext(name) == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
		name = "index.html"
		file, info, err = openAsset(root, name)
	}
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()

	ext := strings.ToLower(path.Ext(name))
	kind, allowed := assetMIME(name)
	if !allowed || (ext == "" && !validPNGHeader(file)) {
		http.NotFound(w, r)
		return
	}
	if kind != "" {
		w.Header().Set("Content-Type", kind)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if version != "" {
		w.Header().Set("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(version+"/"+name))))
		w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
		if ext == ".html" || ext == ".htm" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			w.Header().Set("Cache-Control", "private, no-cache")
		}
	}
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func openAsset(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() {
		return file, info, nil
	}
	_ = file.Close()
	return nil, nil, os.ErrNotExist
}
