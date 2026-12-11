-- Schema version 29: inventory and prices for any business that sells
-- one-of-a-kind units (additive).
-- The same rules as v28's plot tables (owner decision 2026-12-11: the feature
-- must serve every kind of business, not only land sellers). Each business
-- (Chatwoot account) has collections (a land project, a car branch, a condo
-- building); each collection has items with a code, an optional group (phase,
-- model, floor), an optional size in the collection's unit, a confirmed price,
-- a status and free-form details taken from the extra columns of the
-- business's file (facing, year, colour). The collection's kind and labels
-- name things on the page in the business's own words.
-- Staff change a status at once; a price changes only through a proposal that
-- a second person confirms (internal/inventory enforces who). Every status
-- and price change is kept in inventory_events, and conversation_items records
-- which items and prices a chat was quoted. Prices are whole baht (BIGINT).
-- Every row carries the account id, and every query in internal/inventory
-- filters by it. Nothing cascades on delete, so history is never lost.
-- New tables rather than renamed v28 columns: v28 code (part 1, on STAGING)
-- keeps working on its own tables if this version is rolled back. The v28
-- plot tables hold no business data (STAGING test data only, never on
-- PRODUCTION) and are dropped in a later version once nothing reads them.
-- Code older than v29 never reads these tables, so rolling it back is safe.
-- Issue: DEV-Johnstocker/chatwoot#1.
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS inventory_collections (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    name        TEXT        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 200),
    location    TEXT        NOT NULL DEFAULT '' CHECK (char_length(location) <= 500),
    kind        TEXT        NOT NULL DEFAULT 'other'
                CHECK (kind IN ('land', 'house', 'condo', 'car', 'equipment', 'space', 'other')),
    -- The business's own word for an item and a group; '' uses the kind's.
    item_label  TEXT        NOT NULL DEFAULT '' CHECK (char_length(item_label) <= 30),
    group_label TEXT        NOT NULL DEFAULT '' CHECK (char_length(group_label) <= 30),
    -- '' means items have no size.
    size_unit   TEXT        NOT NULL DEFAULT ''
                CHECK (size_unit IN ('', 'sq_wah', 'sqm', 'rai', 'km', 'hours')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT inventory_collections_name UNIQUE (account_id, name),
    -- Lets items point at (account_id, id), so an item can never sit in
    -- another business's collection.
    CONSTRAINT inventory_collections_account_id UNIQUE (account_id, id)
);

CREATE TABLE IF NOT EXISTS inventory_items (
    id            BIGSERIAL PRIMARY KEY,
    account_id    BIGINT        NOT NULL CHECK (account_id > 0),
    collection_id BIGINT        NOT NULL,
    code          TEXT          NOT NULL CHECK (char_length(code) BETWEEN 1 AND 50),
    group_name    TEXT          NOT NULL DEFAULT '' CHECK (char_length(group_name) <= 50),
    size          NUMERIC(12,2) CHECK (size IS NULL OR size > 0),
    price_baht    BIGINT        NOT NULL CHECK (price_baht >= 0),
    status        TEXT          NOT NULL DEFAULT 'available'
                  CHECK (status IN ('available', 'reserved', 'sold', 'not_for_sale')),
    -- [{"name": "Facing", "value": "North"}, ...] in the file's column order.
    details       JSONB         NOT NULL DEFAULT '[]'
                  CHECK (jsonb_typeof(details) = 'array' AND pg_column_size(details) <= 16384),
    version       INT           NOT NULL DEFAULT 1,
    updated_by    TEXT          NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ   NOT NULL DEFAULT now(),
    CONSTRAINT inventory_items_account_id UNIQUE (account_id, id),
    CONSTRAINT inventory_items_collection FOREIGN KEY (account_id, collection_id)
        REFERENCES inventory_collections (account_id, id)
);

-- One code per collection, ignoring case: "a-01" and "A-01" are one item.
CREATE UNIQUE INDEX IF NOT EXISTS inventory_items_code ON inventory_items (collection_id, lower(code));
CREATE INDEX IF NOT EXISTS inventory_items_list ON inventory_items (account_id, collection_id, group_name, code);

CREATE TABLE IF NOT EXISTS inventory_price_proposals (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    item_id     BIGINT      NOT NULL,
    old_price   BIGINT      NOT NULL CHECK (old_price >= 0),
    new_price   BIGINT      NOT NULL CHECK (new_price >= 0),
    note        TEXT        NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    proposed_by TEXT        NOT NULL CHECK (char_length(proposed_by) BETWEEN 1 AND 320),
    proposed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    status      TEXT        NOT NULL DEFAULT 'pending'
                CHECK (status IN ('pending', 'confirmed', 'rejected', 'stale')),
    decided_by  TEXT        NOT NULL DEFAULT '',
    decided_at  TIMESTAMPTZ,
    CONSTRAINT inventory_price_proposals_item FOREIGN KEY (account_id, item_id)
        REFERENCES inventory_items (account_id, id)
);

-- At most one open proposal per item: a second one would race the first.
CREATE UNIQUE INDEX IF NOT EXISTS inventory_price_proposals_one_open ON inventory_price_proposals (item_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS inventory_price_proposals_account ON inventory_price_proposals (account_id, status, proposed_at DESC);
CREATE INDEX IF NOT EXISTS inventory_price_proposals_by_item ON inventory_price_proposals (account_id, item_id);

CREATE TABLE IF NOT EXISTS inventory_events (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT      NOT NULL CHECK (account_id > 0),
    item_id     BIGINT      NOT NULL,
    kind        TEXT        NOT NULL CHECK (kind IN ('added', 'status', 'price')),
    old_value   TEXT        NOT NULL DEFAULT '',
    new_value   TEXT        NOT NULL DEFAULT '',
    actor       TEXT        NOT NULL DEFAULT '',
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT inventory_events_item FOREIGN KEY (account_id, item_id)
        REFERENCES inventory_items (account_id, id)
);

CREATE INDEX IF NOT EXISTS inventory_events_item ON inventory_events (account_id, item_id, at DESC, id DESC);

CREATE TABLE IF NOT EXISTS conversation_items (
    account_id      BIGINT      NOT NULL CHECK (account_id > 0),
    conversation_id BIGINT      NOT NULL CHECK (conversation_id > 0),
    item_id         BIGINT      NOT NULL,
    price_baht      BIGINT      NOT NULL CHECK (price_baht >= 0),
    quoted_by       TEXT        NOT NULL DEFAULT '',
    quoted_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, conversation_id, item_id),
    CONSTRAINT conversation_items_item FOREIGN KEY (account_id, item_id)
        REFERENCES inventory_items (account_id, id)
);

CREATE INDEX IF NOT EXISTS conversation_items_item ON conversation_items (account_id, item_id);

-- Supabase's API roles never read business data: only ai-service does (as
-- schema_v23, v27 and v28 do).
ALTER TABLE inventory_collections ENABLE ROW LEVEL SECURITY;
ALTER TABLE inventory_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE inventory_price_proposals ENABLE ROW LEVEL SECURITY;
ALTER TABLE inventory_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE conversation_items ENABLE ROW LEVEL SECURITY;
DO $$
DECLARE
    r TEXT;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON inventory_collections, inventory_items, inventory_price_proposals, inventory_events, conversation_items FROM %I', r);
            EXECUTE format('REVOKE ALL ON SEQUENCE inventory_collections_id_seq, inventory_items_id_seq, inventory_price_proposals_id_seq, inventory_events_id_seq FROM %I', r);
        END IF;
    END LOOP;
END $$;
