package relayhttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"

	"golang.org/x/time/rate"
)

const HMRTraceHeader = "X-Relay-Hmr-Trace"

type hmrTraceKey struct{}

var hmrLogBudget = rate.NewLimiter(6, 12)

func IsHMR(r *http.Request) bool {
	return strings.HasSuffix(r.URL.Path, "/_next/hmr") && WebSocket(r)
}

func HMRContext(r *http.Request, acceptTrace bool) *http.Request {
	if !IsHMR(r) || os.Getenv("RELAY_HMR_TRACE") != "true" || !hmrLogBudget.Allow() {
		return r
	}
	id := r.Header.Get(HMRTraceHeader)
	if !acceptTrace || (len(id) != 36 && len(id) != 32) || strings.Trim(id, "0123456789abcdef-") != "" {
		var bytes [16]byte
		_, _ = rand.Read(bytes[:])
		id = hex.EncodeToString(bytes[:])
	}
	return r.WithContext(context.WithValue(r.Context(), hmrTraceKey{}, id))
}

func HMRTrace(ctx context.Context) string {
	id, _ := ctx.Value(hmrTraceKey{}).(string)
	return id
}

func HMRRequest(logger *slog.Logger, stage string, r *http.Request) {
	if id := HMRTrace(r.Context()); id != "" {
		origin, err := url.Parse(r.Header.Get("Origin"))
		logger.Info("hmr request", "request_id", id, "stage", stage,
			"query_present", r.URL.RawQuery != "", "host_equals_origin", err == nil && origin.Host == r.Host,
			"forwarded_host_present", r.Header.Get("X-Forwarded-Host") != "",
			"forwarded_proto_https", r.Header.Get("X-Forwarded-Proto") == "https",
			"subprotocol_present", r.Header.Get("Sec-WebSocket-Protocol") != "")
	}
}

func HMRResult(logger *slog.Logger, stage string, r *http.Request, status int, reason string) {
	if id := HMRTrace(r.Context()); id != "" {
		logger.Info("hmr result", "request_id", id, "stage", stage, "status", status, "reason", reason)
	}
}

// Next 16.4 can end a rejected development upgrade with raw "Unauthorized"
// bytes. The local Go HTTP transport reports those bytes as a malformed status line.
func NextHMRRejected(r *http.Request, err error) bool {
	if !IsHMR(r) {
		return false
	}
	for err != nil {
		if err.Error() == `malformed HTTP response "Unauthorized"` {
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}
