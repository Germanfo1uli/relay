// Package gateway terminates authenticated agent sessions and serves public HTTP.
package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/controlplane"
)

const maxPublicRequests = 256

type Config struct {
	ControlHost  string
	PublicDomain string
	PublicPort   int
	TrustedProxy netip.Addr
	Devices      map[string][sha256.Size]byte
	Cloud        *controlplane.Store
	Hosting      *controlplane.Hosting
	SingleTenant bool
	Logger       *slog.Logger
}

type Gateway struct {
	config Config

	mu         sync.Mutex
	draining   bool
	slots      map[string]*tunnel
	authTokens float64
	lastAuth   time.Time
	public     chan struct{}
	cloud      *controlplane.API
}

type tunnel struct {
	session  *yamux.Session
	proxy    *httputil.ReverseProxy
	requests chan struct{}
	budget   float64
	refill   time.Time
}

func New(config Config) (*Gateway, error) {
	if !protocol.IsDomain(config.ControlHost) || !protocol.IsDomain(config.PublicDomain) ||
		config.ControlHost == config.PublicDomain ||
		strings.HasSuffix(config.ControlHost, "."+config.PublicDomain) ||
		strings.HasSuffix(config.PublicDomain, "."+config.ControlHost) {
		return nil, errors.New("use separate valid control and tunnel domains")
	}
	if config.PublicPort < 1 || config.PublicPort > 65535 {
		return nil, errors.New("public port must be in 1–65535")
	}
	if config.Cloud == nil && (len(config.Devices) == 0 || len(config.Devices) > 1024) {
		return nil, errors.New("configure between 1 and 1024 tunnel credentials")
	}
	if config.Cloud != nil {
		if len(config.Devices) != 0 || len(config.PublicDomain) > 215 {
			return nil, errors.New("managed credentials require a separate gateway and a shorter publication domain")
		}
		if err := controlplane.CheckDomains(config.ControlHost, config.PublicDomain, config.SingleTenant); err != nil {
			return nil, err
		}
	}
	owned := make(map[string][sha256.Size]byte, len(config.Devices))
	digests := make(map[[sha256.Size]byte]bool, len(config.Devices))
	for name, digest := range config.Devices {
		if !protocol.IsLabel(name) || len(name)+1+len(config.PublicDomain) > 253 ||
			digest == ([sha256.Size]byte{}) || digests[digest] {
			return nil, fmt.Errorf("invalid tunnel name or duplicate/missing credential for %q", name)
		}
		owned[name] = digest
		digests[digest] = true
	}
	config.Devices = owned
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	gateway := &Gateway{
		config: config, slots: make(map[string]*tunnel),
		public: make(chan struct{}, maxPublicRequests), authTokens: 128, lastAuth: time.Now(),
	}
	if config.Cloud != nil {
		gateway.cloud = &controlplane.API{Store: config.Cloud, Hosting: config.Hosting,
			PublicURL: func(name string) string { return "https://" + gateway.authority(name+"."+config.PublicDomain) },
			Active:    gateway.active, Disconnect: gateway.disconnect,
		}
	}
	return gateway, nil
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, ok := g.requestHost(r)
	if !ok {
		http.Error(w, "unrecognized authority", http.StatusMisdirectedRequest)
		return
	}
	if host == g.config.ControlHost {
		w.Header().Set("Cache-Control", "no-store")
		g.control(w, r)
		return
	}
	name, found := strings.CutSuffix(host, "."+g.config.PublicDomain)
	if !found || !protocol.IsLabel(name) {
		http.NotFound(w, r)
		return
	}
	g.mu.Lock()
	slot := g.slots[name]
	draining := g.draining
	ready := slot != nil && slot.session != nil
	g.mu.Unlock()
	if draining {
		http.Error(w, "gateway shutting down", http.StatusServiceUnavailable)
		return
	}
	if g.config.Hosting != nil && strings.HasPrefix(name, controlplane.StaticPrefix) {
		g.config.Hosting.ServePublic(w, r, name)
		return
	}
	if !ready || slot.session.IsClosed() {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	select {
	case g.public <- struct{}{}:
		defer func() { <-g.public }()
	default:
		busy(w)
		return
	}
	wait := time.NewTimer(1200 * time.Millisecond)
	defer wait.Stop()
	select {
	case slot.requests <- struct{}{}:
		defer func() { <-slot.requests }()
	case <-r.Context().Done():
		return
	case <-wait.C:
		busy(w)
		return
	}
	if g.cloud != nil && !g.allowPublic(slot) {
		busy(w)
		return
	}
	if g.cloud != nil && !g.authorizePublic(w, r, name) {
		return
	}
	if !relayhttp.Prepare(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), relayhttp.Timeout(w, r))
	defer cancel()
	slot.proxy.ServeHTTP(w, r.WithContext(ctx))
}

func (g *Gateway) requestHost(r *http.Request) (string, bool) {
	host := r.Host
	if strings.Contains(host, ":") {
		var port string
		var err error
		host, port, err = net.SplitHostPort(host)
		if err != nil || port != strconv.Itoa(g.config.PublicPort) {
			return "", false
		}
	}
	host = strings.ToLower(host)
	if !protocol.IsDomain(host) {
		return "", false
	}
	if r.TLS != nil {
		return host, strings.EqualFold(r.TLS.ServerName, host)
	}
	address, err := netip.ParseAddrPort(r.RemoteAddr)
	protos := r.Header.Values("X-Forwarded-Proto")
	return host, err == nil && g.config.TrustedProxy.IsValid() &&
		address.Addr().Unmap() == g.config.TrustedProxy.Unmap() &&
		len(protos) == 1 && protos[0] == "https"
}

