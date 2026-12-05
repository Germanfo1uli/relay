package providers

import (
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"relay.local/relay/packages/protocol"
)

type SSHProvider struct {
	ID          string
	Port        int
	NoInspector bool
}

type sshEndpoint struct {
	host, user, port, keyType, fingerprint, forward string
	suffixes                                        []string
	lifetime                                        time.Duration
}

var sshEndpoints = map[string]sshEndpoint{
	"localhost-run": {"localhost.run", "nokey", "22", "ed25519", "pG6qrBxubYfWa1Zadu/V0NUgjEDiBds/7e2xzte/QNM", "80",
		[]string{"app.lhr.life", "lhr.life", "lhr.rocks"}, 0},
	"pinggy": {"free.pinggy.io", "http", "443", "rsa", "nFd5rfJMGuZXvfeRzJ/BtT3TfksAxTWMajcrHRcI7AM", "0",
		[]string{"run.pinggy-free.link", "free.pinggy.online", "a.pinggy.io"}, time.Hour},
}

var sshURL = regexp.MustCompile(`https://[a-z0-9][a-z0-9.-]*(?:\s|$)`)

func (e sshEndpoint) accepts(value string) bool {
	for _, suffix := range e.suffixes {
		label, ok := strings.CutSuffix(value, "."+suffix)
		if ok && protocol.IsLabel(label) {
			return true
		}
	}
	return false
}

type Availability struct {
	ID   string `json:"id"`
	Code string `json:"code,omitempty"`
}

func Preflight(ctx context.Context) []Availability {
	ids := []string{"cloudflare", "localhost-run", "pinggy"}
	results := make([]Availability, len(ids))
	var tasks sync.WaitGroup
	for i, id := range ids {
		tasks.Go(func() {
			results[i].ID = id
			if e, ok := sshEndpoints[id]; ok {
				if err := e.preflight(ctx); err != nil {
					results[i].Code = err.Error()
				}
				return
			}
			probe, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			d := tls.Dialer{Config: &tls.Config{ServerName: "h2.cftunnel.com", MinVersion: tls.VersionTLS12, NextProtos: []string{"h2"}}}
			connection, err := d.DialContext(probe, "tcp", "region1.v2.argotunnel.com:7844")
			var verify *tls.CertificateVerificationError
			if err != nil {
				results[i].Code = "edgeUnavailable"
				if errors.As(err, &verify) {
					results[i].Code = "edgeUnverified"
				}
			}
			if connection != nil {
				_ = connection.Close()
			}
		})
	}
	tasks.Wait()
	return results
}

func (p SSHProvider) Run(ctx context.Context, checks <-chan struct{}, emit func(Event)) error {
	e, ok := sshEndpoints[p.ID]
	if !ok || p.Port < 1 || p.Port > 65535 {
		return errors.New("invalidConfiguration")
	}
	local := localSite(ctx, p.Port)
	if local == "" {
		return errors.New("localUnavailable")
	}
	emit(Event{Status: "connecting"})
	secret, _, err := protocol.NewToken()
	if err != nil {
		return errors.New("quickStart")
	}
	session, cancel := context.WithCancel(ctx)
	if e.lifetime > 0 {
		cancel()
		session, cancel = context.WithTimeout(ctx, e.lifetime)
	}
	defer cancel()
	bridge, err := newQuickBridge(session, local, secret, false)
	if err != nil {
		return errors.New("quickStart")
	}
	defer bridge.close()
	bridge.capture.Store(!p.NoInspector)
	tunnelURLs := make(chan string, 2)
	logs := &providerOutput{ctx: session, addresses: tunnelURLs, pattern: sshURL, accepts: e.accepts, rotating: true}
	exited, err := e.start(session, bridge.listener.Addr().String(), logs)
	if err != nil {
		return err
	}
	defer func() { cancel(); <-exited }()
	startup := time.NewTimer(30 * time.Second)
	defer startup.Stop()
	select {
	case <-session.Done():
		return nil
	case <-exited:
		return errors.New("sshSession")
	case <-startup.C:
		return errors.New("sshSession")
	case public := <-tunnelURLs:
		parsed, _ := url.Parse(public)
		bridge.host.Store(parsed.Hostname())
		emit(Event{Status: "checking"})
		err := monitorQuick(session, checks, emit, bridge, public, local, secret, exited, tunnelURLs)
		if session.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return errors.New("providerExpired")
		}
		return err
	}
}

func (e sshEndpoint) hostAlgorithms() string {
	if e.keyType == "rsa" {
		return "rsa-sha2-512,rsa-sha2-256"
	}
	return "ssh-ed25519"
}
