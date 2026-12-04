package providers

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"relay.local/relay/internal/relayhttp"
	"relay.local/relay/packages/protocol"
)

const CloudflaredVersion = "2026.11.2"

const proofHeader = "X-Relay-Route-Proof"

var quickPattern = regexp.MustCompile(`https://[a-z0-9][a-z0-9-]{0,62}\.trycloudflare\.com(?:\s|$)`)

type QuickProvider struct {
	Binary      string
	Port        int
	NoInspector bool
}

func (p QuickProvider) Version(ctx context.Context) error {
	name := filepath.Base(p.Binary)
	if !filepath.IsAbs(p.Binary) || (name != "cloudflared" &&
		name != "cloudflared-aarch64-apple-darwin" && name != "cloudflared-x86_64-apple-darwin") {
		return errors.New("quickMissing")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.Binary, "--version")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	output, err := cmd.Output()
	if err != nil {
		return errors.New("quickMissing")
	}
	fields := strings.Fields(string(output))
	if len(fields) < 3 || fields[0] != "cloudflared" || fields[1] != "version" || fields[2] != CloudflaredVersion {
		return errors.New("quickVersion")
	}
	return nil
}

func (p QuickProvider) Run(ctx context.Context, checks <-chan struct{}, emit func(Event)) error {
	if err := p.Version(ctx); err != nil {
		return err
	}
	if p.Port < 1 || p.Port > 65535 {
		return errors.New("invalidTunnel")
	}
	local := localSite(ctx, p.Port)
	if local == "" {
		return errors.New("localUnavailable")
	}
	secret, _, err := protocol.NewToken()
	if err != nil {
		return errors.New("quickStart")
	}
	bridge, err := newQuickBridge(ctx, local, secret, true)
	if err != nil {
		return errors.New("quickStart")
	}
	defer bridge.close()
	bridge.capture.Store(!p.NoInspector)

	dir, err := os.MkdirTemp("", "relay-quick-")
	if err != nil {
		return errors.New("quickStart")
	}
	defer os.RemoveAll(dir)
	config := filepath.Join(dir, "cloudflared.yml")
	if err := os.WriteFile(config, []byte("{}\n"), 0600); err != nil {
		return errors.New("quickStart")
	}

	processCtx, cancelProcess := context.WithCancel(ctx)
	defer cancelProcess()
	cmd := exec.CommandContext(processCtx, p.Binary, "tunnel", "--config", config, "--no-autoupdate",
		"--protocol", "auto", "--retries", "2", "--metrics", "127.0.0.1:0", "--grace-period", "1s",
		"--url", "http://"+bridge.listener.Addr().String())
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second

	addresses := make(chan string, 1)
	var fault atomic.Pointer[string]
	log := &providerOutput{ctx: ctx, addresses: addresses, observe: func(line string) {
		if strings.Contains(strings.ToLower(line), "registered tunnel connection") {
			fault.Store(nil)
		}
		if code := cloudflareFailure(line); code != "" {
			fault.Store(&code)
		}
	}}
	cmd.Stdout, cmd.Stderr = log, log
	emit(Event{Status: "connecting"})
	if err := cmd.Start(); err != nil {
		return errors.New("quickStart")
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
	}()
	defer func() {
		cancelProcess()
		<-exited
	}()

	failure := func() error {
		if code := fault.Load(); code != nil {
			return errors.New(*code)
		}
		return errors.New("quickProviderUnavailable")
	}
	startup := time.NewTimer(22 * time.Second)
	defer startup.Stop()
	var address string
	select {
	case address = <-addresses:
	case <-exited:
		return failure()
	case <-ctx.Done():
		return nil
	case <-startup.C:
		return failure()
	}
	parsed, _ := url.Parse(address)
	bridge.host.Store(parsed.Hostname())
	emit(Event{Status: "checking"})
	startup.Stop()
	err = monitorQuick(ctx, checks, emit, bridge, address, local, secret, exited, nil)
	if err != nil && (err.Error() == "quickExited" || err.Error() == "publicUnavailable") && fault.Load() != nil {
		return failure()
	}
	return err
}

