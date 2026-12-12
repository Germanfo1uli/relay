package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
	"relay.local/relay/packages/protocol"
)

const (
	RoleUser  = "user"
	RoleAdmin = "admin"

	PurposeRegisterVerify = "register_verify"
	PurposeLoginVerify    = "login_verify"
	PurposePasswordReset  = "password_reset"

	CodeTTL         = 15 * time.Minute
	CodeCooldown    = 60 * time.Second
	CodeMaxAttempts = 5
)

var (
	ErrSuspended            = errors.New("publication disabled")
	ErrEmailTaken           = errors.New("email already in use")
	ErrCredentials          = errors.New("invalid credentials")
	ErrEmailNotVerified     = errors.New("email not verified")
	ErrInvalidCode          = errors.New("invalid verification code")
	ErrCodeExpired          = errors.New("verification code expired")
	ErrCodeAttemptsExceeded = errors.New("verification code attempts exceeded")
	ErrCooldown             = errors.New("verification code resend cooldown")
	ErrMailUnavailable      = errors.New("mail delivery unavailable")
)

type CooldownError struct {
	RetryAfter int
}

func (e *CooldownError) Error() string {
	return fmt.Sprintf("wait %d seconds before requesting another code", e.RetryAfter)
}

func (e *CooldownError) Is(target error) bool {
	return target == ErrCooldown
}

type Profile struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	MaxLive  *int   `json:"maxLive"`
}

