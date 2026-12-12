package integration

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/agent"
	"relay.local/relay/services/controlplane"
	"relay.local/relay/services/gateway"
)

const control = "control.relay-control.test"
const domain = "relay-tunnels.test"

type harness struct {
	client      *http.Client
	gateway     *gateway.Gateway
	mailer      *controlplane.MemoryEmailSender
	controlURL  string
	publicPort  string
	caFile      string
	attachments chan net.Conn
}

type connKey struct{}

func newHarness(t *testing.T, tokens map[string]string) *harness {
	return startHarness(t, tokens, nil)
}

func startHarness(t *testing.T, tokens map[string]string, cloud *controlplane.Store) *harness {
	return startHarnessWithAccounts(t, tokens, cloud, nil)
}

func startHarnessWithAccounts(t *testing.T, tokens map[string]string, cloud *controlplane.Store, hosting *controlplane.Hosting) *harness {
	t.Helper()
	cert, ca := certificate(t)
	caFile := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(caFile, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	credentials := make(map[string][sha256.Size]byte, len(tokens))
	for name, token := range tokens {
		credentials[name] = protocol.TokenDigest(token)
	}
	publicDomain := domain
	var localHTTP *httptest.Server
	var localPublicPort int
	if hosting != nil {
		publicDomain = "relay.localhost"
		localHTTP = httptest.NewUnstartedServer(nil)
		t.Cleanup(localHTTP.Close)
		localPublicPort = localHTTP.Listener.Addr().(*net.TCPAddr).Port
	}
	mailer := &controlplane.MemoryEmailSender{}
	gate, err := gateway.New(gateway.Config{
		ControlHost: control, PublicDomain: publicDomain, PublicPort: port, Devices: credentials,
		Cloud: cloud, SingleTenant: hosting == nil, LocalAccounts: hosting != nil, Hosting: hosting, LocalPublicPort: localPublicPort,
		Mailer:   mailer,
		AuthRate: rate.NewLimiter(100, 100),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Close)
	attachments := make(chan net.Conn, len(tokens)+16)
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		return context.WithValue(ctx, connKey{}, conn)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == protocol.AgentPath && strings.HasPrefix(r.Host, control+":") {
			select {
			case attachments <- r.Context().Value(connKey{}).(net.Conn):
			default:
			}
		}
		gate.ServeHTTP(w, r)
	})
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	server.EnableHTTP2 = true
	server.StartTLS()
	if localHTTP != nil {
		localHTTP.Config.Handler = gate
		localHTTP.Start()
	}

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid fixture CA")
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			if _, port, _ := net.SplitHostPort(address); localHTTP != nil && port == strconv.Itoa(localPublicPort) {
				return (&net.Dialer{}).DialContext(ctx, "tcp4", localHTTP.Listener.Addr().String())
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp4", server.Listener.Addr().String())
		},
		TLSClientConfig:     &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
		ForceAttemptHTTP2:   true,
		MaxIdleConnsPerHost: 16,
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &harness{
		client: &http.Client{Transport: transport, Timeout: 12 * time.Second}, gateway: gate, mailer: mailer,
		controlURL: "https://" + net.JoinHostPort(control, strconv.Itoa(port)), publicPort: strconv.Itoa(port),
		caFile: caFile, attachments: attachments,
	}
}

func certificate(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Relay integration test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true,
		KeyUsage:    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{control, "*." + domain, "*.relay.localhost"},
	}
	raw, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{raw}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
}

func newToken(t *testing.T) string {
	t.Helper()
	token, _, err := protocol.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func local(t *testing.T, handler http.HandlerFunc) int {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server.Listener.Addr().(*net.TCPAddr).Port
}

func (h *harness) start(t *testing.T, name, token string, port int) (<-chan agent.Event, <-chan error, context.CancelFunc) {
	t.Helper()
	client, err := agent.New(agent.Config{
		Server: h.controlURL, Token: token, Name: name, LocalPort: port, CAFile: h.caFile, ResolveLoopback: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan agent.Event, 24)
	done := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		done <- client.Run(ctx, func(event agent.Event) { events <- event })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			t.Error("agent did not stop after cancellation")
		}
	})
	return events, done, cancel
}

func event(t *testing.T, events <-chan agent.Event, status string) agent.Event {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case msg := <-events:
			if msg.Status == status {
				return msg
			}
			if msg.Detail != "" {
				t.Logf("agent event: %s %s", msg.Status, msg.Detail)
			}
		case <-deadline:
			t.Fatalf("missing agent event %q", status)
		}
	}
}

