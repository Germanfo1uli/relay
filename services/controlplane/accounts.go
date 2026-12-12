package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
	"relay.local/relay/packages/protocol"
)

const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

var (
	ErrSuspended   = errors.New("publication disabled")
	ErrLoginTaken  = errors.New("login already in use")
	ErrCredentials = errors.New("invalid credentials")
)

type Profile struct {
	Login   string `json:"login"`
	Role    string `json:"role"`
	MaxLive *int   `json:"maxLive"`
}

func normalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

func validLogin(login string) bool {
	return len(login) >= 3 && len(login) <= 32 && protocol.IsLabel(login)
}

func passwordKey(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

// CreateAccount also lets an operator add credentials to an existing invited account.
// The account ID survives the transition, so its sites and addresses are preserved.
func (s *Store) CreateAccount(ctx context.Context, login, password, role string, operator, singleTenant bool) error {
	login = normalizeLogin(login)
	if !validLogin(login) || len(password) < 12 || len(password) > 256 ||
		(role != RoleUser && (role != RoleAdmin || !operator)) {
		return ErrCredentials
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	hash := append(salt[:], passwordKey(password, salt[:])...)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return err
	}
	if singleTenant {
		var other bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts WHERE label<>$1)", login).Scan(&other); err != nil {
			return err
		}
		if other {
			return ErrSingleTenant
		}
	}
	query := "INSERT INTO relay_accounts(label, role, password_hash) VALUES($1,$2,$3) ON CONFLICT(label) DO NOTHING"
	if operator {
		query = "INSERT INTO relay_accounts(label, role, password_hash) VALUES($1,$2,$3) ON CONFLICT(label) DO UPDATE SET role=excluded.role, password_hash=excluded.password_hash WHERE relay_accounts.password_hash IS NULL AND NOT relay_accounts.disabled"
	}
	tag, err := tx.Exec(ctx, query, login, role, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLoginTaken
	}
	if operator {
		if _, err := tx.Exec(ctx, `DELETE FROM relay_invitations WHERE account_id=(SELECT id FROM relay_accounts WHERE label=$1)`, login); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) Login(ctx context.Context, login, password string) (string, error) {
	login = normalizeLogin(login)
	if !validLogin(login) || len(password) == 0 || len(password) > 256 {
		return "", ErrCredentials
	}
	var id int64
	var stored []byte
	err := s.pool.QueryRow(ctx, `SELECT id,password_hash FROM relay_accounts WHERE label=$1 AND NOT disabled`, login).Scan(&id, &stored)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	valid := len(stored) == 48
	if !valid {
		stored = make([]byte, 48)
	}
	if subtle.ConstantTimeCompare(passwordKey(password, stored[:16]), stored[16:]) != 1 || !valid {
		return "", ErrCredentials
	}
	token, _, err := protocol.NewToken()
	if err != nil {
		return "", err
	}
	digest := protocol.TokenDigest(token)
	tag, err := s.pool.Exec(ctx, `INSERT INTO relay_sessions(digest,account_id,expires_at)
		SELECT $1,id,now()+interval '30 days' FROM relay_accounts WHERE id=$2 AND NOT disabled`, digest[:], id)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrCredentials
	}
	return token, err
}

func (s *Store) Profile(ctx context.Context, account int64) (Profile, error) {
	var profile Profile
	err := s.pool.QueryRow(ctx, `SELECT label,role FROM relay_accounts WHERE id=$1 AND NOT disabled`, account).Scan(&profile.Login, &profile.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrDenied
	}
	if profile.Role == RoleUser {
		one := 1
		profile.MaxLive = &one
	}
	return profile, err
}

func (s *Store) ActiveSessions(ctx context.Context, digests [][]byte) ([][]byte, error) {
	rows, err := s.pool.Query(ctx, `SELECT s.digest FROM relay_sessions s JOIN relay_accounts a ON a.id=s.account_id
		WHERE s.digest=ANY($1::bytea[]) AND s.expires_at>now() AND NOT a.disabled`, digests)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[[]byte])
}

// Attachment authenticates the device session against the requested site's
// owner. Invitation-only accounts can still use their original tunnel tokens.
func (s *Store) Attachment(ctx context.Context, name string, digest []byte) (id int64, limited, session bool, err error) {
	var allowed, disabled bool
	err = s.pool.QueryRow(ctx, `SELECT a.id,a.role='user',a.password_hash IS NOT NULL,t.disabled,
		CASE WHEN a.password_hash IS NULL THEN t.digest=$2 ELSE EXISTS(
		  SELECT 1 FROM relay_sessions s WHERE s.digest=$2 AND s.account_id=a.id AND s.expires_at>now()) END
		FROM relay_tunnels t JOIN relay_accounts a ON a.id=t.account_id
		WHERE t.name=$1 AND t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at>now()) AND NOT a.disabled`,
		name, digest).Scan(&id, &limited, &session, &disabled, &allowed)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !allowed) {
		err = ErrDenied
	} else if err == nil && disabled {
		err = ErrSuspended
	}
	return
}
