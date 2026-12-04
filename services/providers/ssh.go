package providers

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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

func (e sshEndpoint) key(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/ssh-keyscan", "-T", "5", "-t", e.keyType, "-p", e.port, e.host).Output()
	if err != nil && len(output) == 0 {
		return nil, errors.New("sshUnavailable")
	}
	host := e.host
	if e.port != "22" {
		host = "[" + host + "]:" + e.port
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || (e.keyType == "ed25519" && fields[1] != "ssh-ed25519") || (e.keyType == "rsa" && fields[1] != "ssh-rsa") {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(fields[2])
		if err != nil {
			continue
		}
		digest := sha256.Sum256(key)
		if base64.RawStdEncoding.EncodeToString(digest[:]) == e.fingerprint {
			return []byte(host + " " + fields[1] + " " + fields[2] + "\n"), nil
		}
	}
	return nil, errors.New("sshHostKey")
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
				if _, err := e.key(ctx); err != nil {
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
	key, err := e.key(ctx)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "relay-ssh-")
	if err != nil {
		return errors.New("quickStart")
	}
	defer os.RemoveAll(dir)
	known := filepath.Join(dir, "known_hosts")
	if err = os.WriteFile(known, key, 0600); err != nil {
		return errors.New("quickStart")
	}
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
	address := bridge.listener.Addr().String()
	args := []string{"-F", "/dev/null", "-T", "-p", e.port,
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + known, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "HostKeyAlgorithms=" + e.hostAlgorithms(), "-o", "ExitOnForwardFailure=yes",
		"-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=2",
		"-o", "IdentityFile=none", "-o", "IdentityAgent=none", "-o", "ForwardAgent=no"}
	if p.ID == "pinggy" {
		args = append(args, "-o", "PreferredAuthentications=password", "-o", "NumberOfPasswordPrompts=1")
	} else {
		args = append(args, "-o", "BatchMode=yes")
	}
	args = append(args, "-R", e.forward+":"+address, e.user+"@"+e.host)
	cmd := exec.CommandContext(session, "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "SSH_ASKPASS=/usr/bin/true", "SSH_ASKPASS_REQUIRE=force"}
	tunnelURLs := make(chan string, 2)
	logs := &providerOutput{ctx: session, addresses: tunnelURLs, pattern: sshURL, accepts: e.accepts, rotating: true}
	cmd.Stdout, cmd.Stderr = logs, logs
	input, err := cmd.StdinPipe()
	if err != nil {
		return errors.New("quickStart")
	}
	defer input.Close()
	if cmd.Start() != nil {
		return errors.New("quickStart")
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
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
