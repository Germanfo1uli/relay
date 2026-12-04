package providers

import (
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A successful document and SPA fallback for a missing bundle must never yield a clean health check.
func TestWebsiteHealthChecksAssetsInParallel(t *testing.T) {
	var count, peak atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(proofHeader) != "private" {
			t.Error("missing route proof request")
		}
		w.Header().Set(proofHeader, "private")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<base href="/site/"><link rel="stylesheet" href="style.css"><link rel="preload" as="font" href="font.woff2"><script src="broken.js"></script><img src="https://invalid.example/image.png">`)
			for i := range 17 {
				fmt.Fprintf(w, `<img src="photo%d.png">`, i)
			}
		case "/site/style.css":
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Content-Encoding", "gzip")
			zip := gzip.NewWriter(w)
			_, _ = zip.Write([]byte("body{color:black}"))
			_ = zip.Close()
		case "/site/font.woff2":
			w.Header().Set("Content-Type", "font/woff2")
			fmt.Fprint(w, "font")
		case "/site/broken.js":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "SPA fallback")
		default:
			if active := count.Add(1); active > peak.Load() {
				for p := peak.Load(); p < active && !peak.CompareAndSwap(p, active); p = peak.Load() {
				}
			}
			defer count.Add(-1)
			time.Sleep(12 * time.Millisecond)
			w.Header().Set("Content-Type", "image/png")
			fmt.Fprint(w, "image")
		}
	}))
	defer server.Close()
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	got := checkWebsite(t.Context(), client, server.URL, server.URL, "private", true).Health
	if got.Checked != 20 || got.Failed != 1 || !got.Limited || peak.Load() < 2 || peak.Load() > 6 {
		t.Fatalf("health=%+v parallel=%d", got, peak.Load())
	}
}

func TestWebsiteAssetBudget(t *testing.T) {
	home, _ := url.Parse("https://example.test/")
	var html strings.Builder
	for i := range 50 {
		html.WriteString(`<script src="/` + strconv.Itoa(i) + `.js"></script>`)
	}
	got, limited := linkedAssets(home, []byte(html.String()))
	if len(got) != maxHealthAssets || !limited {
		t.Fatalf("got %d, limited=%v", len(got), limited)
	}
}
