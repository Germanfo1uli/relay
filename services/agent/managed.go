package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"relay.local/relay/packages/protocol"
)

type ManagedReply struct {
	Session string `json:"session,omitempty"`
	Name    string `json:"name,omitempty"`
	Token   string `json:"token,omitempty"`
	URL     string `json:"url,omitempty"`
}

func Managed(ctx context.Context, address, caFile string, loopback bool, action, token, name, addressLabel string) (ManagedReply, error) {
	var result ManagedReply
	if !protocol.IsToken(token) {
		return result, errors.New("managedUnauthorized")
	}
	origin, client, err := gatewayClient(address, caFile, loopback)
	if err != nil {
		return result, errors.New("invalidConfiguration")
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var body []byte
	method, want := http.MethodPost, http.StatusCreated
	const prefix = "/_relay/v1/cloud/"
	switch action {
	case "cloud-enroll":
		origin.Path = prefix + "enroll"
		body, _ = json.Marshal(map[string]string{"invitation": token})
	case "cloud-allocate":
		if !protocol.IsLabel(name) {
			return result, errors.New("invalidTunnel")
		}
		origin.Path = prefix + "tunnels"
		data := map[string]string{"prefix": name, "mode": "public"}
		if addressLabel != "" {
			data["address"] = addressLabel
		}
		body, _ = json.Marshal(data)
	case "cloud-revoke":
		if !protocol.IsLabel(name) {
			return result, errors.New("invalidTunnel")
		}
		origin.Path = prefix + "tunnels/" + name
		method, want = http.MethodDelete, http.StatusNoContent
	case "cloud-signout":
		origin.Path = prefix + "session"
		method, want = http.MethodDelete, http.StatusNoContent
	default:
		return result, errors.New("invalidConfiguration")
	}
	defer clear(body)
	req, err := http.NewRequestWithContext(ctx, method, origin.String(), bytes.NewReader(body))
	if err != nil {
		return result, errors.New("invalidConfiguration")
	}
	req.Header.Set("Content-Type", "application/json")
	if action != "cloud-enroll" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return result, errors.New("unreachable")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case want:
	case http.StatusNotFound:
		if action == "cloud-revoke" {
			return result, nil
		}
		return result, errors.New("managedNotEnabled")
	case http.StatusUnauthorized:
		return result, errors.New("managedUnauthorized")
	case http.StatusTooManyRequests:
		return result, errors.New("busy")
	case http.StatusConflict:
		return result, errors.New("addressTaken")
	case http.StatusBadRequest:
		return result, errors.New("invalidAddress")
	default:
		return result, errors.New("managedUnavailable")
	}
	if want == http.StatusNoContent {
		return result, nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&result); err != nil {
		return ManagedReply{}, errors.New("managedUnavailable")
	}
	if (action == "cloud-enroll" && !protocol.IsToken(result.Session)) ||
		(action == "cloud-allocate" && (!protocol.IsLabel(result.Name) || !protocol.IsToken(result.Token))) {
		return ManagedReply{}, errors.New("managedUnavailable")
	}
	if action == "cloud-allocate" && addressLabel != "" && !validPublicURL(result.URL, strings.ToLower(addressLabel)) {
		_, _ = Managed(ctx, address, caFile, loopback, "cloud-revoke", token, result.Name, "")
		return ManagedReply{}, errors.New("addressUnsupported")
	}
	return result, nil
}
