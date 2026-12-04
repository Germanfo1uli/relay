package providers

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
)

// quickBridge forwards only to the loopback address selected by the user. It
// adds a private response marker for Relay's own HTTPS checks after the local
// service has responded, so a provider error page cannot count as success.
const originFaultHeader = "X-Relay-Origin-Fault"

type quickBridge struct {
	listener        net.Listener
	server          *http.Server
	transport       *http.Transport
	host            atomic.Value
	allowOriginHost bool
	capture         atomic.Bool
	traffic         chan Traffic
}

type traceKey struct{}

type quickTrace struct {
	started    time.Time
	path       string
	proof      bool
	publicHost string
}

func newQuickBridge(ctx context.Context, local, secret string, allowOriginHost bool) (*quickBridge, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	bridge := &quickBridge{listener: listener, allowOriginHost: allowOriginHost, traffic: make(chan Traffic, 48)}
	bridge.host.Store("")
	bridge.capture.Store(true)
	origin, _ := url.Parse(local)
	transport := relayhttp.Transport()
	bridge.transport = transport
	transport.MaxIdleConnsPerHost = 16
	transport.IdleConnTimeout = 30 * time.Second
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: 4 * time.Second}
		return dialer.DialContext(ctx, "tcp", origin.Host)
	}
	proxy := relayhttp.Proxy(transport, func(request *httputil.ProxyRequest) {
		request.SetURL(origin)
		request.Out.Host = origin.Host
		request.Out.Header.Del(proofHeader)
		request.Out.Header.Del(originFaultHeader)
		request.Out.Header.Set("X-Forwarded-Host", request.In.Context().Value(traceKey{}).(quickTrace).publicHost)
		request.Out.Header.Set("X-Forwarded-Proto", "https")
		request.Out.Header.Del("Cf-Connecting-Ip")
		request.Out.Header.Del("True-Client-Ip")
	})
	bound := proxy.ModifyResponse
	proxy.ModifyResponse = func(response *http.Response) error {
		response.Header.Del(proofHeader)
		response.Header.Del(originFaultHeader)
		if err := bound(response); err != nil {
			return err
		}
		trace := response.Request.Context().Value(traceKey{}).(quickTrace)
		if trace.proof {
			response.Header.Set(proofHeader, secret)
			response.Header.Set("Cache-Control", "private, no-store")
		}
		bridge.record(response.Request, response.StatusCode, response.ContentLength, response.Header)
		return nil
	}
	onError := proxy.ErrorHandler
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		bridge.record(r, http.StatusBadGateway, -1, nil)
		if r.Context().Value(traceKey{}).(quickTrace).proof {
			code := "originUnavailable"
			if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
				code = "originTimeout"
			}
			w.Header().Set(proofHeader, secret)
			w.Header().Set(originFaultHeader, code)
			w.Header().Set("Cache-Control", "no-store")
		}
		onError(w, r, err)
	}

	slots := make(chan struct{}, 40)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := bridge.host.Load().(string)
		// cloudflared may rewrite Host to the exact loopback origin. SSH
		// providers preserve the public Host and continue to match that alone.
		originHost := bridge.allowOriginHost && r.Host == bridge.listener.Addr().String()
		if host == "" || (!originHost && !strings.EqualFold(host, r.Host)) {
			http.NotFound(w, r)
			return
		}
		wait := time.NewTimer(2 * time.Second)
		defer wait.Stop()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-r.Context().Done():
			return
		case <-wait.C:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "local tunnel busy", http.StatusTooManyRequests)
			return
		}
		if !relayhttp.Prepare(w, r) {
			return
		}

		diagnostic := subtle.ConstantTimeCompare([]byte(r.Header.Get(proofHeader)), []byte(secret)) == 1
		path := r.URL.EscapedPath()
		if len(path) > 256 {
			path = path[:256] + "…"
		}
		trace := quickTrace{started: time.Now(), path: path, proof: diagnostic, publicHost: host}
		request, cancel := context.WithTimeout(r.Context(), relayhttp.Timeout(w, r))
		defer cancel()
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(request, traceKey{}, trace)))
	})
	bridge.server = &http.Server{
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      40 * time.Second,
		IdleTimeout:       15 * time.Second,
		MaxHeaderBytes:    protocol.MaxHeaderBytes,
	}
	go func() { _ = bridge.server.Serve(relayhttp.LimitListener(listener, 96)) }()
	return bridge, nil
}

func (bridge *quickBridge) close() {
	_ = bridge.server.Close()
	bridge.transport.CloseIdleConnections()
}

func (bridge *quickBridge) record(r *http.Request, status int, length int64, headers http.Header) {
	if !bridge.capture.Load() {
		return
	}
	trace := r.Context().Value(traceKey{}).(quickTrace)
	event := Traffic{
		Method: r.Method, Path: trace.path, Status: status,
		ElapsedMS: time.Since(trace.started).Milliseconds(), AtMS: trace.started.UnixMilli(),
		Bytes: length, Diagnostic: trace.proof,
		RequestHeaders: visibleHeaders(r.Header), ResponseHeaders: visibleHeaders(headers),
	}
	select {
	case bridge.traffic <- event:
	default:
	}
}

// The inspector retains bounded protocol metadata. Free-form headers, cookie
// values, credentials and URLs are excluded, including from the native pipe.
func visibleHeaders(headers http.Header) map[string]string {
	result := make(map[string]string)
	for _, key := range []string{"Accept", "Content-Type", "Content-Length", "Content-Encoding", "Transfer-Encoding", "Upgrade"} {
		if value := headers.Get(key); value != "" {
			result[key] = strings.ToValidUTF8(value[:min(len(value), 128)], "�")
		}
	}
	for _, key := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie"} {
		if headers.Get(key) != "" {
			result[key] = "[redacted]"
		}
	}
	return result
}
