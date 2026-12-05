package providers

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

func (e sshEndpoint) connect(ctx context.Context) (*ssh.Client, error) {
	address := net.JoinHostPort(e.host, e.port)
	dialer := net.Dialer{Timeout: 7 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, errors.New("sshUnavailable")
	}
	wrongKey := errors.New("sshHostKey")
	config := &ssh.ClientConfig{
		User:              e.user,
		HostKeyAlgorithms: strings.Split(e.hostAlgorithms(), ","),
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if ssh.FingerprintSHA256(key) != "SHA256:"+e.fingerprint {
				return wrongKey
			}
			return nil
		},
	}
	if e.lifetime > 0 {
		config.Auth = []ssh.AuthMethod{ssh.Password("")}
	}
	_ = conn.SetDeadline(time.Now().Add(7 * time.Second))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	connection, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		conn.Close()
		if errors.Is(err, wrongKey) {
			return nil, wrongKey
		}
		return nil, errors.New("sshUnavailable")
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(connection, channels, requests), nil
}

func (e sshEndpoint) preflight(ctx context.Context) error {
	client, err := e.connect(ctx)
	if err == nil {
		client.Close()
	}
	return err
}

func (e sshEndpoint) start(ctx context.Context, address string, logs *providerOutput) (<-chan struct{}, error) {
	client, err := e.connect(ctx)
	if err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		defer client.Close()
		stop := context.AfterFunc(ctx, func() { _ = client.Close() })
		defer stop()
		remote, err := client.Listen("tcp", net.JoinHostPort("localhost", e.forward))
		if err != nil {
			return
		}
		defer remote.Close()
		shell, err := client.NewSession()
		if err != nil {
			return
		}
		defer shell.Close()
		// Streams are copied concurrently by x/crypto/ssh. Feed each parser
		// only complete lines from its own stream.
		shell.Stdout = logs
		shell.Stderr = &providerOutput{
			ctx: ctx, addresses: logs.addresses, pattern: logs.pattern,
			accepts: logs.accepts, rotating: true,
		}
		if err := shell.Shell(); err != nil {
			return
		}
		go keepSSHAlive(ctx, client)
		go forwardToBridge(ctx, remote, address)
		_ = shell.Wait()
	}()
	return exited, nil
}

func keepSSHAlive(ctx context.Context, client *ssh.Client) {
	timer := time.NewTicker(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			deadline := time.AfterFunc(15*time.Second, func() { _ = client.Close() })
			_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
			deadline.Stop()
			if err != nil {
				return
			}
		}
	}
}

func forwardToBridge(ctx context.Context, listener net.Listener, address string) {
	slots := make(chan struct{}, 96)
	for {
		remote, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
		default:
			remote.Close()
			continue
		}
		go func() {
			defer func() { <-slots }()
			defer remote.Close()
			dialer := net.Dialer{Timeout: 3 * time.Second}
			local, err := dialer.DialContext(ctx, "tcp", address)
			if err != nil {
				return
			}
			defer local.Close()
			stop := context.AfterFunc(ctx, func() { _ = local.Close(); _ = remote.Close() })
			defer stop()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = io.Copy(local, remote)
				_ = local.(*net.TCPConn).CloseWrite()
			}()
			_, _ = io.Copy(remote, local)
			remote.Close()
			local.Close()
			<-done
		}()
	}
}
