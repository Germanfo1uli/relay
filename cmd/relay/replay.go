package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func replay(ctx context.Context, flags *flag.FlagSet, args []string, compact *bool) error {
	if len(args) < 2 {
		return errors.New("usage: relay replay PORT /path [--method METHOD] [--confirm-mutation]")
	}
	port, err := requiredPort(args[0])
	if err != nil {
		return err
	}
	path, err := url.ParseRequestURI(args[1])
	if err != nil || path.IsAbs() || !strings.HasPrefix(args[1], "/") || strings.HasPrefix(args[1], "//") ||
		strings.ContainsAny(args[1], "\\\r\n") || len(args[1]) > 4096 {
		return errors.New("provide a relative request path, with an optional query")
	}
	method := flags.String("method", http.MethodGet, "HTTP method")
	bodyPath := flags.String("body-file", "", "read a request body explicitly from a local file")
	contentType := flags.String("content-type", "application/json", "request Content-Type when using a body")
	confirm := flags.Bool("confirm-mutation", false, "confirm an HTTP method that may change local application state")
	if err := parseFlags(flags, args[2:]); err != nil {
		return err
	}
	switch *method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		if !*confirm {
			return errors.New("confirm this state-changing request with --confirm-mutation")
		}
	default:
		return errors.New("unsupported HTTP method")
	}
	active, err := workspaceRequest(ctx, "inspect", port)
	if err != nil {
		return err
	}
	var publication struct {
		Active bool `json:"active"`
	}
	if json.Unmarshal(active, &publication) != nil || !publication.Active {
		return errors.New("replay is limited to a port with an active Quick publication")
	}

	var body []byte
	if *bodyPath != "" {
		file, err := os.Open(*bodyPath)
		if err != nil {
			return errors.New("could not read the replay body file")
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errors.New("replay body must be a regular file up to 1 MiB")
		}
		body, err = io.ReadAll(io.LimitReader(file, (1<<20)+1))
		if err != nil || len(body) > 1<<20 {
			return errors.New("replay body limit exceeded")
		}
		defer clear(body)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, *method, "http://127.0.0.1:"+strconv.Itoa(port)+path.RequestURI(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", *contentType)
	}
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	started := time.Now()
	res, err := client.Do(request)
	if err != nil {
		return errors.New("the local site did not answer the replay")
	}
	defer res.Body.Close()
	var out = json.NewEncoder(os.Stdout)
	if !*compact {
		out.SetIndent("", "  ")
	}
	return out.Encode(map[string]any{"method": *method, "port": port, "status": res.StatusCode,
		"elapsedMs": time.Since(started).Milliseconds(), "contentLength": res.ContentLength})
}

func inspectCLI(ctx context.Context, flags *flag.FlagSet, args []string, compact *bool) error {
	if len(args) == 0 {
		return errors.New("provide a local port")
	}
	port, err := requiredPort(args[0])
	if err != nil {
		return err
	}
	format := flags.String("format", "json", "output json, har or curl")
	includePaths := flags.Bool("include-paths", false, "include captured relative paths. Paths may contain sensitive data")
	if err := parseFlags(flags, args[1:]); err != nil {
		return err
	}
	reply, err := workspaceRequest(ctx, "inspect", port)
	if err != nil {
		return err
	}
	var snapshot struct {
		Port      int    `json:"port"`
		Status    string `json:"status"`
		PublicURL string `json:"publicUrl,omitempty"`
		Traffic   []struct {
			Method    string `json:"method"`
			Path      string `json:"path,omitempty"`
			Status    int    `json:"status"`
			ElapsedMS uint64 `json:"elapsedMs"`
			Bytes     int64  `json:"bytes"`
			AtMS      int64  `json:"atMs"`
		} `json:"traffic"`
	}
	if err := json.Unmarshal(reply, &snapshot); err != nil {
		return err
	}
	for i := range snapshot.Traffic {
		if !*includePaths {
			snapshot.Traffic[i].Path = ""
		}
	}
	out := json.NewEncoder(os.Stdout)
	if !*compact {
		out.SetIndent("", "  ")
	}
	switch *format {
	case "json":
		return out.Encode(snapshot)
	case "curl":
		for _, row := range snapshot.Traffic {
			// Export local-only destinations. A path is included only by opt-in.
			if row.Method != http.MethodGet && row.Method != http.MethodHead {
				continue
			}
			path := row.Path
			if path == "" {
				path = "/REPLACE_WITH_PATH"
			}
			fmt.Printf("curl --noproxy '*' --request %s '%s'\n", row.Method,
				strings.ReplaceAll("http://127.0.0.1:"+strconv.Itoa(port)+path, "'", "'\\''"))
		}
		return nil
	case "har":
		entries := make([]any, 0, len(snapshot.Traffic))
		for _, row := range snapshot.Traffic {
			path := row.Path
			if path == "" {
				path = "/redacted"
			}
			entries = append(entries, map[string]any{
				"startedDateTime": time.UnixMilli(row.AtMS).UTC(), "time": row.ElapsedMS,
				"request": map[string]any{"method": row.Method, "url": "http://127.0.0.1:" + strconv.Itoa(port) + path,
					"httpVersion": "", "cookies": []any{}, "headers": []any{}, "queryString": []any{}, "headersSize": -1, "bodySize": -1},
				"response": map[string]any{"status": row.Status, "statusText": http.StatusText(row.Status),
					"httpVersion": "", "cookies": []any{}, "headers": []any{}, "content": map[string]any{"size": max(0, row.Bytes), "mimeType": "application/octet-stream"},
					"redirectURL": "", "headersSize": -1, "bodySize": row.Bytes},
				"cache": map[string]any{}, "timings": map[string]any{"send": 0, "wait": row.ElapsedMS, "receive": 0},
			})
		}
		return out.Encode(map[string]any{"log": map[string]any{"version": "1.2",
			"creator": map[string]string{"name": "Relay", "version": "0.3.0"}, "entries": entries}})
	default:
		return errors.New("format must be json, har or curl")
	}
}
