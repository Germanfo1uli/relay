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
