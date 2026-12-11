package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/statichost"
)

type StaticRequest struct {
	Action  string
	Name    string
	Label   string
	Version string
	Folder  string
	SPA     bool
}

func Static(ctx context.Context, address, caFile string, loopback bool, token string, input StaticRequest) (json.RawMessage, error) {
	if !protocol.IsToken(token) {
		return nil, errors.New("managedUnauthorized")
	}
	origin, client, err := gatewayClient(address, caFile, loopback)
	if err != nil {
		return nil, errors.New("invalidConfiguration")
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	origin.Path = "/_relay/v1/cloud/sites"
	if input.Action != "static-list" && input.Action != "static-create" {
		if !protocol.IsLabel(input.Name) || !strings.HasPrefix(input.Name, "static-") {
			return nil, errors.New("invalidSite")
		}
		origin.Path += "/" + input.Name
	}
	var body io.Reader
	var size int64
	contentType := "application/json"
	method := http.MethodGet
	switch input.Action {
	case "static-list":
	case "static-create", "static-update":
		if input.Action == "static-create" && (!protocol.IsLabel(input.Label) || len(input.Label) > 20) {
			return nil, errors.New("invalidSite")
		}
		if input.Action == "static-update" {
			origin.Path += "/versions"
		}
		folder, err := os.MkdirTemp("", "relay-build-")
		if err != nil {
			return nil, errors.New("hostingUnavailable")
		}
		defer os.RemoveAll(folder)
		file, err := os.OpenFile(filepath.Join(folder, "site.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return nil, errors.New("hostingUnavailable")
		}
		defer file.Close()
		if err := statichost.Pack(ctx, input.Folder, file); err != nil {
			return nil, errors.New("invalidBuild")
		}
		size, err = file.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, errors.New("invalidBuild")
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return nil, errors.New("invalidBuild")
		}
		body, contentType, method = file, "application/zip", http.MethodPost
	case "static-activate":
		if len(input.Version) != 64 || strings.Trim(input.Version, "0123456789abcdef") != "" {
			return nil, errors.New("invalidSite")
		}
		data, _ := json.Marshal(map[string]string{"version": input.Version})
		body, method = bytes.NewReader(data), http.MethodPost
		origin.Path += "/activate"
	case "static-delete":
		method = http.MethodDelete
	default:
		return nil, errors.New("invalidConfiguration")
	}
	request, err := http.NewRequestWithContext(ctx, method, origin.String(), body)
	if err != nil {
		return nil, errors.New("invalidConfiguration")
	}
	if size != 0 {
		request.ContentLength = size
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", contentType)
	if input.Label != "" {
		request.Header.Set("X-Relay-Site", input.Label)
	}
	if input.SPA {
		request.Header.Set("X-Relay-SPA", "true")
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("unreachable")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		return json.RawMessage("null"), nil
	case http.StatusOK, http.StatusCreated:
		body, err := io.ReadAll(io.LimitReader(response.Body, 65537))
		if err != nil || len(body) > 65536 || !json.Valid(body) {
			return nil, errors.New("hostingUnavailable")
		}
		return body, nil
	case http.StatusUnauthorized:
		return nil, errors.New("managedUnauthorized")
	case http.StatusNotFound:
		return nil, errors.New("hostingNotFound")
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return nil, errors.New("invalidBuild")
	case http.StatusTooManyRequests:
		return nil, errors.New("hostingBusy")
	case http.StatusInsufficientStorage:
		return nil, errors.New("hostingQuota")
	default:
		return nil, errors.New("hostingUnavailable")
	}
}
