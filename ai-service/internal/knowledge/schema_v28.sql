-- Schema version 28: plots and prices for real-estate businesses (additive).
-- Each business (Chatwoot account) has projects; each project has plots with
-- a size, a confirmed price and a status. Staff change a status at once; a
-- price changes only through a proposal that a second person confirms
-- (internal/plots enforces who). Every status and price change is kept in
-- plot_events, and conversation_plots records which plots and prices a chat
-- was quoted. Prices are whole baht (BIGINT), never floating point. Every row
-- carries the account id, and every query in internal/plots filters by it.
-- Nothing cascades on delete: a plot with history, proposals or quotes cannot
-- be deleted, so the record of who changed what is never lost with it. A
-- plot that is gone is marked not_for_sale instead.
-- Code older than v28 never reads these tables, so rolling it back is safe.
-- Design: "Pronto Inbox + Plots & Prices", stage 1 (owner approved 2026-12-10).
-- Issue: DEV-Johnstocker/chatwoot#1.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS plot_projects (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    name        TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    location    TEXT        NOT NULL DEFAULT '' CHECK (char_length(location) <= 500),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT plot_projects_name UNIQUE (account_id, name),
    -- Lets plots point at (account_id, id), so a plot can never sit in
    -- another business's project.
    CONSTRAINT plot_projects_account_id UNIQUE (account_id, id)
);

CREATE TABLE IF NOT EXISTS plots (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT       NOT NULL CHECK (account_id > 0),
    project_id  BIGINT       NOT NULL,
    number      TEXT         NOT NULL CHECK (char_length(number) BETWEEN 1 AND 50),
    phase       TEXT         NOT NULL DEFAULT '' CHECK (char_length(phase) <= 50),
    size_sq_wah NUMERIC(9,2) NOT NULL CHECK (size_sq_wah > 0),
    price_baht  BIGINT       NOT NULL CHECK (price_baht >= 0),
    status      TEXT         NOT NULL DEFAULT 'available'
                CHECK (status IN ('available', 'reserved', 'sold', 'not_for_sale')),
    version     INT          NOT NULL DEFAULT 1,
    updated_by  TEXT         NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT now(),
    CONSTRAINT plots_number UNIQUE (project_id, number),
    CONSTRAINT plots_account_id UNIQUE (account_id, id),
    CONSTRAINT plots_project FOREIGN KEY (account_id, project_id)
        REFERENCES plot_projects (account_id, id)
);

CREATE INDEX IF NOT EXISTS plots_project ON plots (account_id, project_id, phase, number);

CREATE TABLE IF NOT EXISTS price_proposals (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    plot_id     BIGINT      NOT NULL,
    old_price   BIGINT      NOT NULL CHECK (old_price >= 0),
    new_price   BIGINT      NOT NULL CHECK (new_price >= 0),
    note        TEXT        NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    proposed_by TEXT        NOT NULL CHECK (char_length(proposed_by) BETWEEN 1 AND 320),
    proposed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    status      TEXT        NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'confirmed', 'rejected', 'stale')),
    decided_by  TEXT        NOT NULL DEFAULT '',
    decided_at  TIMESTAMPTZ,
    CONSTRAINT price_proposals_plot FOREIGN KEY (account_id, plot_id)
        REFERENCES plots (account_id, id)
);

-- At most one open proposal per plot: a second one would race the first.
CREATE UNIQUE INDEX IF NOT EXISTS price_proposals_one_open ON price_proposals (plot_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS price_proposals_account ON price_proposals (account_id, status, proposed_at DESC);
CREATE INDEX IF NOT EXISTS price_proposals_by_plot ON price_proposals (account_id, plot_id);

CREATE TABLE IF NOT EXISTS plot_events (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    plot_id     BIGINT      NOT NULL,
    kind        TEXT        NOT NULL CHECK (kind IN ('added', 'status', 'price')),
    old_value   TEXT        NOT NULL DEFAULT '',
    new_value   TEXT        NOT NULL DEFAULT '',
    actor       TEXT        NOT NULL DEFAULT '',
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT plot_events_plot FOREIGN KEY (account_id, plot_id)
        REFERENCES plots (account_id, id)
);

CREATE INDEX IF NOT EXISTS plot_events_plot ON plot_events (account_id, plot_id, at DESC, id DESC);

CREATE TABLE IF NOT EXISTS conversation_plots (
    account_id      BIGINT      NOT NULL CHECK (account_id > 0),
    conversation_id BIGINT      NOT NULL CHECK (conversation_id > 0),
    plot_id         BIGINT      NOT NULL,
    price_baht      BIGINT      NOT NULL CHECK (price_baht >= 0),
    quoted_by       TEXT        NOT NULL DEFAULT '',
    quoted_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, conversation_id, plot_id),
    CONSTRAINT conversation_plots_plot FOREIGN KEY (account_id, plot_id)
        REFERENCES plots (account_id, id)
);

CREATE INDEX IF NOT EXISTS conversation_plots_plot ON conversation_plots (account_id, plot_id);

-- Supabase's API roles never read business data: only ai-service does (as
-- schema_v23 and v27 do).
ALTER TABLE plot_projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE plots ENABLE ROW LEVEL SECURITY;
ALTER TABLE price_proposals ENABLE ROW LEVEL SECURITY;
ALTER TABLE plot_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE conversation_plots ENABLE ROW LEVEL SECURITY;
DO $$
DECLARE
    r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON plot_projects, plots, price_proposals, plot_events, conversation_plots FROM %I', r);
            EXECUTE format('REVOKE ALL ON SEQUENCE plot_projects_id_seq, plots_id_seq, price_proposals_id_seq, plot_events_id_seq FROM %I', r);
        END IF;
    END LOOP;
END $$;