func (g *Gateway) control(w http.ResponseWriter, r *http.Request) {
	switch {
	case g.cloud != nil && strings.HasPrefix(r.URL.Path, controlplane.Prefix):
		if !g.allowAuth() {
			busy(w)
			return
		}
		g.cloud.ServeHTTP(w, r)
	case r.Method == http.MethodGet && r.URL.Path == protocol.HealthPath:
		g.mu.Lock()
		draining := g.draining
		g.mu.Unlock()
		if draining || (g.cloud != nil && !g.cloudReady(r.Context())) {
			http.Error(w, "gateway shutting down", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == protocol.AgentPath && r.URL.RawQuery == "" &&
		!r.URL.IsAbs() && r.ContentLength == 0 && len(r.TransferEncoding) == 0:
		g.attach(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (g *Gateway) attach(w http.ResponseWriter, r *http.Request) {
	if !g.allowAuth() {
		busy(w)
		return
	}
	if len(r.Header.Values("Origin")) != 0 {
		http.Error(w, "browser attachment forbidden", http.StatusForbidden)
		return
	}
	name := r.Header.Get(protocol.TunnelHeader)
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if len(r.Header.Values(protocol.TunnelHeader)) != 1 || len(r.Header.Values("Authorization")) != 1 ||
		!bearer || !protocol.IsToken(token) || !protocol.IsLabel(name) {
		invalidCredential(w)
		return
	}
	expected, exists, err := g.credential(r.Context(), name)
	if err != nil {
		http.Error(w, "credential store unavailable", http.StatusServiceUnavailable)
		return
	}
	actual := protocol.TokenDigest(token)
	digestMatches := subtle.ConstantTimeCompare(expected[:], actual[:]) == 1
	if !digestMatches || !exists {
		invalidCredential(w)
		return
	}
	if r.Header.Get("Sec-WebSocket-Protocol") != protocol.Subprotocol {
		http.Error(w, "unsupported tunnel protocol", http.StatusBadRequest)
		return
	}
	slot := &tunnel{requests: make(chan struct{}, protocol.StreamsPerTunnel), budget: liveBurst, refill: time.Now()}
	g.mu.Lock()
	switch {
	case g.draining:
		g.mu.Unlock()
		http.Error(w, "gateway shutting down", http.StatusServiceUnavailable)
		return
	case g.slots[name] != nil:
		g.mu.Unlock()
		http.Error(w, "tunnel already connected", http.StatusConflict)
		return
	case len(g.slots) >= 1024:
		g.mu.Unlock()
		busy(w)
		return
	default:
		g.slots[name] = slot
		g.mu.Unlock()
	}
	defer func() {
		g.mu.Lock()
		delete(g.slots, name)
		g.mu.Unlock()
	}()

	authority := g.authority(name + "." + g.config.PublicDomain)
	w.Header().Set(protocol.PublicURLHeader, "https://"+authority)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{protocol.Subprotocol}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	// A hijacked connection outlives the inbound HTTP request's deadlines.
	session, err := protocol.StartSession(context.Background(), ws, true)
	if err != nil {
		return
	}
	defer session.Close()
	if err := session.GoAway(); err != nil {
		return
	}

	readyStream, err := session.OpenStream()
	if err != nil {
		return
	}
	defer readyStream.Close()

	transport := relayhttp.Transport()
	transport.DisableKeepAlives = true
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return session.OpenStream()
	}
	defer transport.CloseIdleConnections()
	proxy := relayhttp.Proxy(transport, func(request *httputil.ProxyRequest) {
		request.SetURL(&url.URL{Scheme: "http", Host: "relay.internal"})
		request.Out.Host = authority
	})
	if g.cloud != nil {
		modify := proxy.ModifyResponse
		proxy.ModifyResponse = func(response *http.Response) error {
			response.Header.Set("Cache-Control", "private, no-store")
			return modify(response)
		}
	}

	g.mu.Lock()
	if g.draining {
		g.mu.Unlock()
		return
	}
	slot.session, slot.proxy = session, proxy
	g.mu.Unlock()
	if g.cloud != nil {
		recheck, authorized, err := g.credential(context.Background(), name)
		if err != nil || !authorized || subtle.ConstantTimeCompare(recheck[:], actual[:]) != 1 {
			return
		}
	}
	_ = readyStream.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(readyStream, protocol.ReadyFrame); err != nil {
		return
	}
	_ = readyStream.Close()
	g.config.Logger.Info("agent connected", "tunnel", name)
	<-session.CloseChan()
	g.config.Logger.Info("agent disconnected", "tunnel", name)
}

func (g *Gateway) authority(host string) string {
	if g.config.PublicPort == 443 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(g.config.PublicPort))
}

func (g *Gateway) allowAuth() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.authTokens = min(128, g.authTokens+now.Sub(g.lastAuth).Seconds()*25)
	g.lastAuth = now
	if g.authTokens < 1 {
		return false
	}
	g.authTokens--
	return true
}

func busy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "gateway busy", http.StatusTooManyRequests)
}

// BeginDrain prevents fresh attachments and requests, leaving work already admitted intact.
func (g *Gateway) BeginDrain() {
	g.mu.Lock()
	g.draining = true
	g.mu.Unlock()
}

// Close disconnects remaining agent sessions after the HTTP server drains.
func (g *Gateway) Close() {
	g.BeginDrain()
	g.mu.Lock()
	sessions := make([]*yamux.Session, 0, len(g.slots))
	for _, slot := range g.slots {
		if slot.session != nil {
			sessions = append(sessions, slot.session)
		}
	}
	g.mu.Unlock()

	var wait sync.WaitGroup
	for _, session := range sessions {
		wait.Go(func() { _ = session.Close() })
	}
	wait.Wait()
}
