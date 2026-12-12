// Package controlplane implements the opt-in PostgreSQL-backed Relay pilot.
package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay.local/relay/packages/protocol"
)

//go:embed schema.sql
var schema string

var (
	ErrDenied       = errors.New("authorization required")
	ErrQuota        = errors.New("tunnel quota reached")
	ErrMissing      = errors.New("tunnel not found")
	ErrSingleTenant = errors.New("this deployment allows only one tenant")
)

type Store struct {
	pool  *pgxpool.Pool
	clock func() time.Time
}

func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock().UTC()
	}
	return time.Now().UTC()
}

// SetClock overrides the wall clock used for email code TTL and cooldown checks in tests.
func (s *Store) SetClock(fn func() time.Time) {
	s.clock = fn
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	config.MaxConns = 12
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("database initialization failed")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("database unavailable")
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close()                         { s.pool.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) Migrate(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(50270301)"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, schema); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) CheckSingleTenant(ctx context.Context) error {
	var count int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM relay_accounts").Scan(&count); err != nil {
		return err
	}
	if count > 1 {
		return ErrSingleTenant
	}
	return nil
}

// Invite creates a short-lived one-use device enrollment code. Account creation
// is an operator-only operation and is serialized with the single-tenant check.
func (s *Store) Invite(ctx context.Context, account string, singleTenant bool) (string, error) {
	if !protocol.IsLabel(account) {
		return "", errors.New("account must be a DNS label")
	}
	token, _, err := protocol.NewToken()
	if err != nil {
		return "", err
	}
	digest := protocol.TokenDigest(token)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(50270302)"); err != nil {
		return "", err
	}
	var id int64
	var disabled, hasPassword bool
	err = tx.QueryRow(ctx, "SELECT id, disabled, password_hash IS NOT NULL FROM relay_accounts WHERE label=$1", account).Scan(&id, &disabled, &hasPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		if singleTenant {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts)").Scan(&exists); err != nil {
				return "", err
			}
			if exists {
				return "", ErrSingleTenant
			}
		}
		role := RoleUser
		if singleTenant {
			role = RoleAdmin
		}
		err = tx.QueryRow(ctx, "INSERT INTO relay_accounts(label, role) VALUES($1,$2) RETURNING id", account, role).Scan(&id)
	}
	if err != nil {
		return "", err
	}
	if disabled || hasPassword {
		return "", ErrDenied
	}
	if _, err := tx.Exec(ctx, "DELETE FROM relay_invitations WHERE expires_at <= now()"); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO relay_invitations VALUES($1,$2,now()+interval '20 minutes')", digest[:], id); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) Enroll(ctx context.Context, invitation string) (string, error) {
	token, _, err := protocol.NewToken()
	if err != nil {
		return "", err
	}
	inviteDigest, digest := protocol.TokenDigest(invitation), protocol.TokenDigest(token)
	var id int64
	err = s.pool.QueryRow(ctx, `
		WITH invite AS (
		    DELETE FROM relay_invitations i USING relay_accounts a
		    WHERE i.digest=$1 AND i.expires_at>now() AND a.id=i.account_id AND NOT a.disabled AND a.password_hash IS NULL
		    RETURNING i.account_id
		)
		INSERT INTO relay_sessions
		SELECT $2, account_id, now()+interval '30 days' FROM invite
		RETURNING account_id`, inviteDigest[:], digest[:]).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrDenied
	}
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) Authenticate(ctx context.Context, token string) (int64, error) {
	var id int64
	digest := protocol.TokenDigest(token)
	err := s.pool.QueryRow(ctx, `SELECT a.id FROM relay_sessions s JOIN relay_accounts a ON s.account_id=a.id
		WHERE s.digest=$1 AND s.expires_at>now() AND NOT a.disabled`, digest[:]).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrDenied
	}
	return id, err
}

func (s *Store) EndSession(ctx context.Context, token string) error {
	digest := protocol.TokenDigest(token)
	_, err := s.pool.Exec(ctx, "DELETE FROM relay_sessions WHERE digest=$1", digest[:])
	return err
}

func (s *Store) EndAccountSessions(ctx context.Context, account string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM relay_sessions s USING relay_accounts a
		WHERE s.account_id=a.id AND (a.email=lower($1) OR a.label=$1)`, strings.TrimSpace(account))
	return err
}

type Tunnel struct {
	Name      string     `json:"name"`
	URL       string     `json:"url"`
	Mode      string     `json:"mode"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Active    bool       `json:"active"`
	Published bool       `json:"published"`
	Disabled  bool       `json:"disabled"`
}

