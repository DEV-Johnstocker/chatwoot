-- Schema v32: a message somebody sends from the Inbox goes out once.
-- key is a SHA-256 of the form it came from and what it says, so a second
-- click, Back or a reload finds the first one. It holds no text and no name,
-- and nothing can be read out of it: the form's random part is stored nowhere.
-- state is 'sending' until Chatwoot answers, then 'sent', or 'unsure' when no
-- answer came. A message Chatwoot refused has no row, so it can be sent again.
-- Rows go after 90 days (inbox.Postgres.BeginSend).
-- Code older than v32 never reads this table, so rolling it back is safe.
-- Issue: DEV-Johnstocker/chatwoot#1.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS pronto_inbox_sends (
    key        BYTEA       PRIMARY KEY CHECK (octet_length(key) = 32),
    state      TEXT        NOT NULL CHECK (state IN ('sending', 'sent', 'unsure')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS pronto_inbox_sends_created ON pronto_inbox_sends (created_at);

-- Supabase's API roles never read this: only ai-service does (as schema_v31
-- does).
ALTER TABLE pronto_inbox_sends ENABLE ROW LEVEL SECURITY;
DO $$
DECLARE
    r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON pronto_inbox_sends FROM %I', r);
        END IF;
    END LOOP;
END $$;
