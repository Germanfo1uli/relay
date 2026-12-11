package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"relay.local/relay/packages/protocol"
)

const Prefix = "/_relay/v1/cloud/"

type API struct {
	Store      *Store
	Hosting    *Hosting
	PublicURL  func(string) string
	Active     func(string) bool
	Disconnect func(string)
}

func CheckDomains(control, tunnels string, pilot bool) error {
	controlRegistrable, controlErr := publicsuffix.EffectiveTLDPlusOne(control)
	tunnelRegistrable, tunnelErr := publicsuffix.EffectiveTLDPlusOne("example-probe." + tunnels)
	if controlErr != nil || tunnelErr != nil || controlRegistrable == tunnelRegistrable ||
		strings.HasSuffix(control, "."+tunnels) || control == tunnels {
		return errors.New("control and publication require separate browser sites")
	}
	suffix, _ := publicsuffix.PublicSuffix(tunnels)
	if !pilot && suffix != tunnels {
		return errors.New("shared tenant tunnel domains must be present in the compiled Public Suffix List")
	}
	return nil
}

func (a API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if len(r.Header.Values("Origin")) != 0 || r.URL.IsAbs() || r.URL.RawPath != "" || r.URL.RawQuery != "" {
		fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	path := strings.TrimPrefix(r.URL.Path, Prefix)
	if r.Method == http.MethodPost && path == "enroll" {
		var request struct {
			Invitation string `json:"invitation"`
		}
		if !decode(w, r, &request) || !protocol.IsToken(request.Invitation) {
			fail(w, http.StatusBadRequest, "invalid_invitation")
			return
		}
		token, err := a.Store.Enroll(ctx, request.Invitation)
		if a.failure(w, err) {
			return
		}
		reply(w, http.StatusCreated, map[string]string{"session": token})
		return
	}

	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(r.Header.Values("Authorization")) != 1 || !protocol.IsToken(token) {
		fail(w, http.StatusUnauthorized, "authentication_required")
		return
	}
	account, err := a.Store.Authenticate(ctx, token)
	if a.failure(w, err) {
		return
	}

	switch {
	case a.Hosting != nil && (path == "sites" || strings.HasPrefix(path, "sites/")):
		a.Hosting.control(ctx, w, r, path, account, a.PublicURL)
	case r.Method == http.MethodDelete && path == "session":
		if a.failure(w, a.Store.EndSession(ctx, token)) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && path == "tunnels":
		tunnels, err := a.Store.Tunnels(ctx, account)
		if a.failure(w, err) {
			return
		}
		for i := range tunnels {
			tunnels[i].URL = a.PublicURL(tunnels[i].Name)
			tunnels[i].Active = a.Active(tunnels[i].Name)
		}
		reply(w, http.StatusOK, tunnels)
	case r.Method == http.MethodPost && path == "tunnels":
		a.allocate(ctx, account, w, r)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "tunnels/"):
		name := strings.TrimPrefix(path, "tunnels/")
		if !protocol.IsLabel(name) {
			fail(w, http.StatusNotFound, "tunnel_not_found")
			return
		}
		if a.failure(w, a.Store.Revoke(ctx, account, name)) {
			return
		}
		a.Disconnect(name)
		w.WriteHeader(http.StatusNoContent)
	default:
		fail(w, http.StatusNotFound, "not_found")
	}
}

func (a API) allocate(ctx context.Context, account int64, w http.ResponseWriter, r *http.Request) {
	var request struct {
		Prefix     string `json:"prefix"`
		Mode       string `json:"mode"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if !decode(w, r, &request) || (a.Hosting != nil && (request.Prefix == "static" || strings.HasPrefix(request.Prefix, StaticPrefix))) || !protocol.IsLabel(request.Prefix) || len(request.Prefix) > 24 ||
		(request.Mode != "public" && request.Mode != "password" && request.Mode != "temporary") ||
		(request.Mode != "temporary" && request.TTLSeconds != 0) ||
		(request.Mode == "temporary" && (request.TTLSeconds < 60 || request.TTLSeconds > 7*86400)) {
		fail(w, http.StatusBadRequest, "invalid_tunnel")
		return
	}
	result, err := a.Store.Allocate(ctx, account, request.Prefix, request.Mode, time.Duration(request.TTLSeconds)*time.Second)
	if a.failure(w, err) {
		return
	}
	result.URL = a.PublicURL(result.Name)
	reply(w, http.StatusCreated, result)
}

func decode(w http.ResponseWriter, r *http.Request, request any) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		return false
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	return decoder.Decode(request) == nil && decoder.Decode(new(any)) == io.EOF
}

func (a API) failure(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrDenied):
		fail(w, http.StatusUnauthorized, "authentication_required")
	case errors.Is(err, ErrMissing):
		fail(w, http.StatusNotFound, "tunnel_not_found")
	case errors.Is(err, ErrQuota):
		fail(w, http.StatusTooManyRequests, "quota_reached")
	default:
		fail(w, http.StatusServiceUnavailable, "control_unavailable")
	}
	return true
}
func fail(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"error": code})
}
func reply(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
