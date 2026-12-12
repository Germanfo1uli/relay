// Package gateway terminates authenticated agent sessions and serves public HTTP.
package gateway

import (
	"context"
	"crypto/sha256"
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
	"golang.org/x/time/rate"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/controlplane"
)

const maxPublicRequests = 256

type Config struct {
	ControlHost     string
	PublicDomain    string
	PublicPort      int
	TrustedProxy    netip.Addr
	Devices         map[string][sha256.Size]byte
	Cloud           *controlplane.Store
	Hosting         *controlplane.Hosting
	Mailer          controlplane.EmailSender
	AuthRate        *rate.Limiter
	SingleTenant    bool
	LocalAccounts   bool
	LocalPublicPort int
	Logger          *slog.Logger
}

type Gateway struct {
	config Config

	mu         sync.Mutex
	draining   bool
	slots      map[string]*tunnel
	aliases    map[string]string
	lookup     *rate.Limiter
	authTokens float64
	lastAuth   time.Time
	public     chan struct{}
	cloud      *controlplane.API
}

type tunnel struct {
	account       int64
	deviceSession [sha256.Size]byte
	session       *yamux.Session
	address       string
	proxy         *httputil.ReverseProxy
	requests      chan struct{}
	budget        float64
	refill        time.Time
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
	if config.LocalPublicPort != 0 && (!config.LocalAccounts || config.Cloud == nil ||
		config.LocalPublicPort < 1024 || config.LocalPublicPort > 65535 || config.LocalPublicPort == config.PublicPort) {
		return nil, errors.New("HTTP preview requires a distinct local accounts port")
	}

	if config.Cloud == nil && (len(config.Devices) == 0 || len(config.Devices) > 1024) {
		return nil, errors.New("configure between 1 and 1024 tunnel credentials")
	}
	if config.Cloud != nil {
		if len(config.Devices) != 0 || len(config.PublicDomain) > 215 {
			return nil, errors.New("managed credentials require a separate gateway and a shorter publication domain")
		}
		if config.LocalAccounts && (!strings.HasSuffix(config.ControlHost, ".test") || config.PublicDomain != "relay.localhost" || config.TrustedProxy.IsValid()) {
			return nil, errors.New("invalid local accounts domains")
		}
		if err := controlplane.CheckDomains(config.ControlHost, config.PublicDomain, config.SingleTenant || config.LocalAccounts); err != nil {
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
		config: config, slots: make(map[string]*tunnel), aliases: make(map[string]string), lookup: rate.NewLimiter(180, 192),
		public: make(chan struct{}, maxPublicRequests), authTokens: 128, lastAuth: time.Now(),
	}
	if config.Cloud != nil {
		authRate := config.AuthRate
		if authRate == nil {
			authRate = rate.NewLimiter(2, 10)
		}
		gateway.cloud = &controlplane.API{Store: config.Cloud, Hosting: config.Hosting,
			Mailer:    config.Mailer,
			AuthRate:  authRate,
			PublicURL: gateway.publicationURL,
			Active:    gateway.active, Disconnect: gateway.disconnect,
			DisconnectSession: gateway.disconnectSession, Registration: !config.SingleTenant,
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
	address := name
	g.mu.Lock()
	if alias := g.aliases[address]; alias != "" {
		name = alias
	}
	slot := g.slots[name]
	draining := g.draining
	ready := slot != nil && slot.session != nil && slot.address == address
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
		if g.config.Hosting != nil && controlplane.ValidAddress(address) && g.lookup.Allow() {
			query, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
			defer cancel()
			if kind, site, err := g.config.Cloud.ResolveAddress(query, address); err == nil && kind == controlplane.StaticAddress {
				g.config.Hosting.ServePublic(w, r, site)
				return
			}
		}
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
	r = relayhttp.HMRContext(r, r.TLS == nil)
	relayhttp.HMRRequest(g.config.Logger, "gateway_ingress", r)
	ctx, cancel := context.WithTimeout(r.Context(), relayhttp.Timeout(w, r))
	defer cancel()
	slot.proxy.ServeHTTP(w, r.WithContext(ctx))
}

func (g *Gateway) publicationURL(name string) string {
	host := name + "." + g.config.PublicDomain
	if g.config.LocalPublicPort != 0 {
		return "http://" + net.JoinHostPort(host, strconv.Itoa(g.config.LocalPublicPort))
	}
	return "https://" + g.authority(host)
}

func (g *Gateway) requestHost(r *http.Request) (string, bool) {
	host := r.Host
	if r.TLS == nil && g.config.LocalPublicPort != 0 {
		remote, remoteErr := netip.ParseAddrPort(r.RemoteAddr)
		local, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if remoteErr == nil && remote.Addr().IsLoopback() && local != nil && local.IP.IsLoopback() && local.Port == g.config.LocalPublicPort {
			name, port, err := net.SplitHostPort(host)
			name = strings.ToLower(name)
			return name, err == nil && protocol.IsDomain(name) && port == strconv.Itoa(local.Port) &&
				strings.HasSuffix(name, "."+g.config.PublicDomain)
		}
	}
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
	actual := protocol.TokenDigest(token)
	account, limited, deviceSession, err := g.attachment(r.Context(), name, actual)
	if errors.Is(err, controlplane.ErrDenied) {
		invalidCredential(w)
		return
	}
	if errors.Is(err, controlplane.ErrSuspended) {
		http.Error(w, "publication disabled", http.StatusLocked)
		return
	}
	if err != nil {
		http.Error(w, "credential store unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get("Sec-WebSocket-Protocol") != protocol.Subprotocol {
		http.Error(w, "unsupported tunnel protocol", http.StatusBadRequest)
		return
	}
	slot := &tunnel{account: account, requests: make(chan struct{}, protocol.StreamsPerTunnel), budget: liveBurst, refill: time.Now()}
	if deviceSession {
		slot.deviceSession = actual
	}
	g.mu.Lock()
	if limited {
		for _, other := range g.slots {
			if other.account == account && (other.session == nil || !other.session.IsClosed()) {
				g.mu.Unlock()
				http.Error(w, "active host limit reached", http.StatusForbidden)
				return
			}
		}
	}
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
		if slot.address != name && g.aliases[slot.address] == name {
			delete(g.aliases, slot.address)
		}
		g.mu.Unlock()
	}()

	address := name
	if g.cloud != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		address, err = g.config.Cloud.AddressFor(ctx, controlplane.LiveAddress, name)
		if err != nil {
			http.Error(w, "address store unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	authority := g.authority(name + "." + g.config.PublicDomain)
	publicAuthority := g.authority(address + "." + g.config.PublicDomain)
	w.Header().Set(protocol.PublicURLHeader, "https://"+authority)
	if address != name {
		w.Header().Set(protocol.PublicAliasHeader, "https://"+publicAuthority)
	}
	if g.config.LocalPublicPort != 0 {
		w.Header().Set(protocol.LocalPublicURLHeader, g.publicationURL(address))
	}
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
		if id := relayhttp.HMRTrace(request.In.Context()); id != "" {
			request.Out.Header.Set(relayhttp.HMRTraceHeader, id)
		}
	})
	modify := proxy.ModifyResponse
	proxy.ModifyResponse = func(response *http.Response) error {
		if g.cloud != nil {
			response.Header.Set("Cache-Control", "private, no-store")
		}
		relayhttp.HMRResult(g.config.Logger, "gateway_from_agent", response.Request, response.StatusCode, "")
		return modify(response)
	}
	proxyError := proxy.ErrorHandler
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		relayhttp.HMRResult(g.config.Logger, "gateway_transport", r, 0, "proxy_error")
		proxyError(w, r, err)
	}

	g.mu.Lock()
	if g.draining {
		g.mu.Unlock()
		return
	}
	slot.session, slot.proxy, slot.address = session, proxy, address
	if address != name {
		g.aliases[address] = name
	}
	g.mu.Unlock()
	if g.cloud != nil {
		if _, _, _, err := g.attachment(context.Background(), name, actual); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if latest, err := g.config.Cloud.AddressFor(ctx, controlplane.LiveAddress, name); err != nil || latest != address {
			return
		}
	}
	if g.cloud != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = g.config.Cloud.MarkPublished(ctx, name)
		cancel()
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
