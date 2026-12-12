package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"relay.local/relay/services/agent"
	"relay.local/relay/services/controlplane"
)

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
	hosting, err := controlplane.NewHosting(t.Context(), store, t.TempDir(), 256<<20)
	if err != nil {
		t.Fatal(err)
	}
	h := startHarnessWithAccounts(t, nil, store, hosting)
	call := func(method, path, token string, body any, status int, out any) {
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
			t.Fatalf("%s %s: got %d, want %d", method, path, res.StatusCode, status)
		}
		if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	pwd := newToken(t)
	call("POST", "register", "", map[string]string{"login": "test-user", "password": pwd, "role": "admin"}, 400, nil)
	var user struct{ Session string }
	call("POST", "register", "", map[string]string{"login": "Test-User", "password": pwd}, 201, &user)
	call("POST", "login", "", map[string]string{"login": "test-user", "password": "incorrect"}, 401, nil)
	if err := store.CreateAccount(t.Context(), "test-admin", pwd, controlplane.RoleAdmin, true, false); err != nil {
		t.Fatal(err)
	}
	admin, err := agent.Managed(t.Context(), h.controlURL, h.caFile, true, "cloud-login", pwd, "test-admin", "")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := agent.Managed(t.Context(), h.controlURL, h.caFile, true, "cloud-profile", user.Session, "", "")
	if err != nil || profile.Profile == nil || profile.Profile.Role != "user" || profile.Profile.MaxLive == nil || *profile.Profile.MaxLive != 1 {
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
	adminAgain, err := agent.Managed(t.Context(), h.controlURL, h.caFile, true, "cloud-login", pwd, "test-admin", "")
	if err != nil {
		t.Fatal(err)
	}
	call("DELETE", adminPath+"/static/"+site.Name, adminAgain.Session, nil, 204, nil)
	h.get(t, site.URL, 404)
}
