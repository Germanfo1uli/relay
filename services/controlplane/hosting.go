package controlplane

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/time/rate"

	"relay.local/relay/packages/protocol"
	"relay.local/relay/services/statichost"
)

const StaticPrefix = "static-"
const maxSites = 8
const retainedVersions = 4

type Hosting struct {
	store     *Store
	root      string
	quota     int64
	changes   sync.Mutex
	readers   chan struct{}
	requests  *rate.Limiter
	bandwidth *rate.Limiter
}

type SiteVersion struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"publishedAt"`
}

type Site struct {
	Name           string        `json:"name"`
	Label          string        `json:"label"`
	URL            string        `json:"url"`
	Version        string        `json:"version"`
	SPA            bool          `json:"spa"`
	Blocked        bool          `json:"blocked,omitempty"`
	Versions       []string      `json:"versions"`
	VersionHistory []SiteVersion `json:"versionHistory,omitempty"`
}

func NewHosting(ctx context.Context, store *Store, root string, quota int64) (*Hosting, error) {
	if !filepath.IsAbs(root) || quota < 256<<20 || quota > 10<<30 {
		return nil, errors.New("use an absolute static storage directory and a 256 MiB–10 GiB budget")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	var conflict bool
	err := store.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_tunnels WHERE name LIKE 'static-%' AND revoked_at IS NULL)").Scan(&conflict)
	if err != nil || conflict {
		return nil, errors.New("static hosting requires the static- hostname prefix to be unused by live tunnels")
	}
	h := &Hosting{store: store, root: root, quota: quota, readers: make(chan struct{}, 40),
		requests: rate.NewLimiter(180, 192), bandwidth: rate.NewLimiter(32<<20, 1<<20)}
	if err := h.cleanup(ctx); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *Hosting) ServePublic(w http.ResponseWriter, r *http.Request, name string) {
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasPrefix(r.URL.Path, "/_relay/") || len(r.Header.Values("Range")) > 1 || strings.Contains(r.Header.Get("Range"), ",") {
		http.NotFound(w, r)
		return
	}
	wait := time.NewTimer(1200 * time.Millisecond)
	defer wait.Stop()
	select {
	case h.readers <- struct{}{}:
		defer func() { <-h.readers }()
	case <-r.Context().Done():
		return
	case <-wait.C:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "hosting is busy", http.StatusTooManyRequests)
		return
	}
	if !h.requests.Allow() {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "hosting is busy", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 38*time.Second)
	defer cancel()
	var account int64
	var version string
	var spa bool
	query, cancelQuery := context.WithTimeout(ctx, 2*time.Second)
	err := h.store.pool.QueryRow(query, `SELECT s.account_id, s.active_version, s.spa
		FROM relay_hosted_sites s JOIN relay_accounts a ON a.id=s.account_id
		WHERE s.name=$1 AND NOT s.disabled AND NOT a.disabled AND a.role='admin'
		AND COALESCE((SELECT address FROM relay_public_addresses WHERE kind='static' AND publication=s.name), s.name)=$2`,
		name, strings.ToLower(strings.SplitN(r.Host, ".", 2)[0])).Scan(&account, &version, &spa)
	cancelQuery()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	release := func(context.Context, string, string) (string, bool, error) { return version, spa, nil }
	statichost.Handler(h.root, accountDir(account), name, release).ServeHTTP(
		&limitedResponse{ResponseWriter: w, context: ctx, limit: h.bandwidth}, r.WithContext(ctx))
}

type limitedResponse struct {
	http.ResponseWriter
	context context.Context
	limit   *rate.Limiter
}

func (w *limitedResponse) Write(data []byte) (int, error) {
	written := 0
	for len(data) != 0 {
		chunk := data[:min(64<<10, len(data))]
		if err := w.limit.WaitN(w.context, len(chunk)); err != nil {
			return written, err
		}
		n, err := w.ResponseWriter.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
		if n != len(chunk) {
			return written, io.ErrShortWrite
		}
		data = data[n:]
	}
	return written, nil
}

func accountDir(id int64) string { return "a" + strconv.FormatInt(id, 10) }

func (h *Hosting) control(ctx context.Context, w http.ResponseWriter, r *http.Request, path string, account int64, public func(string) string) {
	if path == "sites" && r.Method == http.MethodGet {
		rows, err := h.store.pool.Query(ctx, `SELECT s.name, s.label, s.active_version, s.spa, s.disabled,
			ARRAY(SELECT v.version FROM relay_hosted_versions v WHERE v.site=s.name ORDER BY v.created_at DESC,v.version),
			(SELECT COALESCE(jsonb_agg(jsonb_build_object('version',v.version,'publishedAt',v.created_at)
			  ORDER BY v.created_at DESC,v.version),'[]'::jsonb) FROM relay_hosted_versions v WHERE v.site=s.name),
			COALESCE((SELECT address FROM relay_public_addresses WHERE kind='static' AND publication=s.name),s.name)
			FROM relay_hosted_sites s WHERE s.account_id=$1 ORDER BY s.name`, account)
		if err != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		defer rows.Close()
		sites := []Site{}
		for rows.Next() {
			var s Site
			var address string
			if err := rows.Scan(&s.Name, &s.Label, &s.Version, &s.SPA, &s.Blocked, &s.Versions, &s.VersionHistory, &address); err != nil {
				fail(w, 503, "hosting_unavailable")
				return
			}
			s.URL = public(address)
			sites = append(sites, s)
		}
		if rows.Err() != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		reply(w, 200, sites)
		return
	}
	if !h.changes.TryLock() {
		fail(w, 429, "hosting_busy")
		return
	}
	defer h.changes.Unlock()
	name, action, _ := strings.Cut(strings.TrimPrefix(path, "sites/"), "/")
	if path != "sites" && (!strings.HasPrefix(name, StaticPrefix) || !protocol.IsLabel(name)) {
		fail(w, 404, "site_not_found")
		return
	}
	switch {
	case path == "sites" && r.Method == http.MethodPost,
		path != "sites" && action == "versions" && r.Method == http.MethodPost:
		h.upload(w, r, account, name, path == "sites", public)
	case path != "sites" && action == "activate" && r.Method == http.MethodPost:
		var data struct {
			Version string `json:"version"`
		}
		if !decode(w, r, &data) || !validVersion(data.Version) {
			fail(w, 400, "invalid_version")
			return
		}
		tag, err := h.store.pool.Exec(ctx, `UPDATE relay_hosted_sites s SET active_version=v.version, spa=v.spa
			FROM relay_hosted_versions v WHERE s.name=$1 AND s.account_id=$2 AND NOT s.disabled AND v.site=s.name AND v.version=$3`,
			name, account, data.Version)
		if err != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		if tag.RowsAffected() != 1 {
			fail(w, 404, "site_not_found")
			return
		}
		w.WriteHeader(204)
	case path != "sites" && action == "" && r.Method == http.MethodDelete:
		if err := h.remove(ctx, account, name); err != nil {
			if errors.Is(err, ErrMissing) {
				fail(w, 404, "site_not_found")
			} else {
				fail(w, 503, "hosting_unavailable")
			}
			return
		}
		w.WriteHeader(204)
	default:
		fail(w, 404, "site_not_found")
	}
}

func validVersion(version string) bool {
	return len(version) == 64 && strings.Trim(version, "0123456789abcdef") == ""
}

func (h *Hosting) upload(w http.ResponseWriter, r *http.Request, account int64, name string, create bool, public func(string) string) {
	if r.Header.Get("Content-Type") != "application/zip" || r.ContentLength <= 0 ||
		r.ContentLength > statichost.MaxArchive {
		fail(w, 413, "archive_size_or_type")
		return
	}
	spaHeader := r.Header.Get("X-Relay-SPA")
	if spaHeader != "" && spaHeader != "true" {
		fail(w, 400, "invalid_site")
		return
	}
	spa := spaHeader == "true"
	label := r.Header.Get("X-Relay-Site")
	address := strings.ToLower(r.Header.Get("X-Relay-Address"))
	if address != "" && (!create || !ValidAddress(address)) {
		fail(w, 400, "invalid_address")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 75*time.Second)
	defer cancel()
	if create {
		if !protocol.IsLabel(label) || len(label) > 20 {
			fail(w, 400, "invalid_site")
			return
		}
		var count int
		if h.store.pool.QueryRow(ctx, `SELECT count(*) FROM relay_hosted_sites WHERE account_id=$1`, account).Scan(&count) != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		if count >= maxSites {
			fail(w, 429, "site_quota")
			return
		}
		token, _, err := protocol.NewToken()
		if err != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		// Lower-case hex yields a DNS label without depending on base64 punctuation.
		name = StaticPrefix + hex.EncodeToString([]byte(token[:10]))
	} else if err := h.store.pool.QueryRow(ctx, `SELECT label FROM relay_hosted_sites WHERE account_id=$1 AND name=$2 AND NOT disabled`, account, name).Scan(&label); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 404, "site_not_found")
		} else {
			fail(w, 503, "hosting_unavailable")
		}
		return
	}
	used, err := diskUsage(h.root)
	if err != nil {
		fail(w, 503, "hosting_unavailable")
		return
	}
	// Reserve space for the staged archive, extracted content, filesystem blocks and inodes.
	if used+statichost.UploadReserve > h.quota {
		if h.cleanup(ctx) != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		used, err = diskUsage(h.root)
		if err != nil {
			fail(w, 503, "hosting_unavailable")
			return
		}
		if used+statichost.UploadReserve > h.quota {
			fail(w, 507, "disk_quota")
			return
		}
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(60 * time.Second))
	_ = controller.SetWriteDeadline(time.Now().Add(80 * time.Second))
	defer r.Body.Close()
	if create {
		defer os.Remove(filepath.Join(h.root, accountDir(account), name))
	}
	digest, err := statichost.Snapshot(ctx, h.root, accountDir(account), name, http.MaxBytesReader(w, r.Body, statichost.MaxArchive))
	if err != nil {
		var issue *statichost.AssetError
		switch {
		case errors.As(err, &issue):
			reply(w, 400, map[string]any{"error": "invalid_archive", "detail": issue})
		case errors.Is(err, statichost.ErrArchive):
			reply(w, 400, map[string]any{"error": "invalid_archive", "detail": &statichost.AssetError{
				Code: "invalid_archive", Stage: "server_validation", Action: "retry",
			}})
		default:
			fail(w, 503, "hosting_unavailable")
		}
		return
	}
	if err := h.activate(ctx, account, name, label, digest, address, spa, create); err != nil {
		if errors.Is(err, ErrAddressTaken) {
			_ = os.RemoveAll(filepath.Join(h.root, accountDir(account), name, digest))
			fail(w, 409, "address_taken")
			return
		}
		// A commit can reach PostgreSQL even if the client loses its connection.
		// Cleanup consults committed state before removing any files.
		fail(w, 503, "hosting_unavailable")
		return
	}
	if actual, err := h.store.AddressFor(ctx, StaticAddress, name); err == nil {
		address = actual
	}
	if address == "" {
		address = name
	}
	reply(w, 201, Site{Name: name, Label: label, URL: public(address), Version: digest, SPA: spa})
}

func (h *Hosting) activate(ctx context.Context, account int64, name, label, digest, address string, spa, create bool) error {
	tx, err := h.store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if create {
		if address != "" {
			if err := lockAddresses(ctx, tx); err != nil {
				return err
			}
			if err := reserveAddress(ctx, tx, StaticAddress, name, address); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO relay_hosted_sites(name,account_id,label,active_version,spa)
			VALUES($1,$2,$3,$4,$5)`, name, account, label, digest, spa); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO relay_hosted_versions(site,version,spa) VALUES($1,$2,$3)
		ON CONFLICT(site,version) DO UPDATE SET spa=excluded.spa,created_at=now()`, name, digest, spa); err != nil {
		return err
	}
	updated, err := tx.Exec(ctx, `UPDATE relay_hosted_sites SET active_version=$1,spa=$2 WHERE name=$3 AND account_id=$4 AND NOT disabled`, digest, spa, name, account)
	if err != nil {
		return err
	}
	if updated.RowsAffected() != 1 {
		return ErrMissing
	}
	rows, err := tx.Query(ctx, `DELETE FROM relay_hosted_versions WHERE site=$1 AND version IN (
		SELECT version FROM relay_hosted_versions WHERE site=$1 AND version!=$2
		ORDER BY created_at DESC,version OFFSET $3) RETURNING version`, name, digest, retainedVersions-1)
	if err != nil {
		return err
	}
	old, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	for _, v := range old {
		if validVersion(v) {
			_ = os.RemoveAll(filepath.Join(h.root, accountDir(account), name, v))
		}
	}
	return nil
}

func (h *Hosting) remove(ctx context.Context, account int64, name string) error {
	tx, err := h.store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM relay_hosted_sites WHERE account_id=$1 AND name=$2`, account, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrMissing
	}
	if err := releaseAddress(ctx, tx, StaticAddress, name); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(h.root, accountDir(account), name))
}