func monitorQuick(ctx context.Context, checks <-chan struct{}, emit func(Event), bridge *quickBridge, address, local, secret string, exited <-chan struct{}, updates <-chan string) error {
	client := probeClient()
	defer client.CloseIdleConnections()
	retry := time.NewTimer(0)
	defer retry.Stop()
	started := time.Now()
	everReached := false
	var last Event
	var lastFull time.Time
	for {
		manual := false
		select {
		case <-ctx.Done():
			return nil
		case <-exited:
			return errors.New("quickExited")
		case rotated := <-updates:
			if rotated == address {
				continue
			}
			address = rotated
			parsed, _ := url.Parse(address)
			bridge.host.Store(parsed.Hostname())
			emit(Event{Status: "checking", Code: "addressChanged"})
			started, everReached, last = time.Now(), false, Event{}
			lastFull = time.Time{}
		case incoming := <-bridge.traffic:
			emit(Event{Status: "traffic", Traffic: &incoming})
			continue
		case <-checks:
			manual = true
			emit(Event{Status: "checking"})
		case <-retry.C:
		}

		full := manual || lastFull.IsZero() || time.Since(lastFull) >= time.Minute || last.PublicURL == ""
		call, cancel := context.WithTimeout(ctx, 14*time.Second)
		event := checkWebsite(call, client, address, local, secret, full)
		cancel()
		if event.Status == "published" && full {
			lastFull = time.Now()
		}
		if event.Status == "published" && !full {
			if !event.Health.Limited {
				event.Health, event.Code = last.Health, last.Code
			}
		}
		if event.Status == "published" {
			if event.Health.Failed > 0 {
				event.Code = "partialPage"
			}
			if event.Code == "partialPage" || event.Health.Limited {
				event.Status = "warning"
			}
		}
		validated := event.Status == "published" || event.Status == "warning" || event.Code == "websiteStatus" || event.Code == "localhostRedirect"
		everReached = everReached || validated
		if !everReached && time.Since(started) > 32*time.Second {
			return errors.New(event.Code)
		}
		if !manual && !validated && time.Since(started) < 8*time.Second {
			retry.Reset(time.Second)
			continue
		}
		if event.Status == "published" || event.Status == "warning" {
			event.PublicURL = address
		}
		// Emit after every completed check so the UI can leave its checking state.
		if manual || event != last {
			emit(event)
		}
		last = event
		delay := 12 * time.Second
		if !everReached {
			delay = 2 * time.Second
		}
		retry.Reset(delay)
	}
}

func checkWebsite(ctx context.Context, client *http.Client, address, local, secret string, full bool) Event {
	response, err := healthRequest(ctx, client, address+"/", secret)
	if err == nil {
		defer response.Body.Close()
		if response.Header.Get(proofHeader) == secret {
			if response.Header.Get(originFaultHeader) != "" {
				return Event{Status: "offline", Code: response.Header.Get(originFaultHeader), HTTPStatus: response.StatusCode}
			}
			if response.StatusCode >= 300 && response.StatusCode < 400 && loopsBack(response.Header.Get("Location")) {
				return Event{Status: "offline", Code: "localhostRedirect", HTTPStatus: response.StatusCode}
			}
			if response.StatusCode >= 200 && response.StatusCode < 400 {
				event := Event{Status: "published", HTTPStatus: response.StatusCode}
				if response.StatusCode >= 300 {
					event.Health.Limited = true
				} else if full {
					event.Health = inspectWebsite(ctx, client, response, secret)
				} else {
					_, _ = io.CopyN(io.Discard, response.Body, 4096)
				}
				return event
			}
			return Event{Status: "offline", Code: "websiteStatus", HTTPStatus: response.StatusCode}
		}
	}
	localCheck, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if !errors.Is(ctx.Err(), context.Canceled) && !originResponds(localCheck, local) {
		return Event{Status: "offline", Code: "localUnavailable"}
	}
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		return Event{Status: "reconnecting", Code: "publicDNS"}
	}
	return Event{Status: "reconnecting", Code: "publicUnavailable"}
}

