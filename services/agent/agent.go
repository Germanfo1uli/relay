// Package agent connects a selected local HTTP service to a Relay gateway.
package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
)

type Config struct {
	Server          string
	Name            string
	Token           string
	LocalPort       int
	CAFile          string
	ResolveLoopback bool
}

type Event struct {
	Status    string `json:"status"`
	PublicURL string `json:"public_url,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

type Agent struct {
	config Config
	server *url.URL
	client *http.Client
}

func New(config Config) (*Agent, error) {
	if !protocol.IsLabel(config.Name) || !protocol.IsToken(config.Token) ||
		config.LocalPort < 1 || config.LocalPort > 65535 {
		return nil, errors.New("share requires a valid tunnel name, device token, and local port")
	}
	server, client, err := gatewayClient(config.Server, config.CAFile, config.ResolveLoopback)
	if err != nil {
		return nil, err
	}
	return &Agent{config: config, server: server, client: client}, nil
}

// Run keeps a chosen name registered until the caller cancels or authorization fails.
func (a *Agent) Run(ctx context.Context, report func(Event)) error {
	if report == nil {
		report = func(Event) {}
	}
	defer a.client.CloseIdleConnections()
	report(Event{Status: "connecting"})
	backoff := 250 * time.Millisecond
	for ctx.Err() == nil {
		connected, retry, err := a.serve(ctx, report)
		if ctx.Err() != nil {
			break
		}
		if !retry {
			return err
		}
		report(Event{Status: "reconnecting", Detail: err.Error()})
		if connected >= 10*time.Second {
			backoff = 250 * time.Millisecond
		}
		timer := time.NewTimer(backoff + rand.N(backoff/2))
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		backoff = min(backoff*2, 8*time.Second)
	}
	report(Event{Status: "stopped"})
	return nil
}

func (a *Agent) serve(ctx context.Context, report func(Event)) (time.Duration, bool, error) {
	endpoint := *a.server
	endpoint.Scheme, endpoint.Path = "wss", protocol.AgentPath
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	ws, response, err := websocket.Dial(call, endpoint.String(), &websocket.DialOptions{
		HTTPClient: a.client,
		HTTPHeader: http.Header{
			"Authorization":       {"Bearer " + a.config.Token},
			protocol.TunnelHeader: {a.config.Name},
		},
		Subprotocols: []string{protocol.Subprotocol},
	})
	cancel()
	if err != nil {
		if response != nil {
			status := response.StatusCode
			retry := status == http.StatusConflict || status == http.StatusLocked || status == http.StatusTooManyRequests || status >= 500
			return 0, retry, fmt.Errorf("gateway rejected attachment (HTTP %d)", status)
		}
		var invalidCert *tls.CertificateVerificationError
		return 0, !errors.As(err, &invalidCert), fmt.Errorf("gateway connection: %w", err)
	}
	defer ws.CloseNow()
	publicURL := response.Header.Get(protocol.PublicURLHeader)
	if ws.Subprotocol() != protocol.Subprotocol || !validPublicURL(publicURL, a.config.Name) {
		return 0, false, errors.New("gateway returned an invalid tunnel registration")
	}
	public, _ := url.Parse(publicURL) // validated with the registration
	published := public
	if alias := response.Header.Get(protocol.PublicAliasHeader); alias != "" {
		aliasURL, err := parseHTTPSOrigin(alias)
		_, suffix, _ := strings.Cut(public.Hostname(), ".")
		if err != nil {
			return 0, false, errors.New("gateway returned an invalid publication alias")
		}
		_, aliasSuffix, _ := strings.Cut(aliasURL.Hostname(), ".")
		if aliasSuffix != suffix || aliasURL.Port() != public.Port() {
			return 0, false, errors.New("gateway returned an invalid publication alias")
		}
		published = aliasURL
	}
	if local := response.Header.Get(protocol.LocalPublicURLHeader); local != "" && a.config.ResolveLoopback {
		localURL, err := parseLocalPublication(local)
		if err != nil || localURL.Hostname() != published.Hostname() {
			return 0, false, errors.New("gateway returned an invalid local publication URL")
		}
		published = localURL
	}

	session, err := protocol.StartSession(ctx, ws, false)
	if err != nil {
		return 0, true, err
	}
	defer session.Close()

	ready, cancelReady := context.WithTimeout(ctx, 5*time.Second)
	stream, err := session.AcceptStreamWithContext(ready)
	cancelReady()
	if err != nil {
		return 0, true, fmt.Errorf("waiting for gateway readiness: %w", err)
	}
	_ = stream.SetReadDeadline(time.Now().Add(5 * time.Second))
	frame := make([]byte, len(protocol.ReadyFrame))
	_, err = io.ReadFull(stream, frame)
	_ = stream.Close()
	if err != nil || string(frame) != protocol.ReadyFrame {
		return 0, true, errors.New("gateway did not confirm tunnel readiness")
	}

	local := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(a.config.LocalPort))}
	transport := relayhttp.Transport()
	transport.MaxIdleConnsPerHost = protocol.StreamsPerTunnel
	transport.IdleConnTimeout = 30 * time.Second
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: 3 * time.Second}
		connection, err := dialer.DialContext(ctx, "tcp4", local.Host)
		if err == nil || ctx.Err() != nil {
			return connection, err
		}
		return dialer.DialContext(ctx, "tcp6", net.JoinHostPort("::1", strconv.Itoa(a.config.LocalPort)))
	}
	defer transport.CloseIdleConnections()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	proxy := relayhttp.Proxy(transport, func(request *httputil.ProxyRequest) {
		request.SetURL(local)
		request.Out.Header.Set("X-Forwarded-Host", published.Host)
		request.Out.Header.Set("X-Forwarded-Proto", published.Scheme)
		relayhttp.HMRRequest(logger, "agent_to_origin", request.Out)
	})
	modify := proxy.ModifyResponse
	proxy.ModifyResponse = func(response *http.Response) error {
		relayhttp.HMRResult(logger, "agent_from_origin", response.Request, response.StatusCode, "")
		return modify(response)
	}
	proxyError := proxy.ErrorHandler
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if relayhttp.NextHMRRejected(r, err) {
			relayhttp.HMRResult(logger, "agent_from_origin", r, 0, "next_dev_upgrade_refused")
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Next.js rejected the HMR upgrade. Allow this publication hostname with allowedDevOrigins.", http.StatusForbidden)
			return
		}
		relayhttp.HMRResult(logger, "agent_transport", r, 0, "proxy_error")
		proxyError(w, r, err)
	}
	server := &http.Server{
		ReadHeaderTimeout:            5 * time.Second,
		ReadTimeout:                  25 * time.Second,
		WriteTimeout:                 protocol.RequestTimeout,
		MaxHeaderBytes:               protocol.MaxHeaderBytes,
		DisableGeneralOptionsHandler: true,
		BaseContext:                  func(net.Listener) context.Context { return ctx },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != public.Host {
				http.Error(w, "unrecognized authority", http.StatusMisdirectedRequest)
				return
			}
			if !relayhttp.Prepare(w, r) {
				return
			}
			r = relayhttp.HMRContext(r, true)
			request, cancel := context.WithTimeout(r.Context(), relayhttp.Timeout(w, r))
			defer cancel()
			proxy.ServeHTTP(w, r.WithContext(request))
		}),
	}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()

	start := time.Now()
	report(Event{Status: "connected", PublicURL: published.String()})
	err = server.Serve(relayhttp.LimitListener(session, protocol.StreamsPerTunnel))
	_ = server.Close()
	return time.Since(start), true, fmt.Errorf("agent session ended: %w", err)
}

func validPublicURL(address, name string) bool {
	public, err := parseHTTPSOrigin(address)
	if err != nil {
		return false
	}
	return strings.HasPrefix(public.Hostname(), name+".")
}

func parseLocalPublication(address string) (*url.URL, error) {
	origin, err := url.Parse(address)
	if err != nil || origin.Scheme != "http" {
		return nil, errors.New("invalid loopback publication")
	}
	origin, err = parseHTTPSOrigin("https" + strings.TrimPrefix(address, "http"))
	if err != nil {
		return nil, err
	}
	label, ok := strings.CutSuffix(origin.Hostname(), ".relay.localhost")
	if !ok || !protocol.IsLabel(label) || origin.Port() == "" {
		return nil, errors.New("invalid loopback publication")
	}
	origin.Scheme = "http"
	return origin, nil
}

func validPublicationURL(address, name string, loopback bool) bool {
	if validPublicURL(address, name) {
		return true
	}
	if !loopback {
		return false
	}
	origin, err := parseLocalPublication(address)
	return err == nil && origin.Hostname() == name+".relay.localhost"
}

func parseHTTPSOrigin(address string) (*url.URL, error) {
	origin, err := url.Parse(address)
	if err != nil || origin.Scheme != "https" || origin.User != nil ||
		!protocol.IsDomain(origin.Hostname()) || origin.RawQuery != "" ||
		origin.ForceQuery || origin.Fragment != "" || origin.RawPath != "" ||
		(origin.Path != "" && origin.Path != "/") {
		return nil, errors.New("gateway address must be an HTTPS DNS origin")
	}
	if strings.Contains(origin.Host, ":") {
		port, err := strconv.Atoi(origin.Port())
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("invalid gateway HTTPS port")
		}
	}
	return origin, nil
}

func gatewayClient(address, caFile string, loopback bool) (*url.URL, *http.Client, error) {
	origin, err := parseHTTPSOrigin(address)
	if err != nil {
		return nil, nil, err
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read CA certificate: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, nil, fmt.Errorf("read system trust roots: %w", err)
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, nil, errors.New("CA file contains no valid certificate")
		}
		tlsConfig.RootCAs = pool
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext:            dialer.DialContext,
		TLSClientConfig:        tlsConfig,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  8 * time.Second,
		MaxResponseHeaderBytes: protocol.MaxHeaderBytes,
		IdleConnTimeout:        10 * time.Second,
	}
	if loopback {
		transport.DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, "tcp4", net.JoinHostPort("127.0.0.1", port))
		}
	}
	return origin, &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// Doctor verifies DNS (or the explicit test override), TLS and gateway health.
func Doctor(ctx context.Context, address, caFile string, loopback bool) error {
	origin, client, err := gatewayClient(address, caFile, loopback)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	origin.Path = protocol.HealthPath
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin.String(), nil)
	if err != nil {
		return err
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return fmt.Errorf("gateway health returned HTTP %d", response.StatusCode)
	}
	return nil
}