func diskUsage(root string) (int64, error) {
	var size int64
	err := filepath.WalkDir(root, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		size += 4096
		if !e.IsDir() {
			info, err := e.Info()
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	return size, err
}

func (h *Hosting) cleanup(ctx context.Context) error {
	rows, err := h.store.pool.Query(ctx, `SELECT s.account_id,s.name,v.version
		FROM relay_hosted_sites s JOIN relay_hosted_versions v ON v.site=s.name`)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for rows.Next() {
		var account int64
		var site, version string
		if err := rows.Scan(&account, &site, &version); err != nil {
			rows.Close()
			return err
		}
		keep[filepath.Join(accountDir(account), site, version)] = true
	}
	if rows.Err() != nil {
		return rows.Err()
	}
	return filepath.WalkDir(h.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(h.root, path)
		if err != nil {
			return err
		}
		// Only Relay's own version directories and interrupted upload staging are collected.
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) == 3 && d.IsDir() && strings.HasPrefix(parts[1], StaticPrefix) &&
			(validVersion(parts[2]) || strings.HasPrefix(parts[2], ".upload-")) && !keep[rel] {
			if err := os.RemoveAll(path); err != nil {
				return fmt.Errorf("collect interrupted upload: %w", err)
			}
			return filepath.SkipDir
		}
		return ctx.Err()
	})
}

func (s *Store) BlockHostedSite(ctx context.Context, name string) error {
	if !protocol.IsLabel(name) || !strings.HasPrefix(name, StaticPrefix) {
		return ErrMissing
	}
	tag, err := s.pool.Exec(ctx, `UPDATE relay_hosted_sites SET disabled=true WHERE name=$1`, name)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrMissing
	}
	return nil
}