func (h *harness) get(t *testing.T, address string, expected int) string {
	t.Helper()
	response, err := h.client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != expected {
		t.Fatalf("GET %s: got status %d, body %s, error %v; want %d", address, response.StatusCode, body, err, expected)
	}
	return string(body)
}

func (h *harness) url(name string) string {
	return "https://" + net.JoinHostPort(name+"."+domain, h.publicPort)
}

func TestHTTPRoundTripAndStreaming(t *testing.T) {
	token := newToken(t)
	h := newHarness(t, map[string]string{"app": token})
	release := make(chan struct{})
	var opened sync.Once
	unblock := func() { opened.Do(func() { close(release) }) }
	port := local(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			fmt.Fprintln(w, "one")
			w.(http.Flusher).Flush()
			select {
			case <-release:
				fmt.Fprintln(w, "two")
			case <-r.Context().Done():
			}
		default:
			size, err := io.Copy(io.Discard, r.Body)
			if err != nil {
				http.Error(w, "upload unreadable", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprintf(w, "%s|%s|%d|%s|%s|%s|%s", r.Method, r.URL.RequestURI(), size,
				r.Host, r.Header.Get("Authorization"), r.Header.Get("Forwarded"), r.Header.Get("X-Forwarded-Host"))
		}
	})
	defer unblock()
	events, _, _ := h.start(t, "app", token, port)
	root := event(t, events, "connected").PublicURL
	if root != h.url("app") {
		t.Fatalf("public URL: %s", root)
	}
	const size = 768 << 10
	request, err := http.NewRequest(http.MethodPatch, root+"/items/a%2Fb?count=1", io.LimitReader(strings.NewReader(strings.Repeat("x", size)), size))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer app-credential")
	request.Header.Set("Forwarded", "host=untrusted.test")
	request.Header.Set("X-Forwarded-Host", "untrusted.test")
	response, err := h.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	expected := fmt.Sprintf("PATCH|/items/a%%2Fb?count=1|%d|127.0.0.1:%d|Bearer app-credential||app.%s:%s", size, port, domain, h.publicPort)
	if err != nil || response.StatusCode != 202 || string(body) != expected {
		t.Fatalf("round trip: %d %q %v; want %q", response.StatusCode, body, err, expected)
	}

	response, err = h.client.Get(root + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	first := make([]byte, len("one\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil || string(first) != "one\n" {
		t.Fatalf("first chunk: %q, %v", first, err)
	}
	unblock()
	tail, err := io.ReadAll(response.Body)
	if err != nil || string(tail) != "two\n" {
		t.Fatalf("stream tail: %q, %v", tail, err)
	}

	request, err = http.NewRequest(http.MethodPost, root+"/upload", strings.NewReader(strings.Repeat("x", protocol.MaxRequestBytes+1)))
	if err != nil {
		t.Fatal(err)
	}
	response, err = h.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request returned %d", response.StatusCode)
	}

	r := io.LimitReader(strings.NewReader(strings.Repeat("x", protocol.MaxRequestBytes+1)), protocol.MaxRequestBytes+1)
	request, err = http.NewRequest(http.MethodPost, root+"/upload", r)
	if err != nil {
		t.Fatal(err)
	}
	response, err = h.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized streamed request returned %d", response.StatusCode)
	}
}

