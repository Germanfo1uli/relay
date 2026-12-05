//go:build !windows

package main

import (
	"context"
	"net"
	"time"
)

const controlEndpoint = "control.sock"

func dialWorkspace(ctx context.Context, path string) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	return dialer.DialContext(ctx, "unix", path)
}
