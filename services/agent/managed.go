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

type ManagedProfile struct {
	Login   string `json:"login"`
	Role    string `json:"role"`
	MaxLive *int   `json:"maxLive"`
}

type ManagedTunnel struct {
	Disabled  bool   `json:"disabled"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Published bool   `json:"published"`
	Active    bool   `json:"active"`
}

type ManagedDomain struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Owner    string `json:"owner"`
	URL      string `json:"url"`
	Own      bool   `json:"own"`
	Active   bool   `json:"active"`
	Disabled bool   `json:"disabled"`
}

type ManagedReply struct {
	Domains []ManagedDomain `json:"domains,omitempty"`
	Session string          `json:"session,omitempty"`
	Name    string          `json:"name,omitempty"`
	Token   string          `json:"token,omitempty"`
	URL     string          `json:"url,omitempty"`
	Profile *ManagedProfile `json:"profile,omitempty"`
	Tunnels []ManagedTunnel `json:"tunnels,omitempty"`
}

func Managed(ctx context.Context, address, caFile string, loopback bool, action, token, name, addressLabel string) (ManagedReply, error) {
	var result ManagedReply
	passwordAuth := action == "cloud-login" || action == "cloud-register"
	if !passwordAuth && !protocol.IsToken(token) {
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
	case "cloud-admin-list":
		origin.Path = prefix + "admin/publications"
		method, want = http.MethodGet, http.StatusOK
	case "cloud-admin-disable", "cloud-admin-enable", "cloud-admin-delete":
		kind, name, ok := strings.Cut(name, "/")
		if !ok || (kind != "live" && kind != "static") || !protocol.IsLabel(name) {
			return result, errors.New("invalidTunnel")
		}
		origin.Path = prefix + "admin/publications/" + kind + "/" + name
		want = http.StatusNoContent
		if action == "cloud-admin-delete" {
			method = http.MethodDelete
		} else {
			origin.Path += "/" + strings.TrimPrefix(action, "cloud-admin-")
		}

	case "cloud-login", "cloud-register":
		origin.Path = prefix + strings.TrimPrefix(action, "cloud-")
		body, _ = json.Marshal(map[string]string{"login": name, "password": token})
	case "cloud-profile", "cloud-tunnels":
		origin.Path = prefix + strings.TrimPrefix(action, "cloud-")
		method, want = http.MethodGet, http.StatusOK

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
	if action != "cloud-enroll" && !passwordAuth {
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
		if strings.HasPrefix(action, "cloud-admin-") {
			return result, errors.New("domainUnavailable")
		}
		return result, errors.New("managedNotEnabled")
	case http.StatusUnauthorized:
		if passwordAuth {
			var failure struct {
				Error string `json:"error"`
			}
			if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&failure) == nil &&
				failure.Error == "authentication_required" {
				return result, errors.New("managedNotEnabled")
			}
			return result, errors.New("invalidCredentials")
		}
		if action == "cloud-signout" {
			return result, nil
		}
		return result, errors.New("managedUnauthorized")
	case http.StatusTooManyRequests:
		return result, errors.New("busy")
	case http.StatusForbidden:
		if action == "cloud-register" {
			return result, errors.New("registrationDisabled")
		}
		return result, errors.New("adminRequired")
	case http.StatusConflict:
		if passwordAuth {
			return result, errors.New("loginTaken")
		}
		return result, errors.New("addressTaken")
	case http.StatusBadRequest:
		return result, errors.New("invalidAddress")
	default:
		return result, errors.New("managedUnavailable")
	}
	if want == http.StatusNoContent {
		return result, nil
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 512<<10))
	var destination any = &result
	if action == "cloud-profile" {
		destination = &result.Profile
	}
	if action == "cloud-tunnels" {
		destination = &result.Tunnels
	}
	if action == "cloud-admin-list" {
		destination = &result.Domains
	}
	if err := decoder.Decode(destination); err != nil {
		return ManagedReply{}, errors.New("managedUnavailable")
	}

	if ((action == "cloud-enroll" || passwordAuth) && !protocol.IsToken(result.Session)) ||
		(action == "cloud-allocate" && (!protocol.IsLabel(result.Name) || !protocol.IsToken(result.Token))) {
		return ManagedReply{}, errors.New("managedUnavailable")
	}
	if action == "cloud-allocate" && addressLabel != "" && !validPublicationURL(result.URL, strings.ToLower(addressLabel), loopback) {
		_, _ = Managed(ctx, address, caFile, loopback, "cloud-revoke", token, result.Name, "")
		return ManagedReply{}, errors.New("addressUnsupported")
	}
	return result, nil
}
