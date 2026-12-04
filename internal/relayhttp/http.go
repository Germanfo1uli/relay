// Package relayhttp implements the bounded HTTP proxy used on both sides of Relay.
package relayhttp

import (
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"strings"
	"time"

	"relay.local/relay/packages/protocol"
)

var errResponseTooLarge = errors.New("upstream response exceeds Relay limit")

func Prepare(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodConnect || r.URL.IsAbs() || !strings.HasPrefix(r.URL.Path, "/") ||
		r.Header.Get("Upgrade") != "" {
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

func StripForwarding(headers http.Header) {
	for name := range headers {
		if name == "Forwarded" || name == "X-Real-Ip" || strings.HasPrefix(name, "X-Forwarded-") {
			delete(headers, name)
		}
	}
	headers.Del(protocol.TunnelHeader)
	headers.Del(protocol.PublicURLHeader)
}

func Proxy(transport http.RoundTripper, rewrite func(*httputil.ProxyRequest)) *httputil.ReverseProxy {
	return &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			StripForwarding(request.Out.Header)
			rewrite(request)
		},
		ModifyResponse: func(response *http.Response) error {
			response.Header.Del("Alt-Svc")
			if response.StatusCode == http.StatusSwitchingProtocols {
				return errors.New("HTTP upgrades are unsupported")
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
		FlushInterval: -1,
	}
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
