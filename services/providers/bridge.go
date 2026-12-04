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
type quickBridge struct {
	listener net.Listener
	server   *http.Server
	host     atomic.Value
	traffic  chan Traffic
}

type traceKey struct{}

type quickTrace struct {
	started time.Time
	path    string
	proof   bool
}

func newQuickBridge(ctx context.Context, local, secret string) (*quickBridge, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	bridge := &quickBridge{listener: listener, traffic: make(chan Traffic, 48)}
	bridge.host.Store("")
	origin, _ := url.Parse(local)
	transport := relayhttp.Transport()
	transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: 4 * time.Second}
		return dialer.DialContext(ctx, "tcp4", origin.Host)
	}
	proxy := relayhttp.Proxy(transport, func(request *httputil.ProxyRequest) {
		request.SetURL(origin)
		request.Out.Host = origin.Host
		request.Out.Header.Del(proofHeader)
		request.Out.Header.Set("X-Forwarded-Host", request.In.Host)
		request.Out.Header.Set("X-Forwarded-Proto", "https")
		request.Out.Header.Del("Cf-Connecting-Ip")
		request.Out.Header.Del("True-Client-Ip")
	})
	bound := proxy.ModifyResponse
	proxy.ModifyResponse = func(response *http.Response) error {
		response.Header.Del(proofHeader)
		response.Header.Set("Cache-Control", "private, no-store")
		if err := bound(response); err != nil {
			return err
		}
		trace := response.Request.Context().Value(traceKey{}).(quickTrace)
		if trace.proof {
			response.Header.Set(proofHeader, secret)
		}
		bridge.record(response.Request, response.StatusCode, response.ContentLength, response.Header)
		return nil
	}
	onError := proxy.ErrorHandler
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		bridge.record(r, http.StatusBadGateway, -1, nil)
		onError(w, r, err)
	}

	slots := make(chan struct{}, 40)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if host := bridge.host.Load().(string); host == "" || !strings.EqualFold(host, r.Host) {
			http.NotFound(w, r)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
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
		trace := quickTrace{started: time.Now(), path: path, proof: diagnostic}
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
}

func (bridge *quickBridge) record(r *http.Request, status int, length int64, headers http.Header) {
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