func loopsBack(location string) bool {
	target, err := url.Parse(location)
	if err != nil {
		return false
	}
	name := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	address, err := netip.ParseAddr(name)
	return name == "localhost" || strings.HasSuffix(name, ".localhost") ||
		(err == nil && (address.IsLoopback() || address.IsUnspecified()))
}

func localSite(ctx context.Context, port int) string {
	for _, host := range []string{"127.0.0.1", "::1"} {
		target := "http://" + net.JoinHostPort(host, strconv.Itoa(port))
		if originResponds(ctx, target) {
			return target
		}
	}
	return ""
}

func cloudflareFailure(line string) string {
	line = strings.ToLower(line)
	switch {
	case strings.Contains(line, "registered tunnel connection"):
		return ""
	case strings.Contains(line, "tls handshake"):
		return "edgeTLS"
	case strings.Contains(line, "lookup") && (strings.Contains(line, "argotunnel") || strings.Contains(line, "trycloudflare")):
		return "edgeDNS"
	case strings.Contains(line, "failed to dial to edge") || strings.Contains(line, "failed to serve tunnel") || strings.Contains(line, "unable to establish connection with cloudflare edge"):
		return "edgeUnavailable"
	}
	return ""
}

func originResponds(ctx context.Context, origin string) bool {
	client := probeClient()
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(request)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

func probeClient() *http.Client {
	transport := relayhttp.Transport()
	transport.DisableCompression = false
	transport.ForceAttemptHTTP2 = true
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	pubDialer := &net.Dialer{Timeout: 4 * time.Second, Resolver: &net.Resolver{PreferGo: true}}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		var lookup *net.DNSError
		if errors.As(err, &lookup) && lookup.IsNotFound {
			host, _, splitErr := net.SplitHostPort(address)
			if splitErr == nil && strings.HasSuffix(host, ".trycloudflare.com") {
				// macOS can cache a negative result while a just-issued name
				// is already available via the configured resolver. TLS still
				// verifies the original public hostname.
				return pubDialer.DialContext(ctx, network, address)
			}
		}
		return conn, err
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type providerOutput struct {
	ctx       context.Context
	addresses chan<- string
	pending   []byte
	discard   bool
	found     bool
	pattern   *regexp.Regexp
	accepts   func(string) bool
	rotating  bool
	observe   func(string)
}

func (out *providerOutput) Write(data []byte) (int, error) {
	written := len(data)
	pattern := out.pattern
	if pattern == nil {
		pattern = quickPattern
	}
	const maxLine = 8192
	for len(data) != 0 && (!out.found || out.observe != nil) {
		end := slices.Index(data, byte('\n'))
		size := len(data)
		if end >= 0 {
			size = end + 1
		}
		if len(out.pending)+size > maxLine {
			out.pending = out.pending[:0]
			out.discard = true
		}
		if !out.discard {
			out.pending = append(out.pending, data[:size]...)
		}
		data = data[size:]
		if end < 0 {
			break
		}
		line := out.pending
		out.pending = out.pending[:0]
		out.discard = false
		_, token, _ := bufio.ScanLines(line, true)
		if out.observe != nil {
			out.observe(string(token))
		}
		if out.found {
			continue
		}
		address := strings.TrimSpace(string(pattern.Find(token)))
		if address == "" {
			continue
		}
		host, found := strings.CutPrefix(address, "https://")
		label, valid := strings.CutSuffix(host, ".trycloudflare.com")
		if found && (out.accepts != nil && out.accepts(host) || out.accepts == nil && valid && protocol.IsLabel(label)) {
			select {
			case out.addresses <- address:
			case <-out.ctx.Done():
			default:
			}
			out.found = !out.rotating
		}
	}
	return written, nil
}
