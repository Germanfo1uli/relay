package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"relay.local/relay/services/providers"
)

type checkResult struct {
	State      string `json:"state"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

func quickDoctor(ctx context.Context, port int, compact bool) error {
	report := struct {
		Provider      string                   `json:"provider"`
		Local         checkResult              `json:"local"`
		CloudflareAPI checkResult              `json:"cloudflareApi"`
		EdgeDNS       checkResult              `json:"edgeDns"`
		EdgeTLS       checkResult              `json:"edgeTls"`
		Providers     []providers.Availability `json:"providers"`
		Publication   json.RawMessage          `json:"publication,omitempty"`
	}{Provider: "Cloudflare Quick Tunnel"}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var checks sync.WaitGroup
	checks.Go(func() { report.Providers = providers.Preflight(ctx) })
	checks.Go(func() {
		report.CloudflareAPI = checkHTTP(ctx, "https://api.trycloudflare.com/tunnel")
		if report.CloudflareAPI.State != "reachable" {
			report.CloudflareAPI.Detail = "Check access to api.trycloudflare.com over HTTPS."
		}
	})
	checks.Go(func() {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", "region1.v2.argotunnel.com")
		if err != nil || len(ips) == 0 {
			report.EdgeDNS = checkResult{State: "unavailable", Detail: "Check DNS resolution for region1.v2.argotunnel.com."}
		} else {
			report.EdgeDNS = checkResult{State: "reachable"}
		}
	})
	checks.Go(func() {
		dialer := tls.Dialer{Config: &tls.Config{ServerName: "h2.cftunnel.com", MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"}}}
		conn, err := dialer.DialContext(ctx, "tcp", "region1.v2.argotunnel.com:7844")
		if err == nil {
			_ = conn.Close()
			report.EdgeTLS = checkResult{State: "reachable"}
			return
		}
		var certificate *tls.CertificateVerificationError
		if errors.As(err, &certificate) {
			report.EdgeTLS = checkResult{State: "certificate_unverified", Detail: "The edge responded. cloudflared verifies the edge with its own trust configuration."}
			return
		}
		report.EdgeTLS = checkResult{State: "unavailable", Detail: "Check outbound TCP and UDP port 7844 to the Cloudflare Tunnel edge. This probe uses TCP."}
	})
	checks.Go(func() {
		if port == 0 {
			report.Local = checkResult{State: "not_requested", Detail: "Use relay doctor PORT to check a local HTTP service."}
			return
		}
		report.Local = checkHTTP(ctx, "http://127.0.0.1:"+strconv.Itoa(port))
		if report.Local.State == "unavailable" {
			report.Local.Detail = fmt.Sprintf("Start your site on localhost:%d.", port)
		}
		if reply, err := workspaceRequest(ctx, "inspect", port); err == nil {
			// Do not include request paths or bodies in diagnostics exports.
			var summary struct {
				Status     string `json:"status"`
				HTTPStatus int    `json:"httpStatus,omitempty"`
				Code       string `json:"code,omitempty"`
			}
			if json.Unmarshal(reply, &summary) == nil {
				report.Publication, _ = json.Marshal(summary)
			}
		}
	})
	checks.Wait()
	out := json.NewEncoder(os.Stdout)
	if !compact {
		out.SetIndent("", "  ")
	}
	return out.Encode(report)
}

func checkHTTP(ctx context.Context, address string) checkResult {
	direct := &http.Transport{}
	defer direct.CloseIdleConnections()
	client := &http.Client{Transport: direct, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return checkResult{State: "unavailable"}
	}
	response, err := client.Do(request)
	if err != nil {
		return checkResult{State: "unavailable"}
	}
	_ = response.Body.Close()
	return checkResult{State: "reachable", HTTPStatus: response.StatusCode}
}
