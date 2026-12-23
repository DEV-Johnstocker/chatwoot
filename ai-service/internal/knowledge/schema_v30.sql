-- Schema version 30: a sign-in of one's own for every person (additive).
-- pronto_users is one row per person with one role: team (runs the platform),
-- client_owner or client_staff (a client's business). pronto_user_accounts
-- says which businesses (Chatwoot accounts) a person belongs to.
-- No secret is stored as it was given. password_hash holds a password hash.
-- totp_secret holds sealed (encrypted) bytes, never the plain authenticator
-- secret, because it must be read back to check a code. Every token_hash and
-- code_hash holds the SHA-256 hash of a session token, an invite or reset
-- link token or a backup code; the 32-byte CHECKs refuse a plain value
-- stored by mistake.
-- Nothing cascades on delete: a person is disabled (disabled_at), not removed.
-- Code older than v30 never reads these tables, so rolling it back is safe.
-- Issue: DEV-Johnstocker/chatwoot#1.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS pronto_users (
    id                BIGSERIAL PRIMARY KEY,
    -- The same rule as team_members.email, so one person is one row.
    email             TEXT        NOT NULL
                      CHECK (email = lower(btrim(email)) AND email LIKE '%_@_%' AND length(email) <= 320),
    name              TEXT        NOT NULL DEFAULT '' CHECK (char_length(name) <= 100),
    role              TEXT        NOT NULL CHECK (role IN ('team', 'client_owner', 'client_staff')),
    -- '' means no password is set yet.
    password_hash     TEXT        NOT NULL DEFAULT '',
    totp_secret       BYTEA,
    totp_confirmed_at TIMESTAMPTZ,
    -- The time step of the last accepted code, so a code works only once.
    totp_last_step    BIGINT      NOT NULL DEFAULT 0,
    disabled_at       TIMESTAMPTZ,
    last_seen_at      TIMESTAMPTZ,
    created_by        TEXT        NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT pronto_users_email UNIQUE (email)
);

CREATE TABLE IF NOT EXISTS pronto_user_accounts (
    user_id    BIGINT NOT NULL,
    account_id BIGINT NOT NULL CHECK (account_id > 0),
    PRIMARY KEY (user_id, account_id),
    CONSTRAINT pronto_user_accounts_user FOREIGN KEY (user_id) REFERENCES pronto_users (id)
);
CREATE INDEX IF NOT EXISTS pronto_user_accounts_account ON pronto_user_accounts (account_id);

CREATE TABLE IF NOT EXISTS pronto_sessions (
    token_hash   BYTEA       PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id      BIGINT      NOT NULL,
    -- false until the second step (the authenticator or a backup code) passes.
    code_ok      BOOLEAN     NOT NULL DEFAULT false,
    code_tries   INT         NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    CONSTRAINT pronto_sessions_user FOREIGN KEY (user_id) REFERENCES pronto_users (id)
);
CREATE INDEX IF NOT EXISTS pronto_sessions_user_id ON pronto_sessions (user_id);

CREATE TABLE IF NOT EXISTS pronto_links (
    token_hash BYTEA       PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id    BIGINT      NOT NULL,
    kind       TEXT        NOT NULL CHECK (kind IN ('invite', 'reset')),
    created_by TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    CONSTRAINT pronto_links_user FOREIGN KEY (user_id) REFERENCES pronto_users (id)
);
CREATE INDEX IF NOT EXISTS pronto_links_user_id ON pronto_links (user_id);

CREATE TABLE IF NOT EXISTS pronto_backup_codes (
    user_id   BIGINT NOT NULL,
    code_hash BYTEA  NOT NULL CHECK (octet_length(code_hash) = 32),
    used_at   TIMESTAMPTZ,
    PRIMARY KEY (user_id, code_hash),
    CONSTRAINT pronto_backup_codes_user FOREIGN KEY (user_id) REFERENCES pronto_users (id)
);

-- Supabase's API roles never read sign-in data: only ai-service does (as
-- schema_v29 does).
ALTER TABLE pronto_users ENABLE ROW LEVEL SECURITY;
ALTER TABLE pronto_user_accounts ENABLE ROW LEVEL SECURITY;
ALTER TABLE pronto_sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE pronto_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE pronto_backup_codes ENABLE ROW LEVEL SECURITY;
DO $$
DECLARE
    r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON pronto_users, pronto_user_accounts, pronto_sessions, pronto_links, pronto_backup_codes FROM %I', r);
            EXECUTE format('REVOKE ALL ON SEQUENCE pronto_users_id_seq FROM %I', r);
        END IF;
    END LOOP;
END $$;