func TestIsolationReconnectAndStop(t *testing.T) {
	alpha, beta := newToken(t), newToken(t)
	h := newHarness(t, map[string]string{"alpha": alpha, "beta": beta})
	port := local(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "local service") })

	if err := agent.Doctor(context.Background(), h.controlURL, "", true); err == nil {
		t.Fatal("doctor trusted an unknown CA")
	}
	if err := agent.Doctor(context.Background(), h.controlURL, h.caFile, true); err != nil {
		t.Fatal(err)
	}
	h.get(t, h.url("alpha"), http.StatusNotFound)
	h.get(t, h.url("unknown"), http.StatusNotFound)
	h.get(t, h.url("alpha")+protocol.AgentPath, http.StatusNotFound)

	events, done, stop := h.start(t, "alpha", alpha, port)
	address := event(t, events, "connected").PublicURL
	attachment := <-h.attachments
	if body := h.get(t, address, http.StatusOK); body != "local service" {
		t.Fatalf("wrong upstream body: %q", body)
	}
	h.get(t, h.url("beta"), http.StatusNotFound)
	_, forbidden, _ := h.start(t, "beta", alpha, port)
	select {
	case err := <-forbidden:
		if err == nil || !strings.Contains(err.Error(), "401") {
			t.Fatalf("expected authorization error, got %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("foreign credential accepted or retried")
	}

	// A browser upgrade cannot register an agent, even with credentials.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ws, res, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(h.controlURL, "https")+protocol.AgentPath,
		&websocket.DialOptions{
			HTTPClient: &http.Client{Transport: &http.Transport{
				DialContext:     h.client.Transport.(*http.Transport).DialContext,
				TLSClientConfig: h.client.Transport.(*http.Transport).TLSClientConfig,
			}},
			HTTPHeader: http.Header{
				"Origin": {"https://foreign.test"}, "Authorization": {"Bearer " + beta},
				protocol.TunnelHeader: {"beta"},
			},
			Subprotocols: []string{protocol.Subprotocol},
		})
	if ws != nil {
		_ = ws.CloseNow()
	}
	if err == nil || res == nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("browser registration: response %v, error %v", res, err)
	}

	_ = attachment.Close()
	event(t, events, "reconnecting")
	if next := event(t, events, "connected").PublicURL; next != address {
		t.Fatalf("address changed after connection loss: %s -> %s", address, next)
	}
	h.get(t, address, http.StatusOK)
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		res, err := h.client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("route stayed active after stop: %d", res.StatusCode)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConcurrentRequestsAndCancel(t *testing.T) {
	token := newToken(t)
	h := newHarness(t, map[string]string{"parallel": token})
	arrived := make(chan struct{}, protocol.StreamsPerTunnel)
	canceled := make(chan struct{})
	release := make(chan struct{})
	var opened sync.Once
	unblock := func() { opened.Do(func() { close(release) }) }
	port := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cancel" {
			arrived <- struct{}{}
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-release:
			}
			return
		}
		arrived <- struct{}{}
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})
	defer unblock()
	events, _, _ := h.start(t, "parallel", token, port)
	url := event(t, events, "connected").PublicURL
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url+"/cancel", nil)
	go func() {
		res, err := h.client.Do(req)
		if err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("cancel request never reached local origin")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("client cancellation did not reach local origin")
	}

	// A second agent must never displace the active registration.
	events, _, _ = h.start(t, "parallel", token, port)
	if conflict := event(t, events, "reconnecting"); !strings.Contains(conflict.Detail, "409") {
		t.Fatalf("duplicate registration: %v", conflict)
	}
	results := make(chan error, protocol.StreamsPerTunnel)
	for range protocol.StreamsPerTunnel {
		go func() {
			res, err := h.client.Get(url)
			if err == nil {
				res.Body.Close()
				if res.StatusCode != http.StatusNoContent {
					err = fmt.Errorf("concurrent request status %d", res.StatusCode)
				}
			}
			results <- err
		}()
	}
	for i := range protocol.StreamsPerTunnel {
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d parallel requests reached the upstream", i)
		}
	}
	h.get(t, url, http.StatusTooManyRequests)
	unblock()
	for range protocol.StreamsPerTunnel {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
}

func TestOneHundredTunnels(t *testing.T) {
	if testing.Short() {
		t.Skip("local load test")
	}
	const count = 100
	tokens := make(map[string]string, count)
	for i := range count {
		tokens[fmt.Sprintf("load-%03d", i)] = newToken(t)
	}
	payload := strings.Repeat("r", 1024)
	h := newHarness(t, tokens)
	port := local(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, payload) })
	eventStreams := make([]<-chan agent.Event, 0, count)
	setup := time.Now()
	for name, token := range tokens {
		events, _, _ := h.start(t, name, token, port)
		eventStreams = append(eventStreams, events)
	}
	urls := make([]string, 0, count)
	for _, events := range eventStreams {
		urls = append(urls, event(t, events, "connected").PublicURL)
	}
	ready := time.Since(setup)

	type sample struct {
		elapsed time.Duration
		err     error
	}
	results := make(chan sample, count)
	start := make(chan struct{})
	for _, url := range urls {
		go func() {
			<-start
			now := time.Now()
			res, err := h.client.Get(url)
			if err == nil {
				var body []byte
				body, err = io.ReadAll(res.Body)
				res.Body.Close()
				if err == nil && (res.StatusCode != 200 || !bytes.Equal(body, []byte(payload))) {
					err = fmt.Errorf("%s returned %d with %d bytes", url, res.StatusCode, len(body))
				}
			}
			results <- sample{time.Since(now), err}
		}()
	}
	close(start)
	samples := make([]time.Duration, 0, count)
	for range count {
		res := <-results
		if res.err != nil {
			t.Error(res.err)
		}
		samples = append(samples, res.elapsed)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	t.Logf("registered %d tunnels in %s; 100 cold TLS requests, 1 KiB responses: p50=%s p95=%s",
		count, ready.Round(time.Millisecond), samples[49].Round(time.Microsecond), samples[94].Round(time.Microsecond))
}
