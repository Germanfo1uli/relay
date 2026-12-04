package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func controlSocket() (string, error) {
	if path := os.Getenv("RELAY_DESKTOP_SOCKET"); path != "" && filepath.IsAbs(path) {
		return path, nil
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, "dev.relay.desktop", "control.sock"), nil
}

func workspaceRequest(ctx context.Context, action string, port int) (json.RawMessage, error) {
	path, err := controlSocket()
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, errors.New("open Relay Desktop first (its local control socket was unavailable)")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	timeout := 5 * time.Second
	if action == "publish" {
		timeout = 2 * time.Minute
	} else if action == "discover" {
		timeout = 10 * time.Second
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	request := struct {
		Version int    `json:"version"`
		Action  string `json:"action"`
		Port    int    `json:"port,omitempty"`
	}{1, action, port}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	var reply struct {
		Result json.RawMessage `json:"result"`
		Error  string          `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(conn, 128<<10)).Decode(&reply); err != nil {
		return nil, errors.New("Relay Desktop did not respond before the deadline")
	}
	if reply.Error != "" {
		return nil, fmt.Errorf("Relay Desktop: %s", reply.Error)
	}
	return reply.Result, nil
}

func workspaceCLI(ctx context.Context, action string, port int, compact bool) error {
	reply, err := workspaceRequest(ctx, action, port)
	if err != nil {
		return err
	}
	if compact {
		_, err := fmt.Fprintln(os.Stdout, string(reply))
		return err
	}
	var value any
	if err := json.Unmarshal(reply, &value); err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(value)
}

func requiredPort(value string) (int, error) {
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("provide a numeric port from 1 to 65535")
	}
	return port, nil
}
