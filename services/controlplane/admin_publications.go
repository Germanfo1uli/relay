package controlplane

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"relay.local/relay/packages/protocol"
)

const adminPublicationsPath = "admin/publications"

type AdminPublication struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	Owner    string `json:"owner"`
	URL      string `json:"url"`
	Own      bool   `json:"own"`
	Active   bool   `json:"active"`
	Disabled bool   `json:"disabled"`
}

func (a API) adminPublications(ctx context.Context, w http.ResponseWriter, r *http.Request, path string, account int64) {
	if path == adminPublicationsPath && r.Method == http.MethodGet {
		rows, err := a.Store.pool.Query(ctx, `
			SELECT p.name,p.label,p.kind,COALESCE(NULLIF(b.email,''),b.label),p.account_id=$1,p.disabled OR b.disabled,
			  COALESCE(d.address,p.name)
			FROM (
				SELECT name,name AS label,'live' AS kind,account_id,disabled FROM relay_tunnels
				WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())
				UNION ALL
				SELECT name,label,'static',account_id,disabled FROM relay_hosted_sites
			) p JOIN relay_accounts b ON b.id=p.account_id
			LEFT JOIN relay_public_addresses d ON d.kind=p.kind AND d.publication=p.name
			ORDER BY (p.account_id=$1) DESC, b.label, p.kind, p.name`, account)
		if a.failure(w, err) {
			return
		}
		defer rows.Close()
		publications := make([]AdminPublication, 0)
		for rows.Next() {
			var site AdminPublication
			var address string
			if a.failure(w, rows.Scan(&site.Name, &site.Label, &site.Kind, &site.Owner, &site.Own, &site.Disabled, &address)) {
				return
			}
			site.URL = a.PublicURL(address)
			site.Active = !site.Disabled && (site.Kind == StaticAddress || a.Active(site.Name))
			publications = append(publications, site)
		}
		if !a.failure(w, rows.Err()) {
			reply(w, 200, publications)
		}
		return
	}
	parts := strings.Split(strings.TrimPrefix(path, adminPublicationsPath+"/"), "/")
	if len(parts) < 2 || (parts[0] != LiveAddress && parts[0] != StaticAddress) || !protocol.IsLabel(parts[1]) {
		fail(w, 404, "not_found")
		return
	}
	kind, name := parts[0], parts[1]
	var err error
	switch {
	case len(parts) == 2 && r.Method == http.MethodDelete:
		if kind == LiveAddress {
			err = a.Store.Revoke(ctx, 0, name)
		} else if a.Hosting == nil {
			err = ErrMissing
		} else {
			var owner int64
			err = a.Store.pool.QueryRow(ctx, "SELECT account_id FROM relay_hosted_sites WHERE name=$1", name).Scan(&owner)
			if errors.Is(err, pgx.ErrNoRows) {
				err = ErrMissing
			}
			if err == nil {
				err = a.Hosting.remove(ctx, owner, name)
			}
		}
	case len(parts) == 3 && r.Method == http.MethodPost && (parts[2] == "disable" || parts[2] == "enable"):
		disable := parts[2] == "disable"
		query := "UPDATE relay_hosted_sites SET disabled=$2 WHERE name=$1"
		if kind == LiveAddress {
			query = "UPDATE relay_tunnels SET disabled=$2 WHERE name=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())"
		}
		tag, execErr := a.Store.pool.Exec(ctx, query, name, disable)
		err = execErr
		if err == nil && tag.RowsAffected() != 1 {
			err = ErrMissing
		}
	default:
		fail(w, 404, "not_found")
		return
	}
	if a.failure(w, err) {
		return
	}
	if kind == LiveAddress && (r.Method == http.MethodDelete || parts[2] == "disable") {
		a.Disconnect(name)
	}
	w.WriteHeader(http.StatusNoContent)
}