type Credential struct {
	Digest         [sha256.Size]byte
	PasswordDigest []byte
}

type Allocation struct {
	Tunnel
	Token    string `json:"token"`
	Password string `json:"password,omitempty"`
}

func (s *Store) Allocate(ctx context.Context, account int64, prefix, mode string, ttl time.Duration, address string) (Allocation, error) {
	token, _, err := protocol.NewToken()
	if err != nil {
		return Allocation{}, err
	}
	digest := protocol.TokenDigest(token)
	var password string
	var passwordDigest []byte
	var expires *time.Time
	switch mode {
	case "password":
		password, _, err = protocol.NewToken()
		if err != nil {
			return Allocation{}, err
		}
		value := protocol.TokenDigest(password)
		passwordDigest = value[:]
	case "temporary":
		exp := time.Now().UTC().Add(ttl)
		expires = &exp
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Allocation{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return Allocation{}, err
	}
	var role string
	if err := tx.QueryRow(ctx, "SELECT role FROM relay_accounts WHERE id=$1 AND NOT disabled FOR UPDATE", account).Scan(&role); err != nil {
		return Allocation{}, err
	}
	if role == RoleUser {
		var saved int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM relay_tunnels WHERE account_id=$1
			AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())`, account).Scan(&saved); err != nil {
			return Allocation{}, err
		}
		if saved >= 16 {
			return Allocation{}, ErrQuota
		}
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return Allocation{}, err
	}
	name := strings.TrimRight(prefix, "-") + "-" + hex.EncodeToString(suffix[:])
	var collision bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_public_addresses WHERE address=$1)", name).Scan(&collision); err != nil {
		return Allocation{}, err
	}
	if collision {
		return Allocation{}, ErrAddressTaken
	}
	if _, err := tx.Exec(ctx, "INSERT INTO relay_tunnels(name,account_id,digest,password_digest,expires_at) VALUES($1,$2,$3,$4,$5)",
		name, account, digest[:], passwordDigest, expires); err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23505" {
			return Allocation{}, errors.New("name allocation conflict")
		}
		return Allocation{}, err
	}
	if address != "" {
		if err := reserveAddress(ctx, tx, LiveAddress, name, address); err != nil {
			return Allocation{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Allocation{}, err
	}
	return Allocation{Tunnel: Tunnel{Name: name, Mode: mode, ExpiresAt: expires}, Token: token, Password: password}, nil
}

func (s *Store) Tunnels(ctx context.Context, account int64) ([]Tunnel, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, expires_at, CASE WHEN password_digest IS NOT NULL THEN 'password'
			WHEN expires_at IS NOT NULL THEN 'temporary' ELSE 'public' END, published, disabled
			FROM relay_tunnels WHERE account_id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())
			ORDER BY created_at DESC`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Tunnel, 0)
	for rows.Next() {
		var row Tunnel
		if err := rows.Scan(&row.Name, &row.ExpiresAt, &row.Mode, &row.Published, &row.Disabled); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func (s *Store) Credential(ctx context.Context, name string) (Credential, error) {
	var result Credential
	var digest []byte
	err := s.pool.QueryRow(ctx, `SELECT t.digest,t.password_digest FROM relay_tunnels t
		JOIN relay_accounts a ON t.account_id=a.id
		WHERE t.name=$1 AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>now())
		AND NOT a.disabled AND NOT t.disabled`, name).Scan(&digest, &result.PasswordDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrMissing
	}
	if err != nil {
		return Credential{}, err
	}
	copy(result.Digest[:], digest)
	return result, nil
}

// Revoke leaves a tombstone so a retired address can never be assigned to
// somebody else. The operator path uses the same revocation as an owner.
func (s *Store) Revoke(ctx context.Context, account int64, name string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE relay_tunnels SET revoked_at=now()
		WHERE name=$1 AND ($2::bigint=0 OR account_id=$2) AND revoked_at IS NULL`, name, account)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrMissing
	}
	if err := releaseAddress(ctx, tx, LiveAddress, name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) InvalidTunnels(ctx context.Context, names []string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name FROM unnest($1::text[]) AS names(name) WHERE NOT EXISTS (
		SELECT 1 FROM relay_tunnels t JOIN relay_accounts a ON a.id=t.account_id
		WHERE t.name=names.name AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>now())
		AND NOT a.disabled AND NOT t.disabled)`, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) MarkPublished(ctx context.Context, name string) error {
	_, err := s.pool.Exec(ctx, "UPDATE relay_tunnels SET published=true WHERE name=$1 AND NOT published", name)
	return err
}
