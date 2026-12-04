package providers

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPublicRouteRequiresOriginResponse(t *testing.T) {
	ctx := t.Context()
	var broken atomic.Bool
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(proofHeader) != "" {
			t.Error("route proof leaked to local app")
		}
		if host := r.Header.Get("X-Forwarded-Host"); host != "" && host != "test.trycloudflare.com" {
			t.Error("public authority not conveyed")
		}
		if broken.Load() {
			http.Redirect(w, r, "http://localhost:3000/login", http.StatusFound)
			return
		}
		fmt.Fprint(w, "served by origin")
	}))
	defer origin.Close()
	bridge, err := newQuickBridge(ctx, origin.URL, "private-check", true)
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.close()
	bridge.host.Store("test.trycloudflare.com")

	var isEdgeError atomic.Bool
	bridgeClient := probeClient()
	defer bridgeClient.CloseIdleConnections()
	wrongHost, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+bridge.listener.Addr().String()+"/", nil)
	wrongHost.Host = "other.trycloudflare.com"
	wrongHost.Header.Set("X-Forwarded-Host", "test.trycloudflare.com")
	wrong, err := bridgeClient.Do(wrongHost)
	if err != nil {
		t.Fatal(err)
	}
	wrong.Body.Close()
	if wrong.StatusCode != http.StatusNotFound {
		t.Fatalf("unassigned Host accepted: %d", wrong.StatusCode)
	}
	edge := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isEdgeError.Load() {
			fmt.Fprint(w, "an unrelated 200 from edge")
			return
		}
		request, _ := http.NewRequestWithContext(r.Context(), r.Method, "http://"+bridge.listener.Addr().String()+r.URL.Path, nil)
		request.Host = bridge.listener.Addr().String()
		request.Header.Set(proofHeader, r.Header.Get(proofHeader))
		response, err := bridgeClient.Do(request)
		if err != nil {
			t.Error(err)
			return
		}
		defer response.Body.Close()
		w.Header().Set(proofHeader, response.Header.Get(proofHeader))
		w.Header().Set("Location", response.Header.Get("Location"))
		w.WriteHeader(response.StatusCode)
	}))
	defer edge.Close()
	client := edge.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if event := checkWebsite(ctx, client, edge.URL, origin.URL, "private-check", false); event.Status != "published" || event.HTTPStatus != 200 {
		t.Fatalf("unexpected success event %+v", event)
	}
	incoming := <-bridge.traffic
	if incoming.Path != "/" || !incoming.Diagnostic || incoming.Status != 200 {
		t.Fatalf("invalid trace %+v", incoming)
	}
	broken.Store(true)
	if event := checkWebsite(ctx, client, edge.URL, origin.URL, "private-check", false); event.Code != "localhostRedirect" {
		t.Fatalf("expected redirect diagnostic, got %+v", event)
	}
	broken.Store(false)
	isEdgeError.Store(true)
	if event := checkWebsite(ctx, client, edge.URL, origin.URL, "private-check", false); event.Status == "published" {
		t.Fatalf("edge page incorrectly indicated publication: %+v", event)
	}
}

func TestCloudflaredOutputAcceptsOnlyProviderAddress(t *testing.T) {
	results := make(chan string, 1)
	p := &providerOutput{ctx: context.Background(), addresses: results}
	content := strings.Repeat("x", 9000) + " https://ignore.trycloudflare.com\nhttps://sub.trycloudflare.com.other\n"
	if n, err := p.Write([]byte(content)); n != len(content) || err != nil {
		t.Fatal("output writer returned partial count")
	}
	p.Write([]byte("generated https://test-1.trycloud"))
	p.Write([]byte("flare.com |\n"))
	select {
	case address := <-results:
		if address != "https://test-1.trycloudflare.com" {
			t.Fatal(address)
		}
	default:
		t.Fatal("valid URL was not detected")
	}
	if loopsBack("https://example.test/") || !loopsBack("https://"+net.JoinHostPort("::1", "3000")) {
		t.Fatal("incorrect redirect classification")
	}
}

func TestSSHProviderAcceptsOnlyProviderHostsAndMasksHeaders(t *testing.T) {
	endpoint := sshEndpoints["localhost-run"]
	if !endpoint.accepts("aa123.app.lhr.life") || endpoint.accepts("admin.localhost.run") || endpoint.accepts("a.app.lhr.life.evil.test") {
		t.Fatal("wrong public domain validation")
	}
	headers := http.Header{"Authorization": {"Bearer sensitive"}, "Cookie": {"secret"}, "Content-Type": {"text/plain"}, "X-Secret": {"other"}}
	public := visibleHeaders(headers)
	if public["Authorization"] != "[redacted]" || public["Cookie"] != "[redacted]" || public["X-Secret"] != "" || public["Content-Type"] != "text/plain" {
		t.Fatalf("unexpected inspected headers: %+v", public)
	}
}
