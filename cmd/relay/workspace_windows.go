package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
)

const controlEndpoint = "control.pipe"

func dialWorkspace(ctx context.Context, path string) (net.Conn, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64))
	if err != nil {
		return nil, err
	}
	const prefix = `\\.\pipe\relay-desktop-`
	suffix, ok := strings.CutPrefix(string(data), prefix)
	if !ok || len(suffix) != 32 || strings.Trim(suffix, "0123456789abcdef") != "" {
		return nil, errors.New("invalid Relay Desktop pipe name")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return winio.DialPipeContext(ctx, string(data))
}
