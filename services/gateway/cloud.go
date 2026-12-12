package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/hashicorp/yamux"
	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/controlplane"
)

func (g *Gateway) attachment(ctx context.Context, name string, digest [sha256.Size]byte) (int64, bool, bool, error) {
	if g.cloud == nil {
		expected, exists := g.config.Devices[name]
		if subtle.ConstantTimeCompare(expected[:], digest[:]) != 1 || !exists {
			return 0, false, false, controlplane.ErrDenied
		}
		return 0, false, false, nil
	}
	query, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return g.config.Cloud.Attachment(query, name, digest[:])
}

func invalidCredential(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "invalid tunnel credentials", http.StatusUnauthorized)
}

func (g *Gateway) authorizePublic(w http.ResponseWriter, r *http.Request, name string) bool {
	query, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	credential, err := g.config.Cloud.Credential(query, name)
	if errors.Is(err, controlplane.ErrMissing) {
		g.disconnect(name)
		http.NotFound(w, r)
		return false
	}
	if err != nil {
		http.Error(w, "credential store unavailable", http.StatusServiceUnavailable)
		return false
	}
	if credential.PasswordDigest != nil {
		w.Header().Set("Cache-Control", "private, no-store")
		user, password, ok := r.BasicAuth()
		digest := protocol.TokenDigest(password)
		if !ok || user != "relay" || len(r.Header.Values("Authorization")) != 1 ||
			subtle.ConstantTimeCompare(digest[:], credential.PasswordDigest) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Relay publication", charset="UTF-8"`)
			http.Error(w, "website password required", http.StatusUnauthorized)
			return false
		}
		r.Header.Del("Authorization")
	}
	return true
}

func (g *Gateway) active(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot := g.slots[name]
	return slot != nil && slot.session != nil && !slot.session.IsClosed()
}

func (g *Gateway) disconnect(name string) {
	g.mu.Lock()
	slot := g.slots[name]
	if slot == nil || slot.session == nil {
		g.mu.Unlock()
		return
	}
	session := slot.session
	g.mu.Unlock()
	_ = session.Close()
}

func (g *Gateway) disconnectSession(digest [sha256.Size]byte) {
	g.mu.Lock()
	var sessions []*yamux.Session
	for _, slot := range g.slots {
		if slot.deviceSession == digest && slot.session != nil {
			sessions = append(sessions, slot.session)
		}
	}
	g.mu.Unlock()
	for _, session := range sessions {
		_ = session.Close()
	}
}

func (g *Gateway) cloudReady(ctx context.Context) bool {
	check, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return g.config.Cloud.Ping(check) == nil
}

// A cold HTTP/2 navigation can schedule more than 100 requests in one
// burst. Sustained rate and concurrent yamux streams are bounded separately.
const liveBurst = 256
const liveRequestsPerSecond = 64

func (g *Gateway) allowPublic(slot *tunnel) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	slot.budget = min(liveBurst, slot.budget+now.Sub(slot.refill).Seconds()*liveRequestsPerSecond)
	slot.refill = now
	if slot.budget < 1 {
		return false
	}
	slot.budget--
	return true
}

// WatchCredentials closes established streams after expiry or operator revocation,
// including a connection that would otherwise stay open without new requests.
func (g *Gateway) WatchCredentials(ctx context.Context) {
	if g.cloud == nil {
		return
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			g.mu.Lock()
			names := make([]string, 0, len(g.slots))
			devices := make(map[[sha256.Size]byte]bool)
			for name, slot := range g.slots {
				if slot.session != nil {
					names = append(names, name)
					if slot.deviceSession != ([sha256.Size]byte{}) {
						devices[slot.deviceSession] = true
					}
				}
			}
			g.mu.Unlock()
			if len(names) == 0 {
				continue
			}
			query, cancel := context.WithTimeout(ctx, 2*time.Second)
			invalid, err := g.config.Cloud.InvalidTunnels(query, names)
			cancel()
			if err != nil {
				g.config.Logger.Warn("credential check unavailable")
				continue
			}
			for _, name := range invalid {
				g.disconnect(name)
			}
			if len(devices) != 0 {
				digests := make([][]byte, 0, len(devices))
				for digest := range devices {
					digests = append(digests, digest[:])
				}
				query, cancel := context.WithTimeout(ctx, 2*time.Second)
				active, err := g.config.Cloud.ActiveSessions(query, digests)
				cancel()
				if err != nil {
					continue
				}
				for _, digest := range active {
					delete(devices, [sha256.Size]byte(digest))
				}
				for digest := range devices {
					g.disconnectSession(digest)
				}
			}
		}
	}
}
