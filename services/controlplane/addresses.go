package controlplane

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"relay.local/relay/packages/protocol"
)

var ErrAddressTaken = errors.New("publication address is already in use")

const (
	LiveAddress   = "live"
	StaticAddress = "static"
)

func ValidAddress(name string) bool {
	if !protocol.IsLabel(name) || len(name) < 3 || len(name) > 40 || strings.HasPrefix(name, StaticPrefix) {
		return false
	}
	switch name {
	case "www", "api", "admin", "relay", "relayhost", "status", "support", "mail", "cdn", "assets", "auth", "static", "localhost":
		return false
	}
	return true
}

// Mutations use a shared transaction lock with legacy live allocation. The
// primary key keeps the public namespace exclusive across both hosting modes.
func lockAddresses(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(50270302)")
	return err
}

const usedLegacyAddress = `EXISTS(SELECT 1 FROM relay_tunnels WHERE name=$1)`

func (s *Store) AddressAvailable(ctx context.Context, address string) (bool, error) {
	var free bool
	err := s.pool.QueryRow(ctx, `SELECT NOT (`+usedLegacyAddress+` OR EXISTS (
		SELECT 1 FROM relay_public_addresses WHERE address=$1 AND (publication IS NOT NULL OR reserved_until > now())
	))`, address).Scan(&free)
	return free, err
}

func reserveAddress(ctx context.Context, tx pgx.Tx, kind, publication, address string) error {
	var legacy bool
	if err := tx.QueryRow(ctx, "SELECT "+usedLegacyAddress, address).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		return ErrAddressTaken
	}
	if _, err := tx.Exec(ctx, `UPDATE relay_public_addresses SET publication=NULL,reserved_until=now()+interval '7 days'
		WHERE kind=$1 AND publication=$2 AND address<>$3`, kind, publication, address); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO relay_public_addresses(address,kind,publication) VALUES($1,$2,$3)
		ON CONFLICT (address) DO UPDATE SET kind=excluded.kind,publication=excluded.publication,reserved_until=NULL
		WHERE (relay_public_addresses.publication IS NULL AND relay_public_addresses.reserved_until<=now())
		   OR (relay_public_addresses.kind=excluded.kind AND relay_public_addresses.publication=excluded.publication)`,
		address, kind, publication)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrAddressTaken
	}
	return err
}

func releaseAddress(ctx context.Context, tx pgx.Tx, kind, publication string) error {
	_, err := tx.Exec(ctx, `UPDATE relay_public_addresses SET publication=NULL,reserved_until=now()+interval '7 days'
		WHERE kind=$1 AND publication=$2`, kind, publication)
	return err
}

func (s *Store) AddressFor(ctx context.Context, kind, publication string) (string, error) {
	var address string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE((SELECT address FROM relay_public_addresses WHERE kind=$1 AND publication=$2),$2)`,
		kind, publication).Scan(&address)
	return address, err
}

func (s *Store) ResolveAddress(ctx context.Context, address string) (kind, publication string, err error) {
	err = s.pool.QueryRow(ctx, `SELECT kind,publication FROM relay_public_addresses WHERE address=$1 AND publication IS NOT NULL`,
		address).Scan(&kind, &publication)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrMissing
	}
	return
}

func (s *Store) ChangeAddress(ctx context.Context, account int64, kind, name, address string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return err
	}
	var owned bool
	switch kind {
	case LiveAddress:
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM relay_tunnels WHERE account_id=$1 AND name=$2
			AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now()))`, account, name).Scan(&owned)
	case StaticAddress:
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM relay_hosted_sites WHERE account_id=$1 AND name=$2 AND NOT disabled)`,
			account, name).Scan(&owned)
	default:
		return ErrMissing
	}
	if err != nil {
		return err
	}
	if !owned {
		return ErrMissing
	}
	if err := reserveAddress(ctx, tx, kind, name, address); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
