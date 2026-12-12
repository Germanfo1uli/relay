CREATE TABLE IF NOT EXISTS relay_accounts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    label text UNIQUE NOT NULL,
    disabled boolean NOT NULL DEFAULT false
);

CREATE TABLE IF NOT EXISTS relay_invitations (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    account_id bigint NOT NULL REFERENCES relay_accounts(id),
    expires_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS relay_sessions (
    digest bytea PRIMARY KEY CHECK (octet_length(digest) = 32),
    account_id bigint NOT NULL REFERENCES relay_accounts(id),
    expires_at timestamptz NOT NULL
);

CREATE TABLE IF NOT EXISTS relay_tunnels (
    name text PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES relay_accounts(id),
    digest bytea NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    password_digest bytea CHECK (octet_length(password_digest) = 32),
    expires_at timestamptz,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK (password_digest IS NULL OR expires_at IS NULL)
);

CREATE INDEX IF NOT EXISTS relay_tunnels_account_idx ON relay_tunnels (account_id);

CREATE TABLE IF NOT EXISTS relay_static_versions (
    account_slug TEXT NOT NULL,
    site TEXT NOT NULL,
    version TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_slug, site, version)
);

CREATE TABLE IF NOT EXISTS relay_static_sites (
    account_slug TEXT NOT NULL,
    site TEXT NOT NULL,
    version TEXT NOT NULL,
    spa BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (account_slug, site),
    FOREIGN KEY (account_slug, site, version)
        REFERENCES relay_static_versions (account_slug, site, version)
);

CREATE TABLE IF NOT EXISTS relay_hosted_sites (
    name text PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES relay_accounts(id),
    label text NOT NULL,
    active_version text NOT NULL CHECK (active_version ~ '^[0-9a-f]{64}$'),
    spa boolean NOT NULL DEFAULT false
);

CREATE INDEX IF NOT EXISTS relay_hosted_sites_account ON relay_hosted_sites(account_id);

CREATE TABLE IF NOT EXISTS relay_hosted_versions (
    site text NOT NULL REFERENCES relay_hosted_sites(name) ON DELETE CASCADE,
    version text NOT NULL CHECK (version ~ '^[0-9a-f]{64}$'),
    spa boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (site, version)
);

ALTER TABLE relay_hosted_sites ADD COLUMN IF NOT EXISTS disabled boolean NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS relay_public_addresses (
    address text PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('live','static')),
    publication text,
    reserved_until timestamptz,
    CHECK ((publication IS NULL) <> (reserved_until IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS relay_public_addresses_publication
    ON relay_public_addresses(kind, publication) WHERE publication IS NOT NULL;

ALTER TABLE relay_accounts ADD COLUMN IF NOT EXISTS role text CHECK (role IN ('user','admin'));
UPDATE relay_accounts SET role=CASE WHEN (SELECT count(*) FROM relay_accounts)=1 THEN 'admin' ELSE 'user' END
    WHERE role IS NULL;
ALTER TABLE relay_accounts ALTER COLUMN role SET DEFAULT 'user';
ALTER TABLE relay_accounts ALTER COLUMN role SET NOT NULL;
ALTER TABLE relay_accounts ADD COLUMN IF NOT EXISTS password_hash bytea CHECK (octet_length(password_hash)=48);

ALTER TABLE relay_tunnels ADD COLUMN IF NOT EXISTS published boolean NOT NULL DEFAULT false;
ALTER TABLE relay_tunnels ADD COLUMN IF NOT EXISTS disabled boolean NOT NULL DEFAULT false;

ALTER TABLE relay_accounts ADD COLUMN IF NOT EXISTS email text;
ALTER TABLE relay_accounts ADD COLUMN IF NOT EXISTS email_verified boolean NOT NULL DEFAULT false;
ALTER TABLE relay_accounts ADD COLUMN IF NOT EXISTS email_verified_at timestamptz;
ALTER TABLE relay_accounts DROP CONSTRAINT IF EXISTS relay_accounts_label_key;
CREATE UNIQUE INDEX IF NOT EXISTS relay_accounts_email_uidx
    ON relay_accounts (email) WHERE email IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS relay_accounts_legacy_label_uidx
    ON relay_accounts (label) WHERE email IS NULL;

CREATE TABLE IF NOT EXISTS relay_email_codes (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES relay_accounts(id) ON DELETE CASCADE,
    email text NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('register_verify','login_verify','password_reset')),
    code_hash bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    challenge_token_hash bytea CHECK (challenge_token_hash IS NULL OR octet_length(challenge_token_hash) = 32),
    attempts integer NOT NULL DEFAULT 0,
    max_attempts integer NOT NULL DEFAULT 5 CHECK (max_attempts > 0),
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS relay_email_codes_lookup_idx
    ON relay_email_codes (email, purpose, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS relay_email_codes_challenge_uidx
    ON relay_email_codes (challenge_token_hash) WHERE challenge_token_hash IS NOT NULL;