type IssuedCode struct {
	ID             int64
	AccountID      int64
	Email          string
	Purpose        string
	Code           string
	ChallengeToken string
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func validEmail(email string) bool {
	if len(email) < 5 || len(email) > 254 {
		return false
	}
	for _, r := range email {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Name != "" || parsed.Address != email {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || strings.Contains(domain, "@") || len(local) == 0 || len(local) > 64 {
		return false
	}
	return protocol.IsDomain(domain)
}

// ValidEmail reports whether the normalized email address has a valid format.
func ValidEmail(email string) bool {
	return validEmail(normalizeEmail(email))
}

func normalizeUsername(username string) string {
	return strings.TrimSpace(username)
}

func validUsername(username string) bool {
	n := utf8.RuneCountInString(username)
	if n < 3 || n > 32 {
		return false
	}
	for _, r := range username {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

func codeDigest(code string) [sha256.Size]byte {
	return sha256.Sum256([]byte(code))
}

func generateCode() (string, [sha256.Size]byte, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", [sha256.Size]byte{}, err
	}
	code := fmt.Sprintf("%06d", n.Int64())
	return code, codeDigest(code), nil
}

func passwordKey(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

func hashPassword(password string) ([]byte, error) {
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}
	return append(salt[:], passwordKey(password, salt[:])...), nil
}

func defaultUsernameFromEmail(email string) string {
	local, _, _ := strings.Cut(normalizeEmail(email), "@")
	local = strings.TrimSpace(local)
	if len(local) > 32 {
		local = local[:32]
	}
	if validUsername(local) {
		return local
	}
	return "user"
}

func (s *Store) issueEmailCodeTx(ctx context.Context, tx pgx.Tx, accountID int64, email, purpose string, withChallenge bool) (IssuedCode, error) {
	now := s.now()
	var lastCreated time.Time
	err := tx.QueryRow(ctx, `SELECT created_at FROM relay_email_codes
		WHERE email=$1 AND purpose=$2 ORDER BY created_at DESC LIMIT 1`, email, purpose).Scan(&lastCreated)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return IssuedCode{}, err
	}
	if err == nil {
		elapsed := now.Sub(lastCreated)
		if elapsed < CodeCooldown {
			retryAfter := int(math.Ceil((CodeCooldown - elapsed).Seconds()))
			if retryAfter < 1 {
				retryAfter = 1
			}
			return IssuedCode{}, &CooldownError{RetryAfter: retryAfter}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE relay_email_codes SET consumed_at=$1
		WHERE account_id=$2 AND purpose=$3 AND consumed_at IS NULL`, now, accountID, purpose); err != nil {
		return IssuedCode{}, err
	}
	code, digest, err := generateCode()
	if err != nil {
		return IssuedCode{}, err
	}
	var challengeToken string
	var challengeHash []byte
	if withChallenge {
		challengeToken, _, err = protocol.NewToken()
		if err != nil {
			return IssuedCode{}, err
		}
		h := protocol.TokenDigest(challengeToken)
		challengeHash = h[:]
	}
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO relay_email_codes
		(account_id, email, purpose, code_hash, challenge_token_hash, attempts, max_attempts, expires_at, created_at)
		VALUES($1, $2, $3, $4, $5, 0, $6, $7, $8) RETURNING id`,
		accountID, email, purpose, digest[:], challengeHash, CodeMaxAttempts, now.Add(CodeTTL), now).Scan(&id)
	if err != nil {
		return IssuedCode{}, err
	}
	return IssuedCode{
		ID:             id,
		AccountID:      accountID,
		Email:          email,
		Purpose:        purpose,
		Code:           code,
		ChallengeToken: challengeToken,
	}, nil
}

// DeleteEmailCode removes a newly issued code when email delivery fails,
// so transient mail errors do not impose a 60-second cooldown.
func (s *Store) DeleteEmailCode(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM relay_email_codes WHERE id=$1", id)
	return err
}

// CreateAccount lets an operator provision a verified account (admin or user)
// or attach email + password credentials to an existing invitation-only account
// identified by username (label), preserving its ID, sites, and addresses.
func (s *Store) CreateAccount(ctx context.Context, email, username, password, role string, singleTenant bool) error {
	email = normalizeEmail(email)
	if username == "" {
		username = defaultUsernameFromEmail(email)
	} else {
		username = normalizeUsername(username)
	}
	if !validEmail(email) || !validUsername(username) || len(password) < 12 || len(password) > 256 ||
		(role != RoleUser && role != RoleAdmin) {
		return ErrCredentials
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return err
	}
	var emailExists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts WHERE email=$1)", email).Scan(&emailExists); err != nil {
		return err
	}
	if emailExists {
		return ErrEmailTaken
	}

	// Check whether an existing legacy invitation-only account matches this username.
	var legacyID int64
	err = tx.QueryRow(ctx, `SELECT id FROM relay_accounts
		WHERE label=$1 AND email IS NULL AND password_hash IS NULL AND NOT disabled`, username).Scan(&legacyID)
	if err == nil {
		if singleTenant {
			var other bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts WHERE id<>$1)", legacyID).Scan(&other); err != nil {
				return err
			}
			if other {
				return ErrSingleTenant
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE relay_accounts
			SET email=$1, role=$2, password_hash=$3, email_verified=true, email_verified_at=$4
			WHERE id=$5`, email, role, hash, now, legacyID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM relay_invitations WHERE account_id=$1", legacyID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if singleTenant {
		var other bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts)").Scan(&other); err != nil {
			return err
		}
		if other {
			return ErrSingleTenant
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO relay_accounts(label, email, role, password_hash, email_verified, email_verified_at)
		VALUES($1, $2, $3, $4, true, $5)`, username, email, role, hash, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Register creates an unverified user account (or refreshes an existing unverified account)
// and issues a 6-digit register_verify code without creating a session.
func (s *Store) Register(ctx context.Context, email, username, password string, singleTenant bool) (IssuedCode, error) {
	email = normalizeEmail(email)
	username = normalizeUsername(username)
	if !validEmail(email) || !validUsername(username) || len(password) < 12 || len(password) > 256 {
		return IssuedCode{}, ErrCredentials
	}
	hash, err := hashPassword(password)
	if err != nil {
		return IssuedCode{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedCode{}, err
	}
	defer tx.Rollback(ctx)
	if err := lockAddresses(ctx, tx); err != nil {
		return IssuedCode{}, err
	}
	var accountID int64
	var verified, disabled bool
	err = tx.QueryRow(ctx, "SELECT id, email_verified, disabled FROM relay_accounts WHERE email=$1", email).Scan(&accountID, &verified, &disabled)
	switch {
	case err == nil:
		if verified || disabled {
			return IssuedCode{}, ErrEmailTaken
		}
		issued, err := s.issueEmailCodeTx(ctx, tx, accountID, email, PurposeRegisterVerify, false)
		if err != nil {
			return IssuedCode{}, err
		}
		if _, err := tx.Exec(ctx, "UPDATE relay_accounts SET label=$1, password_hash=$2 WHERE id=$3", username, hash, accountID); err != nil {
			return IssuedCode{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return IssuedCode{}, err
		}
		return issued, nil
	case errors.Is(err, pgx.ErrNoRows):
		if singleTenant {
			var other bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM relay_accounts)").Scan(&other); err != nil {
				return IssuedCode{}, err
			}
			if other {
				return IssuedCode{}, ErrSingleTenant
			}
		}
		if err := tx.QueryRow(ctx, `INSERT INTO relay_accounts(label, email, role, password_hash, email_verified)
			VALUES($1, $2, $3, $4, false) RETURNING id`, username, email, RoleUser, hash).Scan(&accountID); err != nil {
			return IssuedCode{}, err
		}
		issued, err := s.issueEmailCodeTx(ctx, tx, accountID, email, PurposeRegisterVerify, false)
		if err != nil {
			return IssuedCode{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return IssuedCode{}, err
		}
		return issued, nil
	default:
		return IssuedCode{}, err
	}
}

// ResendRegisterCode issues a fresh register_verify code for an existing unverified account.
// If the account does not exist or is already verified, it returns sent=false without error.
func (s *Store) ResendRegisterCode(ctx context.Context, email string) (IssuedCode, bool, error) {
	email = normalizeEmail(email)
	if !validEmail(email) {
		return IssuedCode{}, false, ErrCredentials
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedCode{}, false, err
	}
	defer tx.Rollback(ctx)
	var accountID int64
	err = tx.QueryRow(ctx, `SELECT id FROM relay_accounts
		WHERE email=$1 AND NOT disabled AND NOT email_verified FOR UPDATE`, email).Scan(&accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return IssuedCode{}, false, nil
	}
	if err != nil {
		return IssuedCode{}, false, err
	}
	issued, err := s.issueEmailCodeTx(ctx, tx, accountID, email, PurposeRegisterVerify, false)
	if err != nil {
		return IssuedCode{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedCode{}, false, err
	}
	return issued, true, nil
}

func (s *Store) createSessionTx(ctx context.Context, tx pgx.Tx, accountID int64) (string, error) {
	token, _, err := protocol.NewToken()
	if err != nil {
		return "", err
	}
	digest := protocol.TokenDigest(token)
	tag, err := tx.Exec(ctx, `INSERT INTO relay_sessions(digest, account_id, expires_at)
		SELECT $1, id, now()+interval '30 days' FROM relay_accounts WHERE id=$2 AND NOT disabled`, digest[:], accountID)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() != 1 {
		return "", ErrCredentials
	}
	return token, nil
}

// VerifyRegistration validates the 6-digit registration code, marks the account verified,
// consumes the code, and issues a new session token.
func (s *Store) VerifyRegistration(ctx context.Context, email, code string) (string, error) {
	email = normalizeEmail(email)
	code = strings.TrimSpace(code)
	if !validEmail(email) || !validCode(code) {
		return "", ErrInvalidCode
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	var codeID, accountID int64
	var storedHash []byte
	var attempts, maxAttempts int
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `SELECT c.id, c.account_id, c.code_hash, c.attempts, c.max_attempts, c.expires_at
		FROM relay_email_codes c JOIN relay_accounts a ON a.id=c.account_id
		WHERE c.email=$1 AND c.purpose=$2 AND c.consumed_at IS NULL AND NOT a.disabled
		ORDER BY c.created_at DESC LIMIT 1 FOR UPDATE OF c`, email, PurposeRegisterVerify).
		Scan(&codeID, &accountID, &storedHash, &attempts, &maxAttempts, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalidCode
	}
	if err != nil {
		return "", err
	}
	if now.After(expiresAt) {
		return "", ErrCodeExpired
	}
	if attempts >= maxAttempts {
		return "", ErrCodeAttemptsExceeded
	}
	candidate := codeDigest(code)
	if subtle.ConstantTimeCompare(candidate[:], storedHash) != 1 {
		nextAttempts := attempts + 1
		if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET attempts=$1 WHERE id=$2", nextAttempts, codeID); err != nil {
			return "", err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		if nextAttempts >= maxAttempts {
			return "", ErrCodeAttemptsExceeded
		}
		return "", ErrInvalidCode
	}
	if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET consumed_at=$1 WHERE id=$2", now, codeID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE relay_accounts
		SET email_verified=true, email_verified_at=COALESCE(email_verified_at, $1)
		WHERE id=$2 AND NOT disabled`, now, accountID); err != nil {
		return "", err
	}
	token, err := s.createSessionTx(ctx, tx, accountID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return token, nil
}

// StartLogin verifies email and password, ensures email is verified, and issues a
// 6-digit login_verify code bound to a temporary challenge token (no session yet).
func (s *Store) StartLogin(ctx context.Context, email, password string) (IssuedCode, error) {
	email = normalizeEmail(email)
	if !validEmail(email) || len(password) == 0 || len(password) > 256 {
		return IssuedCode{}, ErrCredentials
	}
	var accountID int64
	var stored []byte
	var verified bool
	err := s.pool.QueryRow(ctx, `SELECT id, password_hash, email_verified FROM relay_accounts
		WHERE email=$1 AND NOT disabled`, email).Scan(&accountID, &stored, &verified)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return IssuedCode{}, err
	}
	valid := len(stored) == 48
	if !valid {
		stored = make([]byte, 48)
	}
	if subtle.ConstantTimeCompare(passwordKey(password, stored[:16]), stored[16:]) != 1 || !valid {
		return IssuedCode{}, ErrCredentials
	}
	if !verified {
		return IssuedCode{}, ErrEmailNotVerified
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedCode{}, err
	}
	defer tx.Rollback(ctx)
	issued, err := s.issueEmailCodeTx(ctx, tx, accountID, email, PurposeLoginVerify, true)
	if err != nil {
		return IssuedCode{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedCode{}, err
	}
	return issued, nil
}

// VerifyLogin validates the challenge token and 6-digit login code, consumes the code,
// and issues a new session token.
func (s *Store) VerifyLogin(ctx context.Context, challengeToken, code string) (string, error) {
	challengeToken = strings.TrimSpace(challengeToken)
	code = strings.TrimSpace(code)
	if !protocol.IsToken(challengeToken) || !validCode(code) {
		return "", ErrInvalidCode
	}
	now := s.now()
	challengeDigest := protocol.TokenDigest(challengeToken)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)

	var codeID, accountID int64
	var storedHash []byte
	var attempts, maxAttempts int
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `SELECT c.id, c.account_id, c.code_hash, c.attempts, c.max_attempts, c.expires_at
		FROM relay_email_codes c JOIN relay_accounts a ON a.id=c.account_id
		WHERE c.challenge_token_hash=$1 AND c.purpose=$2 AND c.consumed_at IS NULL
		  AND NOT a.disabled AND a.email_verified
		FOR UPDATE OF c`, challengeDigest[:], PurposeLoginVerify).
		Scan(&codeID, &accountID, &storedHash, &attempts, &maxAttempts, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalidCode
	}
	if err != nil {
		return "", err
	}
	if now.After(expiresAt) {
		return "", ErrCodeExpired
	}
	if attempts >= maxAttempts {
		return "", ErrCodeAttemptsExceeded
	}
	candidate := codeDigest(code)
	if subtle.ConstantTimeCompare(candidate[:], storedHash) != 1 {
		nextAttempts := attempts + 1
		if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET attempts=$1 WHERE id=$2", nextAttempts, codeID); err != nil {
			return "", err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		if nextAttempts >= maxAttempts {
			return "", ErrCodeAttemptsExceeded
		}
		return "", ErrInvalidCode
	}
	if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET consumed_at=$1 WHERE id=$2", now, codeID); err != nil {
		return "", err
	}
	token, err := s.createSessionTx(ctx, tx, accountID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return token, nil
}

// RequestPasswordReset issues a password_reset code if an active account exists and is outside
// the 60-second cooldown. Otherwise it returns sent=false with nil error to prevent email enumeration.
func (s *Store) RequestPasswordReset(ctx context.Context, email string) (IssuedCode, bool, error) {
	email = normalizeEmail(email)
	if !validEmail(email) {
		return IssuedCode{}, false, ErrCredentials
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedCode{}, false, err
	}
	defer tx.Rollback(ctx)
	var accountID int64
	err = tx.QueryRow(ctx, `SELECT id FROM relay_accounts
		WHERE email=$1 AND NOT disabled FOR UPDATE`, email).Scan(&accountID)
	if errors.Is(err, pgx.ErrNoRows) {
		return IssuedCode{}, false, nil
	}
	if err != nil {
		return IssuedCode{}, false, err
	}
	issued, err := s.issueEmailCodeTx(ctx, tx, accountID, email, PurposePasswordReset, false)
	if errors.Is(err, ErrCooldown) {
		return IssuedCode{}, false, nil
	}
	if err != nil {
		return IssuedCode{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedCode{}, false, err
	}
	return issued, true, nil
}

// ConfirmPasswordReset verifies the password_reset code, updates password_hash,
// consumes the code, and revokes all active sessions for the account, returning
// the revoked session digests so active tunnels can be disconnected immediately.
func (s *Store) ConfirmPasswordReset(ctx context.Context, email, code, newPassword string) ([][sha256.Size]byte, error) {
	email = normalizeEmail(email)
	code = strings.TrimSpace(code)
	if !validEmail(email) || len(newPassword) < 12 || len(newPassword) > 256 {
		return nil, ErrCredentials
	}
	if !validCode(code) {
		return nil, ErrInvalidCode
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return nil, err
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var codeID, accountID int64
	var storedHash []byte
	var attempts, maxAttempts int
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `SELECT c.id, c.account_id, c.code_hash, c.attempts, c.max_attempts, c.expires_at
		FROM relay_email_codes c JOIN relay_accounts a ON a.id=c.account_id
		WHERE c.email=$1 AND c.purpose=$2 AND c.consumed_at IS NULL AND NOT a.disabled
		ORDER BY c.created_at DESC LIMIT 1 FOR UPDATE OF c`, email, PurposePasswordReset).
		Scan(&codeID, &accountID, &storedHash, &attempts, &maxAttempts, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvalidCode
	}
	if err != nil {
		return nil, err
	}
	if now.After(expiresAt) {
		return nil, ErrCodeExpired
	}
	if attempts >= maxAttempts {
		return nil, ErrCodeAttemptsExceeded
	}
	candidate := codeDigest(code)
	if subtle.ConstantTimeCompare(candidate[:], storedHash) != 1 {
		nextAttempts := attempts + 1
		if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET attempts=$1 WHERE id=$2", nextAttempts, codeID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		if nextAttempts >= maxAttempts {
			return nil, ErrCodeAttemptsExceeded
		}
		return nil, ErrInvalidCode
	}
	if _, err := tx.Exec(ctx, "UPDATE relay_email_codes SET consumed_at=$1 WHERE id=$2", now, codeID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "UPDATE relay_accounts SET password_hash=$1 WHERE id=$2 AND NOT disabled", hash, accountID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "DELETE FROM relay_sessions WHERE account_id=$1 RETURNING digest", accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var revoked [][sha256.Size]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if len(raw) == sha256.Size {
			var d [sha256.Size]byte
			copy(d[:], raw)
			revoked = append(revoked, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return revoked, nil
}

func (s *Store) Profile(ctx context.Context, account int64) (Profile, error) {
	var profile Profile
	err := s.pool.QueryRow(ctx, `SELECT label, COALESCE(email, ''), role
		FROM relay_accounts WHERE id=$1 AND NOT disabled`, account).Scan(&profile.Username, &profile.Email, &profile.Role)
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
