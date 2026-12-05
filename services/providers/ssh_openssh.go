//go:build !windows

package providers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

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

func (e sshEndpoint) preflight(ctx context.Context) error {
	_, err := e.key(ctx)
	return err
}

func (e sshEndpoint) start(session context.Context, address string, logs *providerOutput) (<-chan struct{}, error) {
	key, err := e.key(session)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "relay-ssh-")
	if err != nil {
		return nil, errors.New("quickStart")
	}
	known := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(known, key, 0600); err != nil {
		os.RemoveAll(dir)
		return nil, errors.New("quickStart")
	}
	args := []string{"-F", "/dev/null", "-T", "-p", e.port,
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + known, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "HostKeyAlgorithms=" + e.hostAlgorithms(), "-o", "ExitOnForwardFailure=yes",
		"-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=2",
		"-o", "IdentityFile=none", "-o", "IdentityAgent=none", "-o", "ForwardAgent=no"}
	if e.lifetime > 0 {
		args = append(args, "-o", "PreferredAuthentications=password", "-o", "NumberOfPasswordPrompts=1")
	} else {
		args = append(args, "-o", "BatchMode=yes")
	}
	args = append(args, "-R", e.forward+":"+address, e.user+"@"+e.host)
	cmd := exec.CommandContext(session, "/usr/bin/ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "SSH_ASKPASS=/usr/bin/true", "SSH_ASKPASS_REQUIRE=force"}
	cmd.Stdout, cmd.Stderr = logs, logs
	input, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, errors.New("quickStart")
	}
	if cmd.Start() != nil {
		input.Close()
		os.RemoveAll(dir)
		return nil, errors.New("quickStart")
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
		input.Close()
		os.RemoveAll(dir)
	}()
	return exited, nil
}
