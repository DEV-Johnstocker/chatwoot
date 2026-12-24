-- Schema version 31: each person's own Chatwoot user (additive).
-- pronto_chatwoot_users links a person, or the one service user of a business,
-- to the Chatwoot user Pronto made for them. The address is random and stored
-- before Chatwoot is asked, so an attempt that was cut short finds the same
-- user again. chatwoot_user_id is NULL until Chatwoot has answered. No token
-- or password is stored. busy_until is a lease: one worker at a time talks to
-- Chatwoot about a user, and a worker that died gives way when it runs out.
-- lower_after is set before a service user is made an administrator and cleared
-- once it is an agent again: whatever still has it is lowered from that time on.
-- pronto_chatwoot_members says which businesses a person was added to in
-- Chatwoot. It is written before they are added, so that someone who loses
-- access in Pronto is always found and removed; remove_tries and remove_after
-- space out the tries when Chatwoot does not answer. removed_at is the first
-- removal that worked: it is done once more a few minutes later, because a call
-- that was given up can still add the person after it.
-- Code older than v31 never reads these tables, so rolling it back is safe.
-- Issue: DEV-Johnstocker/chatwoot#1.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS pronto_chatwoot_users (
    id                 BIGSERIAL PRIMARY KEY,
    user_id            BIGINT,
    service_account_id BIGINT CHECK (service_account_id > 0),
    -- .invalid is reserved (RFC 2606): no mail can ever reach it.
    address            TEXT        NOT NULL CHECK (address = lower(address) AND address LIKE '_%@inbox.invalid'),
    chatwoot_user_id   BIGINT CHECK (chatwoot_user_id > 0),
    busy_until         TIMESTAMPTZ,
    lower_after        TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT pronto_chatwoot_users_one_owner CHECK (num_nonnulls(user_id, service_account_id) = 1),
    CONSTRAINT pronto_chatwoot_users_lower CHECK (lower_after IS NULL OR service_account_id IS NOT NULL),
    CONSTRAINT pronto_chatwoot_users_person UNIQUE (user_id),
    CONSTRAINT pronto_chatwoot_users_service UNIQUE (service_account_id),
    CONSTRAINT pronto_chatwoot_users_address UNIQUE (address),
    -- Two people never share a Chatwoot user.
    CONSTRAINT pronto_chatwoot_users_chatwoot UNIQUE (chatwoot_user_id),
    CONSTRAINT pronto_chatwoot_users_user FOREIGN KEY (user_id) REFERENCES pronto_users (id)
);

CREATE TABLE IF NOT EXISTS pronto_chatwoot_members (
    user_id      BIGINT      NOT NULL,
    account_id   BIGINT      NOT NULL CHECK (account_id > 0),
    remove_tries INT         NOT NULL DEFAULT 0,
    remove_after TIMESTAMPTZ,
    removed_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, account_id),
    -- A membership always has the user to take out of the business.
    CONSTRAINT pronto_chatwoot_members_user FOREIGN KEY (user_id) REFERENCES pronto_chatwoot_users (user_id)
);

-- Supabase's API roles never read these: only ai-service does (as schema_v30
-- does).
ALTER TABLE pronto_chatwoot_users ENABLE ROW LEVEL SECURITY;
ALTER TABLE pronto_chatwoot_members ENABLE ROW LEVEL SECURITY;
DO $$
DECLARE
    r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON pronto_chatwoot_users, pronto_chatwoot_members FROM %I', r);
            EXECUTE format('REVOKE ALL ON SEQUENCE pronto_chatwoot_users_id_seq FROM %I', r);
        END IF;
    END LOOP;
END $$;
