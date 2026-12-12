package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/time/rate"

	"relay.local/relay/packages/protocol"
)

const Prefix = "/_relay/v1/cloud/"

type API struct {
	Store             *Store
	Hosting           *Hosting
	Mailer            EmailSender
	AuthRate          *rate.Limiter
	PublicURL         func(string) string
	Active            func(string) bool
	Disconnect        func(string)
	DisconnectSession func([32]byte)
	Registration      bool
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

var passwordRate = rate.NewLimiter(2, 6)
var passwordWork = make(chan struct{}, 4)

func (a API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if len(r.Header.Values("Origin")) != 0 || r.URL.IsAbs() || r.URL.RawPath != "" || r.URL.RawQuery != "" {
		fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, Prefix)
	timeout := 3 * time.Second
	switch path {
	case "register", "register/resend", "login", "password-reset/request":
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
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

	if r.Method == http.MethodPost && a.handleAuth(ctx, w, r, path) {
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

	if path == adminPublicationsPath || strings.HasPrefix(path, adminPublicationsPath+"/") {
		profile, err := a.Store.Profile(ctx, account)
		if a.failure(w, err) {
			return
		}
		if profile.Role != RoleAdmin {
			fail(w, 403, "admin_required")
			return
		}
		a.adminPublications(ctx, w, r, path, account)
		return
	}

	if path == "profile" || path == "sites" || strings.HasPrefix(path, "sites/") {
		profile, err := a.Store.Profile(ctx, account)
		if a.failure(w, err) {
			return
		}
		if path == "profile" && r.Method == http.MethodGet {
			reply(w, 200, profile)
			return
		}
		if path != "profile" && profile.Role != RoleAdmin {
			fail(w, 403, "admin_required")
			return
		}
	}

	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(path, "addresses/"):
		address := strings.ToLower(strings.TrimPrefix(path, "addresses/"))
		if !ValidAddress(address) {
			fail(w, 400, "invalid_address")
			return
		}
		available, err := a.Store.AddressAvailable(ctx, address)
		if a.failure(w, err) {
			return
		}
		reply(w, 200, map[string]any{"name": address, "available": available, "url": a.PublicURL(address)})
	case r.Method == http.MethodPut && (strings.HasPrefix(path, "sites/") || strings.HasPrefix(path, "tunnels/")) && strings.HasSuffix(path, "/address"):
		kind, rest, _ := strings.Cut(path, "/")
		name := strings.TrimSuffix(rest, "/address")
		var request struct {
			Address string `json:"address"`
		}
		if !protocol.IsLabel(name) || !decode(w, r, &request) {
			fail(w, 400, "invalid_address")
			return
		}
		address := strings.ToLower(request.Address)
		if !ValidAddress(address) {
			fail(w, 400, "invalid_address")
			return
		}
		if kind == "sites" {
			kind = StaticAddress
		} else {
			kind = LiveAddress
		}
		if a.failure(w, a.Store.ChangeAddress(ctx, account, kind, name, address)) {
			return
		}
		if kind == LiveAddress {
			a.Disconnect(name)
		}
		reply(w, 200, map[string]string{"url": a.PublicURL(address)})
	case a.Hosting != nil && (path == "sites" || strings.HasPrefix(path, "sites/")):
		a.Hosting.control(ctx, w, r, path, account, a.PublicURL)
	case r.Method == http.MethodDelete && path == "session":
		if a.failure(w, a.Store.EndSession(ctx, token)) {
			return
		}
		if a.DisconnectSession != nil {
			a.DisconnectSession(protocol.TokenDigest(token))
		}
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && path == "tunnels":
		tunnels, err := a.Store.Tunnels(ctx, account)
		if a.failure(w, err) {
			return
		}
		for i := range tunnels {
			address, err := a.Store.AddressFor(ctx, LiveAddress, tunnels[i].Name)
			if a.failure(w, err) {
				return
			}
			tunnels[i].URL = a.PublicURL(address)
			tunnels[i].Active = !tunnels[i].Disabled && a.Active(tunnels[i].Name)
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
		Address    string `json:"address"`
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
	address := strings.ToLower(request.Address)
	if address != "" && (!ValidAddress(address) || request.Mode == "temporary") {
		fail(w, 400, "invalid_address")
		return
	}
	result, err := a.Store.Allocate(ctx, account, request.Prefix, request.Mode, time.Duration(request.TTLSeconds)*time.Second, address)
	if a.failure(w, err) {
		return
	}
	if address == "" {
		address = result.Name
	}
	result.URL = a.PublicURL(address)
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

func (a API) mailer() EmailSender {
	if a.Mailer != nil {
		return a.Mailer
	}
	return &ConsoleEmailSender{Out: os.Stdout}
}

func (a API) allowPasswordWork(w http.ResponseWriter) (func(), bool) {
	limiter := a.AuthRate
	if limiter == nil {
		limiter = passwordRate
	}
	if !limiter.Allow() {
		fail(w, http.StatusTooManyRequests, "auth_busy")
		return nil, false
	}
	select {
	case passwordWork <- struct{}{}:
		return func() { <-passwordWork }, true
	default:
		fail(w, http.StatusTooManyRequests, "auth_busy")
		return nil, false
	}
}

func (a API) sendCodeEmail(ctx context.Context, issued IssuedCode) error {
	subject, textBody, htmlBody := renderCodeEmail(issued.Purpose, issued.Code)
	if err := a.mailer().Send(ctx, issued.Email, subject, textBody, htmlBody); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = a.Store.DeleteEmailCode(cleanupCtx, issued.ID)
		return ErrMailUnavailable
	}
	return nil
}

func (a API) handleAuth(ctx context.Context, w http.ResponseWriter, r *http.Request, path string) bool {
	switch path {
	case "register":
		if !a.Registration {
			fail(w, http.StatusForbidden, "registration_disabled")
			return true
		}
		var input struct {
			Email    string `json:"email"`
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_credentials")
			return true
		}
		release, ok := a.allowPasswordWork(w)
		if !ok {
			return true
		}
		defer release()
		issued, err := a.Store.Register(ctx, input.Email, input.Username, input.Password, false)
		if a.failure(w, err) {
			return true
		}
		if a.failure(w, a.sendCodeEmail(ctx, issued)) {
			return true
		}
		reply(w, http.StatusCreated, map[string]any{
			"status":           "verification_required",
			"email":            issued.Email,
			"cooldown_seconds": int(CodeCooldown.Seconds()),
		})
		return true

	case "register/verify":
		var input struct {
			Email string `json:"email"`
			Code  string `json:"code"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_code")
			return true
		}
		token, err := a.Store.VerifyRegistration(ctx, input.Email, input.Code)
		if a.failure(w, err) {
			return true
		}
		reply(w, http.StatusCreated, map[string]string{"session": token})
		return true

	case "register/resend":
		var input struct {
			Email string `json:"email"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_credentials")
			return true
		}
		issued, sent, err := a.Store.ResendRegisterCode(ctx, input.Email)
		if a.failure(w, err) {
			return true
		}
		if sent {
			if a.failure(w, a.sendCodeEmail(ctx, issued)) {
				return true
			}
		}
		reply(w, http.StatusOK, map[string]any{
			"status":           "sent",
			"cooldown_seconds": int(CodeCooldown.Seconds()),
		})
		return true

	case "login":
		var input struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_credentials")
			return true
		}
		release, ok := a.allowPasswordWork(w)
		if !ok {
			return true
		}
		defer release()
		issued, err := a.Store.StartLogin(ctx, input.Email, input.Password)
		if a.failure(w, err) {
			return true
		}
		if a.failure(w, a.sendCodeEmail(ctx, issued)) {
			return true
		}
		reply(w, http.StatusOK, map[string]any{
			"status":           "verification_required",
			"challenge_token":  issued.ChallengeToken,
			"cooldown_seconds": int(CodeCooldown.Seconds()),
		})
		return true

	case "login/verify":
		var input struct {
			ChallengeToken string `json:"challenge_token"`
			Code           string `json:"code"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_code")
			return true
		}
		token, err := a.Store.VerifyLogin(ctx, input.ChallengeToken, input.Code)
		if a.failure(w, err) {
			return true
		}
		reply(w, http.StatusCreated, map[string]string{"session": token})
		return true

	case "password-reset/request":
		var input struct {
			Email string `json:"email"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_credentials")
			return true
		}
		issued, sent, err := a.Store.RequestPasswordReset(ctx, input.Email)
		if a.failure(w, err) {
			return true
		}
		if sent {
			if a.failure(w, a.sendCodeEmail(ctx, issued)) {
				return true
			}
		}
		reply(w, http.StatusOK, map[string]any{
			"status":           "sent",
			"cooldown_seconds": int(CodeCooldown.Seconds()),
		})
		return true

	case "password-reset/confirm":
		var input struct {
			Email       string `json:"email"`
			Code        string `json:"code"`
			NewPassword string `json:"new_password"`
		}
		if !decode(w, r, &input) {
			fail(w, http.StatusBadRequest, "invalid_credentials")
			return true
		}
		release, ok := a.allowPasswordWork(w)
		if !ok {
			return true
		}
		defer release()
		revoked, err := a.Store.ConfirmPasswordReset(ctx, input.Email, input.Code, input.NewPassword)
		if a.failure(w, err) {
			return true
		}
		if a.DisconnectSession != nil {
			for _, digest := range revoked {
				a.DisconnectSession(digest)
			}
		}
		reply(w, http.StatusOK, map[string]string{"status": "password_updated"})
		return true

	default:
		return false
	}
}

func (a API) failure(w http.ResponseWriter, err error) bool {
	var cooldown *CooldownError
	switch {
	case err == nil:
		return false
	case errors.As(err, &cooldown):
		reply(w, http.StatusTooManyRequests, map[string]any{
			"error":       "resend_cooldown",
			"retry_after": cooldown.RetryAfter,
		})
	case errors.Is(err, ErrCredentials):
		fail(w, http.StatusUnauthorized, "invalid_credentials")
	case errors.Is(err, ErrEmailTaken):
		fail(w, http.StatusConflict, "email_taken")
	case errors.Is(err, ErrEmailNotVerified):
		fail(w, http.StatusForbidden, "email_not_verified")
	case errors.Is(err, ErrInvalidCode):
		fail(w, http.StatusUnauthorized, "invalid_code")
	case errors.Is(err, ErrCodeExpired):
		fail(w, http.StatusUnauthorized, "code_expired")
	case errors.Is(err, ErrCodeAttemptsExceeded):
		fail(w, http.StatusTooManyRequests, "code_attempts_exceeded")
	case errors.Is(err, ErrMailUnavailable):
		fail(w, http.StatusServiceUnavailable, "mail_unavailable")
	case errors.Is(err, ErrDenied):
		fail(w, http.StatusUnauthorized, "authentication_required")
	case errors.Is(err, ErrMissing):
		fail(w, http.StatusNotFound, "tunnel_not_found")
	case errors.Is(err, ErrAddressTaken):
		fail(w, http.StatusConflict, "address_taken")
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
