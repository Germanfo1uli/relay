package providers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"golang.org/x/net/html"
)

const maxHealthAssets = 32
const maxHealthHTML = 512 << 10
const maxHealthAsset = 8 << 20

type WebsiteHealth struct {
	Checked int  `json:"checked"`
	Failed  int  `json:"failed"`
	Limited bool `json:"limited"`
}

type asset struct {
	url  string
	kind string
}

func inspectWebsite(ctx context.Context, client *http.Client, document *http.Response, secret string) WebsiteHealth {
	if mediaType(document.Header) != "text/html" {
		return WebsiteHealth{Limited: true}
	}
	body, err := io.ReadAll(io.LimitReader(document.Body, maxHealthHTML+1))
	if err != nil {
		return WebsiteHealth{Limited: true}
	}
	assets, limited := linkedAssets(document.Request.URL, body[:min(len(body), maxHealthHTML)])
	var result WebsiteHealth
	result.Checked = len(assets)
	result.Limited = limited || len(body) > maxHealthHTML
	workers := make(chan struct{}, 6)
	failures := make(chan bool, len(assets))
	var wg sync.WaitGroup
	for _, entry := range assets {
		wg.Go(func() {
			select {
			case <-ctx.Done():
				failures <- true
				return
			case workers <- struct{}{}:
			}
			defer func() { <-workers }()
			resp, err := healthRequest(ctx, client, entry.url, secret)
			if err != nil {
				failures <- true
				return
			}
			defer resp.Body.Close()
			ok := resp.Header.Get(proofHeader) == secret && resp.StatusCode == http.StatusOK && validAssetType(entry.kind, mediaType(resp.Header))
			if ok {
				encoding := resp.Header.Get("Content-Encoding")
				n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, maxHealthAsset+1))
				ok = err == nil && n > 0 && n <= maxHealthAsset && (encoding == "" || encoding == "identity")
			}
			failures <- !ok
		})
	}
	wg.Wait()
	close(failures)
	for failed := range failures {
		if failed {
			result.Failed++
		}
	}
	return result
}

// This client never follows redirects outside the verified HTTPS origin or
// initiates browser/API actions. A redirected request must prove the same route.
func healthRequest(ctx context.Context, client *http.Client, address, secret string) (*http.Response, error) {
	origin, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	for range 5 {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		request.Header.Set(proofHeader, secret)
		request.Header.Set("Cache-Control", "no-cache")
		resp, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
		default:
			return resp, nil
		}
		next, err := resp.Location()
		if err != nil || !sameOrigin(origin, next) || resp.Header.Get(proofHeader) != secret {
			return resp, nil
		}
		resp.Body.Close()
		address = next.String()
	}
	return nil, errors.New("too many website redirects")
}

func sameOrigin(home, target *url.URL) bool {
	return target.User == nil && strings.EqualFold(home.Scheme, target.Scheme) &&
		strings.EqualFold(home.Host, target.Host)
}

func linkedAssets(document *url.URL, body []byte) ([]asset, bool) {
	base := document
	seenBase := false
	limited := false
	var references []asset
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	for kind := tokenizer.Next(); kind != html.ErrorToken; kind = tokenizer.Next() {
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokenizer.Token()
		attr := make(map[string]string, len(token.Attr))
		for _, value := range token.Attr {
			attr[value.Key] = value.Val
		}
		path, kind := "", ""
		switch token.Data {
		case "base":
			if !seenBase && attr["href"] != "" {
				seenBase = true
				if u, err := document.Parse(attr["href"]); err == nil {
					base = u
				}
			}
		case "script":
			path, kind = attr["src"], "script"
		case "img":
			path, kind = attr["src"], "image"
		case "link":
			for _, rel := range strings.Fields(strings.ToLower(attr["rel"])) {
				switch rel {
				case "stylesheet":
					path, kind = attr["href"], "style"
				case "modulepreload":
					path, kind = attr["href"], "script"
				case "preload":
					switch attr["as"] {
					case "font":
						path, kind = attr["href"], "font"
					case "image", "style", "script":
						path, kind = attr["href"], attr["as"]
					}
				}
			}
		}
		if attr["srcset"] != "" || attr["imagesrcset"] != "" {
			limited = true
		}
		if path != "" && len(path) <= 2048 {
			references = append(references, asset{path, kind})
		}
	}
	var result []asset
	seen := map[asset]bool{}
	for _, r := range references {
		ref, err := base.Parse(r.url)
		if err != nil {
			limited = true
			continue
		}
		if ref.Scheme == "data" {
			continue
		}
		if !sameOrigin(document, ref) {
			limited = true
			continue
		}
		ref.Fragment = ""
		entry := asset{ref.String(), r.kind}
		if seen[entry] {
			continue
		}
		if len(result) == maxHealthAssets {
			limited = true
			break
		}
		seen[entry] = true
		result = append(result, entry)
	}
	return result, limited
}

func mediaType(headers http.Header) string {
	name, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	return name
}

func validAssetType(kind, value string) bool {
	switch kind {
	case "style":
		return value == "text/css"
	case "script":
		return strings.HasSuffix(value, "/javascript") || strings.HasSuffix(value, "/ecmascript") || value == "application/x-javascript"
	case "image":
		return strings.HasPrefix(value, "image/")
	case "font":
		return strings.HasPrefix(value, "font/") || strings.HasPrefix(value, "application/font-") || strings.HasPrefix(value, "application/x-font-") || value == "application/vnd.ms-fontobject"
	}
	return false
}
