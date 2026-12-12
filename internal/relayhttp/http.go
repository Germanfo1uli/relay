// Package relayhttp implements the bounded HTTP proxy used on both sides of Relay.
package relayhttp

import (
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"time"

	"relay.local/relay/packages/protocol"
)

var errResponseTooLarge = errors.New("upstream response exceeds Relay limit")

func Prepare(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodConnect || r.URL.IsAbs() || !strings.HasPrefix(r.URL.Path, "/") ||
		(r.Header.Get("Upgrade") != "" && !WebSocket(r)) {
		http.Error(w, "unsupported request", http.StatusBadRequest)
		return false
	}
	if r.ContentLength > protocol.MaxRequestBytes {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxRequestBytes)
	return true
}

func WebSocket(r *http.Request) bool {
	return r.Method == http.MethodGet && r.ProtoMajor == 1 && r.ContentLength == 0 &&
		len(r.TransferEncoding) == 0 && len(r.Header.Values("Upgrade")) == 1 &&
		strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		hasHeaderToken(r.Header.Values("Connection"), "upgrade")
}

func hasHeaderToken(values []string, token string) bool {
	for _, line := range values {
		for value := range strings.SplitSeq(line, ",") {
			if strings.EqualFold(strings.TrimSpace(value), token) {
				return true
			}
		}
	}
	return false
}

func Timeout(w http.ResponseWriter, r *http.Request) time.Duration {
	if WebSocket(r) || hasHeaderToken(r.Header.Values("Accept"), "text/event-stream") {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(protocol.StreamTimeout + 5*time.Second))
		return protocol.StreamTimeout
	}
	return protocol.RequestTimeout
}

func StripForwarding(headers http.Header) {
	for name := range headers {
		if name == "Forwarded" || name == "X-Real-Ip" || strings.HasPrefix(name, "X-Forwarded-") {
			delete(headers, name)
		}
	}
	headers.Del(HMRTraceHeader)
	headers.Del(protocol.TunnelHeader)
	headers.Del(protocol.PublicURLHeader)
	headers.Del(protocol.PublicAliasHeader)
}

func Proxy(transport http.RoundTripper, rewrite func(*httputil.ProxyRequest)) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport:  transport,
		BufferPool: &proxyBuffers,
		Rewrite: func(request *httputil.ProxyRequest) {
			StripForwarding(request.Out.Header)
			rewrite(request)
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("Alt-Svc")
			if response.StatusCode == http.StatusSwitchingProtocols {
				duplex, ok := response.Body.(io.ReadWriteCloser)
				if !ok || !WebSocket(response.Request) {
					return errors.New("unsupported HTTP upgrade")
				}
				response.Body = &boundedDuplex{ReadWriteCloser: duplex,
					incoming: boundedBody{ReadCloser: duplex, remaining: protocol.MaxStreamBytes},
					outgoing: protocol.MaxStreamBytes,
				}
				return nil
			}
			if response.Body == http.NoBody {
				return nil
			}
			if response.ContentLength > protocol.MaxResponseBytes {
				return errResponseTooLarge
			}
			if response.ContentLength < 0 {
				response.Body = &boundedBody{ReadCloser: response.Body, remaining: protocol.MaxResponseBytes}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var tooLarge *http.MaxBytesError
			var timeout interface{ Timeout() bool }
			switch {
			case errors.As(err, &tooLarge):
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			case errors.As(err, &timeout) && timeout.Timeout():
				http.Error(w, "upstream timeout", http.StatusGatewayTimeout)
			default:
				http.Error(w, "upstream unavailable", http.StatusBadGateway)
			}
		},
		// Flush finite streaming responses without accumulating a full body.
		FlushInterval: 100 * time.Millisecond,
	}
}

const proxyBufferSize = 32 << 10

type proxyBufferPool struct{ pool sync.Pool }

var proxyBuffers proxyBufferPool

func (p *proxyBufferPool) Get() []byte {
	if buffer, ok := p.pool.Get().(*[proxyBufferSize]byte); ok {
		return buffer[:]
	}
	return make([]byte, proxyBufferSize)
}

func (p *proxyBufferPool) Put(buffer []byte) {
	if len(buffer) == proxyBufferSize {
		p.pool.Put((*[proxyBufferSize]byte)(buffer))
	}
}

type boundedDuplex struct {
	io.ReadWriteCloser
	incoming boundedBody
	outgoing int64
}

func (body *boundedDuplex) Read(buf []byte) (int, error) { return body.incoming.Read(buf) }
func (body *boundedDuplex) Write(buf []byte) (int, error) {
	if int64(len(buf)) > body.outgoing {
		return 0, errors.New("websocket data limit exceeded")
	}
	n, err := body.ReadWriteCloser.Write(buf)
	body.outgoing -= int64(n)
	return n, err
}

func Transport() *http.Transport {
	return &http.Transport{
		DisableCompression:     true,
		MaxResponseHeaderBytes: protocol.MaxHeaderBytes,
		ResponseHeaderTimeout:  25 * time.Second,
		ExpectContinueTimeout:  time.Second,
	}
}

// boundedBody reports an error on excess bytes so the HTTP proxy aborts the
// response after headers are sent, instead of presenting a truncated success.
type boundedBody struct {
	io.ReadCloser
	remaining int64
}

func (body *boundedBody) Read(buf []byte) (int, error) {
	if int64(len(buf)) > body.remaining+1 {
		buf = buf[:body.remaining+1]
	}
	n, err := body.ReadCloser.Read(buf)
	if int64(n) > body.remaining {
		return int(body.remaining), errResponseTooLarge
	}
	body.remaining -= int64(n)
	return n, err
}
