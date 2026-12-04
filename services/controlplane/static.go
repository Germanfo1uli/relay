package controlplane

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"relay.local/relay/packages/protocol"
)

func (s *Store) ActivateStatic(ctx context.Context, account, site, digest string, upload, spa bool) error {
	decoded, err := hex.DecodeString(digest)
	if err != nil || len(decoded) != 32 || digest != strings.ToLower(digest) ||
		!protocol.IsLabel(account) || !protocol.IsLabel(site) {
		return errors.New("invalid site or version")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if upload {
		if _, err := tx.Exec(ctx, `INSERT INTO relay_static_versions (account_slug, site, version)
			VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, account, site, digest); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO relay_static_sites (account_slug, site, version, spa)
		SELECT account_slug,site,version,$4 FROM relay_static_versions
		WHERE account_slug=$1 AND site=$2 AND version=$3
		ON CONFLICT (account_slug,site) DO UPDATE SET version=excluded.version, spa=excluded.spa`, account, site, digest, spa)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMissing
	}
	return tx.Commit(ctx)
}

func (s *Store) StaticRelease(ctx context.Context, account, site string) (version string, spa bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT version,spa FROM relay_static_sites WHERE account_slug=$1 AND site=$2`,
		account, site).Scan(&version, &spa)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrMissing
	}
	return version, spa, err
}

func (s *Store) RemoveStatic(ctx context.Context, account, site string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM relay_static_sites WHERE account_slug=$1 AND site=$2", account, site)
	return err
}
