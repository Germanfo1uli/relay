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
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" || strings.HasSuffix(name, "/") {
			name += "index.html"
		}
		if !safeName(name, true) {
			http.NotFound(w, r)
			return
		}
		file, err := root.Open(name)
		if err != nil && path.Ext(name) == "" {
			if page, pageErr := root.Open(name + ".html"); pageErr == nil {
				name, file, err = name+".html", page, nil
			}
		}
		if err != nil && spa && path.Ext(name) == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
			name = "index.html"
			file, err = root.Open(name)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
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
		w.Header().Set("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(version+"/"+name))))
		w.Header().Set("Cache-Control", "public, max-age=60, must-revalidate")
		if ext == ".html" || ext == ".htm" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			w.Header().Set("Cache-Control", "private, no-cache")
		}
		http.ServeContent(w, r, name, info.ModTime(), file)
	})
}
