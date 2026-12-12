package integration

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"relay.local/relay/services/controlplane"
)

// Use a new disposable PostgreSQL database for each run.
func TestManagedGateway(t *testing.T) {
	dsn := os.Getenv("RELAY_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set RELAY_TEST_POSTGRES to a disposable database")
	}
	store, err := controlplane.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	invite, err := store.Invite(t.Context(), "first", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Invite(t.Context(), "blocked-in-pilot", true); err != controlplane.ErrSingleTenant {
		t.Fatalf("pilot accepted second account: %v", err)
	}
	secondInvite, err := store.Invite(t.Context(), "second-for-isolation-test", false)
	if err != nil {
		t.Fatal(err)
	}
	h := startHarness(t, nil, store)

	call := func(method, path, token string, body any, want int, into any) {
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
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s got %d, want %d", method, path, res.StatusCode, want)
		}
		if into != nil {
			if err := json.NewDecoder(res.Body).Decode(into); err != nil {
				t.Fatal(err)
			}
		}
	}

	var first, second struct{ Session string }
	call("POST", "enroll", "", map[string]string{"invitation": invite}, 201, &first)
	call("POST", "enroll", "", map[string]string{"invitation": invite}, 401, nil)
	call("POST", "enroll", "", map[string]string{"invitation": secondInvite}, 201, &second)
	call("POST", "tunnels", "", map[string]string{"prefix": "site", "mode": "public"}, 401, nil)

	var selected controlplane.Allocation
	call("POST", "tunnels", first.Session, map[string]string{"prefix": "site", "mode": "password"}, 201, &selected)
	if selected.Token == "" || selected.Password == "" || !strings.HasPrefix(selected.Name, "site-") {
		t.Fatal("incomplete allocation")
	}
	call("DELETE", "tunnels/"+selected.Name, second.Session, nil, 404, nil)
	var otherTunnels []controlplane.Tunnel
	call("GET", "tunnels", second.Session, nil, 200, &otherTunnels)
	if len(otherTunnels) != 0 {
		t.Fatal("cross-account metadata disclosure")
	}

	port := local(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("Relay access password was forwarded to the local app")
		}
		_, _ = io.WriteString(w, "private content")
	})
	events, _, _ := h.start(t, selected.Name, selected.Token, port)
	event(t, events, "connected")
	h.get(t, selected.URL, 401)
	req, _ := http.NewRequest(http.MethodGet, selected.URL, nil)
	req.SetBasicAuth("relay", selected.Password)
	response, err := h.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || string(content) != "private content" {
		t.Fatalf("valid site password failed: status %d", response.StatusCode)
	}
	call("DELETE", "tunnels/"+selected.Name, first.Session, nil, 204, nil)
	event(t, events, "reconnecting")
	h.get(t, selected.URL, 404)
	// The same label is allocated atomically even across separate accounts.
	var live controlplane.Allocation
	call("GET", "addresses/www", first.Session, nil, 400, nil)
	call("POST", "tunnels", first.Session, map[string]string{"prefix": "site", "mode": "public", "address": "managed-fixture"}, 201, &live)
	call("POST", "tunnels", second.Session, map[string]string{"prefix": "site", "mode": "public", "address": "managed-fixture"}, 409, nil)
	call("PUT", "tunnels/"+live.Name+"/address", second.Session, map[string]string{"address": "stolen-fixture"}, 404, nil)
	aliasEvents, _, _ := h.start(t, live.Name, live.Token, port)
	if connected := event(t, aliasEvents, "connected"); connected.PublicURL != live.URL {
		t.Fatalf("unexpected alias %s", connected.PublicURL)
	}
	h.get(t, live.URL, 200)
	var changed struct{ URL string }
	call("PUT", "tunnels/"+live.Name+"/address", first.Session, map[string]string{"address": "renamed-fixture"}, 200, &changed)
	event(t, aliasEvents, "reconnecting")
	if connected := event(t, aliasEvents, "connected"); connected.PublicURL != changed.URL {
		t.Fatalf("unexpected alias after reconnect %s", connected.PublicURL)
	}
	h.get(t, live.URL, 404)
	h.get(t, changed.URL, 200)
	call("DELETE", "tunnels/"+live.Name, first.Session, nil, 204, nil)
	call("POST", "tunnels", second.Session, map[string]string{"prefix": "site", "mode": "public", "address": "renamed-fixture"}, 409, nil)
	call("DELETE", "session", first.Session, nil, 204, nil)
	call("GET", "tunnels", first.Session, nil, 401, nil)

	account, err := store.Authenticate(t.Context(), second.Session)
	if err != nil {
		t.Fatal(err)
	}
	// Competing requests start together and can never both reserve the name.
	type result struct {
		allocation controlplane.Allocation
		err        error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			allocation, err := store.Allocate(t.Context(), account, "race", "public", 0, "race-fixture")
			results <- result{allocation, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || !errors.Is(b.err, controlplane.ErrAddressTaken) {
		t.Fatalf("concurrent allocation got %v and %v", a.err, b.err)
	}
	if err := store.Revoke(t.Context(), account, a.allocation.Name); err != nil {
		t.Fatal(err)
	}
	temporary, err := store.Allocate(t.Context(), account, "timed", "temporary", 75*time.Millisecond, "")
	if err != nil {
		t.Fatal(err)
	}
	wait := time.NewTimer(120 * time.Millisecond)
	defer wait.Stop()
	select {
	case <-wait.C:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	if _, err := store.Credential(t.Context(), temporary.Name); err != controlplane.ErrMissing {
		t.Fatalf("expired route returned a credential: %v", err)
	}
}

func TestManagedBrowserSiteRules(t *testing.T) {
	if err := controlplane.CheckDomains("control.one.test", "tunnels.one.test", true); err == nil {
		t.Fatal("pilot accepted shared control and publish cookie site")
	}
	if err := controlplane.CheckDomains("control.one.test", "two.test", false); err == nil {
		t.Fatal("shared mode accepted a domain outside the Public Suffix List")
	}
	if err := controlplane.CheckDomains("control.one.test", "two.test", true); err != nil {
		t.Fatal(err)
	}
}
