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
	Action   string
	Name     string
	Label    string
	Version  string
	Folder   string
	Address  string
	Kind     string
	SPA      bool
	Progress func(StaticProgress)
}

type StaticProgress struct {
	Stage string `json:"stage"`
	Files int    `json:"files,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
	Total int64  `json:"total,omitempty"`
}

type uploadProgress struct {
	reader               io.Reader
	report               func(StaticProgress)
	size, sent, previous int64
}

func (u *uploadProgress) Read(data []byte) (int, error) {
	n, err := u.reader.Read(data)
	u.sent += int64(n)
	if u.sent-u.previous >= 256<<10 || n > 0 && u.sent == u.size {
		u.report(StaticProgress{Stage: "upload", Bytes: u.sent, Total: u.size})
		u.previous = u.sent
		if u.sent == u.size {
			u.report(StaticProgress{Stage: "server_validation", Bytes: u.sent, Total: u.size})
		}
	}
	return n, err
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
	if input.Action != "static-list" && input.Action != "static-create" &&
		input.Action != "address-check" && input.Action != "address-change" {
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
	case "address-check":
		if !protocol.IsLabel(input.Address) {
			return nil, errors.New("invalidAddress")
		}
		origin.Path = "/_relay/v1/cloud/addresses/" + input.Address
	case "address-change":
		if !protocol.IsLabel(input.Name) || input.Kind != "sites" && input.Kind != "tunnels" {
			return nil, errors.New("invalidSite")
		}
		origin.Path = "/_relay/v1/cloud/" + input.Kind + "/" + input.Name + "/address"
		data, _ := json.Marshal(map[string]string{"address": input.Address})
		body, method = bytes.NewReader(data), http.MethodPut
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
		var report statichost.PackReport
		if input.Progress != nil {
			input.Progress(StaticProgress{Stage: "packaging"})
			report = func(files int, bytes int64) {
				if files == 1 || files%16 == 0 {
					input.Progress(StaticProgress{Stage: "packaging", Files: files, Bytes: bytes})
				}
			}
		}
		if err := statichost.PackWithReport(ctx, input.Folder, file, report); err != nil {
			var issue *statichost.AssetError
			if errors.As(err, &issue) {
				return nil, issue
			}
			return nil, errors.New("hostingUnavailable")
		}
		size, err = file.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, errors.New("invalidBuild")
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return nil, errors.New("invalidBuild")
		}
		body, contentType, method = file, "application/zip", http.MethodPost
		if input.Progress != nil {
			input.Progress(StaticProgress{Stage: "upload", Total: size})
			body = &uploadProgress{reader: file, size: size, report: input.Progress}
		}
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
	if input.Action == "static-create" && input.Address != "" {
		request.Header.Set("X-Relay-Address", input.Address)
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
		if input.Address != "" && (input.Action == "static-create" || input.Action == "address-change") {
			var site struct {
				URL  string
				Name string
			}
			if err := json.Unmarshal(body, &site); err != nil || !validPublicationURL(site.URL, strings.ToLower(input.Address), loopback) {
				if input.Action == "static-create" {
					_, _ = Static(ctx, address, caFile, loopback, token, StaticRequest{Action: "static-delete", Name: site.Name})
				}
				return nil, errors.New("addressUnsupported")
			}
		}
		if response.StatusCode == http.StatusCreated && input.Progress != nil && (input.Action == "static-create" || input.Action == "static-update") {
			input.Progress(StaticProgress{Stage: "activation"})
			var site map[string]any
			if err := json.Unmarshal(body, &site); err == nil && site != nil {
				input.Progress(StaticProgress{Stage: "availability"})
				address, _ := site["url"].(string)
				site["available"] = staticAvailable(ctx, client, address, loopback)
				body, _ = json.Marshal(site)
			}
		}
		return body, nil
	case http.StatusUnauthorized:
		return nil, errors.New("managedUnauthorized")
	case http.StatusNotFound:
		return nil, errors.New("hostingNotFound")
	case http.StatusConflict:
		return nil, errors.New("addressTaken")
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		var failure struct {
			Error  string                 `json:"error"`
			Detail *statichost.AssetError `json:"detail"`
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&failure); err == nil {
			if failure.Detail != nil {
				return nil, failure.Detail
			}
			if failure.Error == "invalid_address" {
				return nil, errors.New("invalidAddress")
			}
		}
		return nil, errors.New("invalidBuild")
	case http.StatusTooManyRequests:
		return nil, errors.New("hostingBusy")
	case http.StatusInsufficientStorage:
		return nil, errors.New("hostingQuota")
	default:
		return nil, errors.New("hostingUnavailable")
	}
}

func staticAvailable(ctx context.Context, client *http.Client, address string, loopback bool) bool {
	site, err := parseHTTPSOrigin(address)
	if err != nil && loopback {
		site, err = parseLocalPublication(address)
	}
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, site.String(), nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK && strings.HasPrefix(res.Header.Get("Content-Type"), "text/html")
}
