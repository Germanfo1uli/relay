package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"relay.local/relay/services/agent"
	"relay.local/relay/services/controlplane"
)

func apiCall(t *testing.T, h *harness, method, path, token string, body any, status int, out any) {
	t.Helper()
	var input io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		input = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, h.controlURL+controlplane.Prefix+path, input)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		t.Fatalf("%s %s: got %d (%s), want %d", method, path, res.StatusCode, strings.TrimSpace(string(raw)), status)
	}
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCloudAccounts(t *testing.T) {
	dsn := os.Getenv("RELAY_TEST_POSTGRES_ACCOUNTS")
	if dsn == "" {
		t.Skip("set RELAY_TEST_POSTGRES_ACCOUNTS to a disposable database")
	}
	store, err := controlplane.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	var clockMu sync.Mutex
	now := time.Now().UTC()
	store.SetClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	hosting, err := controlplane.NewHosting(t.Context(), store, t.TempDir(), 256<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := startHarnessWithAccounts(t, nil, store, hosting)
	call := func(method, path, token string, body any, status int, out any) {
		t.Helper()
		apiCall(t, h, method, path, token, body, status, out)
	}

	pwd := newToken(t)
	userEmail := "test-user@example.com"
	adminEmail := "test-admin@example.com"

	// Unknown field ("role") must be rejected.
	call("POST", "register", "", map[string]string{"email": userEmail, "username": "Test User", "password": pwd, "role": "admin"}, 400, nil)

	// Register creates an unverified account and sends a 6-digit code (no session yet).
	call("POST", "register", "", map[string]string{"email": "Test-User@example.com", "username": "Test User", "password": pwd}, 201, nil)
	regMail, ok := h.mailer.LastFor(userEmail)
	if !ok || len(regMail.Code) != 6 {
		t.Fatalf("expected registration verification email, got %+v ok=%v", regMail, ok)
	}

	// Unverified account cannot log in.
	var unverifiedErr struct{ Error string }
	call("POST", "login", "", map[string]string{"email": userEmail, "password": pwd}, 403, &unverifiedErr)
	if unverifiedErr.Error != "email_not_verified" {
		t.Fatalf("expected email_not_verified, got %+v", unverifiedErr)
	}

	// Verify registration and obtain session.
	var user struct{ Session string }
	call("POST", "register/verify", "", map[string]string{"email": userEmail, "code": regMail.Code}, 201, &user)

	// Invalid password on login returns 401.
	call("POST", "login", "", map[string]string{"email": userEmail, "password": "incorrect"}, 401, nil)

	// Provision admin via operator API, then log in via 2-step email OTP using agent.ManagedAuth.
	if err := store.CreateAccount(t.Context(), adminEmail, "Test Admin", pwd, controlplane.RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	adminLogin, err := agent.ManagedAuth(t.Context(), h.controlURL, h.caFile, true, agent.ManagedAuthRequest{
		Action: "cloud-login", Email: adminEmail, Password: pwd,
	})
	if err != nil || adminLogin.ChallengeToken == "" {
		t.Fatalf("admin login step 1 failed: %+v %v", adminLogin, err)
	}
	adminMail, ok := h.mailer.LastFor(adminEmail)
	if !ok || len(adminMail.Code) != 6 {
		t.Fatalf("expected admin login verification email, got %+v ok=%v", adminMail, ok)
	}
	admin, err := agent.ManagedAuth(t.Context(), h.controlURL, h.caFile, true, agent.ManagedAuthRequest{
		Action: "cloud-login-verify", ChallengeToken: adminLogin.ChallengeToken, Code: adminMail.Code,
	})
	if err != nil || admin.Session == "" {
		t.Fatalf("admin login step 2 failed: %+v %v", admin, err)
	}

	profile, err := agent.Managed(t.Context(), h.controlURL, h.caFile, true, "cloud-profile", user.Session, "", "")
	if err != nil || profile.Profile == nil || profile.Profile.Username != "Test User" || profile.Profile.Email != userEmail ||
		profile.Profile.Role != "user" || profile.Profile.MaxLive == nil || *profile.Profile.MaxLive != 1 {
		t.Fatalf("unexpected user profile: %+v %v", profile.Profile, err)
	}
	call("GET", "sites", user.Session, nil, 403, nil)
	call("POST", "sites", user.Session, nil, 403, nil)

	allocate := func(token, prefix string) controlplane.Allocation {
		t.Helper()
		var value controlplane.Allocation
		call("POST", "tunnels", token, map[string]string{"prefix": prefix, "mode": "public"}, 201, &value)
		return value
	}
	u1, u2 := allocate(user.Session, "user-one"), allocate(user.Session, "user-two")
	a1, a2 := allocate(admin.Session, "admin-one"), allocate(admin.Session, "admin-two")
	call("DELETE", "tunnels/"+u1.Name, admin.Session, nil, 404, nil)
	var adminSites []controlplane.Tunnel
	call("GET", "tunnels", admin.Session, nil, 200, &adminSites)
	for _, site := range adminSites {
		if site.Name != a1.Name && site.Name != a2.Name {
			t.Fatal("cross-account site in list")
		}
	}
	port := local(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<h1>Test site</h1>")
	})
	reject := func(done <-chan error, status string) {
		t.Helper()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), status) {
				t.Fatalf("want attachment rejection %s, got %v", status, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("attachment was not rejected")
		}
	}
	_, wrong, _ := h.start(t, u1.Name, admin.Session, port)
	reject(wrong, "401")
	_, oldToken, _ := h.start(t, u1.Name, u1.Token, port)
	reject(oldToken, "401")

	events, _, _ := h.start(t, u1.Name, user.Session, port)
	connected := event(t, events, "connected")
	if connected.PublicURL != u1.URL || !strings.HasPrefix(u1.URL, "http://") {
		t.Fatalf("unexpected local publication URL %s (wanted %s)", connected.PublicURL, u1.URL)
	}
	h.get(t, u1.URL, 200)
	// Sending a control hostname to the separate HTTP listener must fail.
	controlHTTP := strings.Replace(u1.URL, u1.Name+".relay.localhost", control, 1)
	h.get(t, controlHTTP+controlplane.Prefix+"profile", 421)
	_, overQuota, _ := h.start(t, u2.Name, user.Session, port)
	reject(overQuota, "403")
	for _, site := range []controlplane.Allocation{a1, a2} {
		events, _, _ := h.start(t, site.Name, admin.Session, port)
		event(t, events, "connected")
	}
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "index.html"), []byte("<h1>Permanent test</h1>"), 0600); err != nil {
		t.Fatal(err)
	}
	var site controlplane.Site
	data, err := agent.Static(t.Context(), h.controlURL, h.caFile, true, admin.Session, agent.StaticRequest{Action: "static-create", Folder: folder, Label: "permanent", Address: "permanent-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &site); err != nil {
		t.Fatal(err)
	}
	adminPath := "admin/publications"
	call("GET", adminPath, user.Session, nil, 403, nil)
	call("POST", adminPath+"/live/"+u1.Name+"/disable", user.Session, nil, 403, nil)
	call("DELETE", adminPath+"/live/"+u2.Name, user.Session, nil, 403, nil)
	var domains []controlplane.AdminPublication
	call("GET", adminPath, admin.Session, nil, 200, &domains)
	own, others := 0, 0
	for _, domain := range domains {
		if domain.Own {
			own++
		} else {
			others++
		}
	}
	if own != 3 || others != 2 {
		t.Fatalf("unexpected domain scopes %d/%d", own, others)
	}
	call("POST", adminPath+"/live/"+u1.Name+"/disable", admin.Session, nil, 204, nil)
	h.get(t, u1.URL, 404)
	event(t, events, "reconnecting")
	call("POST", adminPath+"/live/"+u1.Name+"/enable", admin.Session, nil, 204, nil)
	event(t, events, "connected")
	h.get(t, u1.URL, 200)
	call("DELETE", adminPath+"/live/"+u2.Name, admin.Session, nil, 204, nil)
	call("GET", "tunnels", user.Session, nil, 200, &domains)
	if len(domains) != 1 || domains[0].Name != u1.Name {
		t.Fatal("deleted live domain still listed")
	}
	call("POST", adminPath+"/static/"+site.Name+"/disable", admin.Session, nil, 204, nil)
	h.get(t, site.URL, 404)
	call("POST", adminPath+"/static/"+site.Name+"/enable", admin.Session, nil, 204, nil)
	h.get(t, site.URL, 200)
	call("DELETE", "session", user.Session, nil, 204, nil)
	call("GET", "profile", user.Session, nil, 401, nil)
	h.get(t, u1.URL, 404)
	call("DELETE", "session", admin.Session, nil, 204, nil)
	h.get(t, site.URL, 200)

	// Advance past 60s login_verify cooldown and re-authenticate admin.
	advance(61 * time.Second)
	adminAgainLogin, err := agent.ManagedAuth(t.Context(), h.controlURL, h.caFile, true, agent.ManagedAuthRequest{
		Action: "cloud-login", Email: adminEmail, Password: pwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	adminAgainMail, _ := h.mailer.LastFor(adminEmail)
	adminAgain, err := agent.ManagedAuth(t.Context(), h.controlURL, h.caFile, true, agent.ManagedAuthRequest{
		Action: "cloud-login-verify", ChallengeToken: adminAgainLogin.ChallengeToken, Code: adminAgainMail.Code,
	})
	if err != nil {
		t.Fatal(err)
	}
	call("DELETE", adminPath+"/static/"+site.Name, adminAgain.Session, nil, 204, nil)
	h.get(t, site.URL, 404)
}

func TestCloudAccountEmailFlows(t *testing.T) {
	dsn := os.Getenv("RELAY_TEST_POSTGRES_ACCOUNTS")
	if dsn == "" {
		t.Skip("set RELAY_TEST_POSTGRES_ACCOUNTS to a disposable database")
	}
	store, err := controlplane.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	store.SetClock(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	hosting, err := controlplane.NewHosting(t.Context(), store, t.TempDir(), 256<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := startHarnessWithAccounts(t, nil, store, hosting)
	call := func(method, path, token string, body any, status int, out any) {
		t.Helper()
		apiCall(t, h, method, path, token, body, status, out)
	}

	email := "flow-user@example.com"
	pwd1 := "FirstStrongPass123!"
	pwd2 := "SecondStrongPass456!"

	// 1. Register -> cooldown 60s -> resend after 61s invalidates old code.
	call("POST", "register", "", map[string]string{"email": email, "username": "Flow User", "password": pwd1}, 201, nil)
	firstMail, ok := h.mailer.LastFor(email)
	if !ok {
		t.Fatal("missing first registration email")
	}
	// Immediate resend hits 60s cooldown.
	var coolErr struct {
		Error      string `json:"error"`
		RetryAfter int    `json:"retry_after"`
	}
	call("POST", "register/resend", "", map[string]string{"email": email}, 429, &coolErr)
	if coolErr.Error != "resend_cooldown" || coolErr.RetryAfter < 1 {
		t.Fatalf("expected resend_cooldown, got %+v", coolErr)
	}
	// Advance 61s -> resend succeeds and invalidates first code.
	advance(61 * time.Second)
	call("POST", "register/resend", "", map[string]string{"email": email}, 200, nil)
	secondMail, _ := h.mailer.LastFor(email)
	if secondMail.Code == firstMail.Code {
		// In the 1-in-1e6 chance of collision, advance and resend again.
		advance(61 * time.Second)
		call("POST", "register/resend", "", map[string]string{"email": email}, 200, nil)
		secondMail, _ = h.mailer.LastFor(email)
	}
	// Old code must fail.
	call("POST", "register/verify", "", map[string]string{"email": email, "code": firstMail.Code}, 401, nil)
	// New code succeeds and creates a session.
	var regSession struct{ Session string }
	call("POST", "register/verify", "", map[string]string{"email": email, "code": secondMail.Code}, 201, &regSession)
	// Replay of consumed registration code must fail.
	call("POST", "register/verify", "", map[string]string{"email": email, "code": secondMail.Code}, 401, nil)

	// 2. Login OTP: expired code test + max attempts (5) test + replay prevention.
	var challenge struct {
		ChallengeToken string `json:"challenge_token"`
	}
	call("POST", "login", "", map[string]string{"email": email, "password": pwd1}, 200, &challenge)
	loginMail1, _ := h.mailer.LastFor(email)
	// Advance 16 minutes -> code expired.
	advance(16 * time.Minute)
	var expErr struct{ Error string }
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": loginMail1.Code}, 401, &expErr)
	if expErr.Error != "code_expired" {
		t.Fatalf("expected code_expired, got %+v", expErr)
	}

	// Start a fresh login challenge and exhaust 5 wrong attempts.
	call("POST", "login", "", map[string]string{"email": email, "password": pwd1}, 200, &challenge)
	loginMail2, _ := h.mailer.LastFor(email)
	wrongCode := "000000"
	if loginMail2.Code == wrongCode {
		wrongCode = "999999"
	}
	for i := 0; i < 4; i++ {
		call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": wrongCode}, 401, nil)
	}
	var attemptsErr struct{ Error string }
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": wrongCode}, 429, &attemptsErr)
	if attemptsErr.Error != "code_attempts_exceeded" {
		t.Fatalf("expected code_attempts_exceeded, got %+v", attemptsErr)
	}
	// Even the correct code is now rejected because attempts are exhausted.
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": loginMail2.Code}, 429, nil)

	// Advance 61s, log in cleanly, and verify replay is rejected.
	advance(61 * time.Second)
	call("POST", "login", "", map[string]string{"email": email, "password": pwd1}, 200, &challenge)
	loginMail3, _ := h.mailer.LastFor(email)
	var loginSession struct{ Session string }
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": loginMail3.Code}, 201, &loginSession)
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": loginMail3.Code}, 401, nil)

	// 3. Password reset: anti-enumeration, cooldown suppression, confirm revokes existing sessions.
	beforeCount := len(h.mailer.Messages())
	call("POST", "password-reset/request", "", map[string]string{"email": "nonexistent@example.com"}, 200, nil)
	if len(h.mailer.Messages()) != beforeCount {
		t.Fatal("password reset sent email for nonexistent account")
	}
	call("POST", "password-reset/request", "", map[string]string{"email": email}, 200, nil)
	if len(h.mailer.Messages()) != beforeCount+1 {
		t.Fatal("expected password reset email for active account")
	}
	resetMail, _ := h.mailer.LastFor(email)
	// Immediate second request returns same 200 OK but does not send duplicate email during 60s cooldown.
	call("POST", "password-reset/request", "", map[string]string{"email": email}, 200, nil)
	if len(h.mailer.Messages()) != beforeCount+1 {
		t.Fatal("password reset violated 60s cooldown")
	}

	// Confirm password reset -> updates password & invalidates both regSession and loginSession.
	call("POST", "password-reset/confirm", "", map[string]string{"email": email, "code": resetMail.Code, "new_password": pwd2}, 200, nil)
	// Replay of reset code must fail.
	call("POST", "password-reset/confirm", "", map[string]string{"email": email, "code": resetMail.Code, "new_password": pwd2}, 401, nil)
	// Old sessions must be revoked.
	call("GET", "profile", regSession.Session, nil, 401, nil)
	call("GET", "profile", loginSession.Session, nil, 401, nil)
	// Old password must fail; new password succeeds.
	advance(61 * time.Second)
	call("POST", "login", "", map[string]string{"email": email, "password": pwd1}, 401, nil)
	call("POST", "login", "", map[string]string{"email": email, "password": pwd2}, 200, &challenge)
	loginMail4, _ := h.mailer.LastFor(email)
	var afterResetSession struct{ Session string }
	call("POST", "login/verify", "", map[string]string{"challenge_token": challenge.ChallengeToken, "code": loginMail4.Code}, 201, &afterResetSession)
	call("GET", "profile", afterResetSession.Session, nil, 200, nil)

	// 4. Backward compatibility: legacy invitation account without email can be upgraded with email+password.
	if _, err := store.Invite(t.Context(), "legacy-pilot", false); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatalf("re-running Migrate on DB with legacy row failed: %v", err)
	}
	if err := store.CreateAccount(t.Context(), "legacy@example.com", "legacy-pilot", pwd2, controlplane.RoleAdmin, false); err != nil {
		t.Fatalf("upgrading legacy invited account failed: %v", err)
	}
}
