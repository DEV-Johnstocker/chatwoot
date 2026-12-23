# Contract: Inventory & Prices (stage 1)

Issue: DEV-Johnstocker/chatwoot#1. Design: "Pronto Inbox + Plots & Prices"
(https://claude.ai/artifact/M7k3jWVS75MTZgstymovxH), stage 1, approved by the
owner on 2026-12-10.

On 2026-12-11 the owner widened the feature from land plots to any business
that sells one-of-a-kind units: "our platform is built for many business
fields". The rules are the same as before. Each business keeps its items and
prices in Pronto. Staff change an item's status at once. A price changes
only when a second person confirms it. The bot quotes from the table.

Stage 1 ships in three pull requests:

| Part | What | Status |
|---|---|---|
| 1 | Schema v28 and the `internal/plots` store (land only) | merged, PR #174 |
| 2 | Schema v29 and the generic `internal/inventory` store, which replaces `internal/plots`; CSV import; the `/admin/inventory` page | this PR |
| 3 | The bot's item lookup, and The Hill Land price cases read from the table | after 2 |

## Scope of part 2

### Who it serves

The feature covers businesses that sell unique units with a price and
availability. Each collection has a kind, which sets its words and its usual
size unit:

| Kind | Collection | Item (Thai noun, counter) | Group | Unit |
|---|---|---|---|---|
| land | Project | Plot (แปลง, แปลง) | Phase | sq. wah |
| house | Project | House (บ้าน, หลัง) | Zone | sq. wah |
| condo | Building | Unit (ห้อง, ห้อง) | Floor | m² |
| car | Branch | Car (รถ, คัน) | Model | km |
| equipment | Catalog | Machine (เครื่อง, เครื่อง) | Type | hours |
| space | Building | Space (พื้นที่เช่า, ยูนิต) | Floor | m²; "sold" reads "Rented" |
| other | Collection | Item (สินค้า, รายการ) | Category | no size |

- A collection can set its own word for an item and for a group, such as
  "Booth" and "Hall". The page then uses those words in both languages.
- The size unit is one of: sq. wah, m², rai, km, hours, or none. Price per
  unit is shown only for area units.
- The unit can change only while the collection has no items. Sizes already
  saved were measured in the old unit.
- Out of scope, by owner decision on 2026-12-11:
  - stock counts, such as 20 of one product;
  - bookings by date, such as hotels or clinics.

### Schema v29 (`internal/knowledge/schema_v29.sql`), additive only

- New tables: `inventory_collections`, `inventory_items`,
  `inventory_price_proposals`, `inventory_events` and `conversation_items`.
- Row level security is on for all five. Roles `anon` and `authenticated`
  are revoked on the tables and their sequences.
- Each item has:
  - a code that is unique per collection, ignoring case (a unique index on
    `lower(code)`);
  - an optional group;
  - an optional size, `NUMERIC(12,2)`, NULL when there is none;
  - a price in whole baht;
  - a status;
  - `details`, a JSON list of `{name, value}`, 16 KB at most.
- v29 adds new tables instead of renaming v28's columns. That way part 1's
  code keeps working on its own tables if v29 is rolled back.
- The v28 plot tables hold STAGING test data only and were never on
  PRODUCTION. A later version drops them once nothing reads them.

### The `internal/inventory` store

It keeps every rule from part 1:

- **Account scope:** every query filters by account id. Another business's
  id returns `ErrNotFound` and changes nothing. Composite foreign keys tie
  each row to its business.
- **Status changes** take effect at once and are recorded with who and when.
- **Price changes:**
  - A change is proposed for one item. While it is open, the item has one
    open proposal at most.
  - The proposer cannot confirm their own proposal.
  - A change of 30% or more, up or down (`BigChangePercent`), is confirmed
    only with the "I checked the price" tick. `Confirm` measures it from the
    locked price inside its transaction and refuses with `ErrCheckPrice`
    before writing anything. From a price of 0, every change counts as big.
  - A proposal goes stale if the item's price moved after it was made.
  - No delete cascades.
- **New in part 2:**
  - `AddCollection` and `UpdateCollection` take the collection's kind,
    words and unit.
  - `AddItem` and `Import` check each size against the collection's unit:
    a size is required when the collection has a unit and refused when it
    has none.
  - An import never changes an existing item. A code already saved, in any
    letter case, is left as it is.

### CSV import (`csv.go`)

- **Column names:** Thai or English. The collection's own words also work:
  a car branch's file may title its code column "รถ".
- **Required columns:** code and price, plus size when the collection has a
  unit.
- **Optional columns:** group and status. An empty status means available,
  and "rented" or "เช่าแล้ว" means sold.
- **Size values:** any listed unit word may follow the number, for example
  "85,000 km" or "60 ตร.ว.".
- **Extra columns:** any other named column becomes a detail, in file order.
  Empty cells add nothing.
- **Limits:**
  - At most 20 detail columns. A column name may be up to 40 characters
    and a value up to 200 characters.
  - Columns over these limits are listed as left out.
- **Precedence:** when two columns map to the same field, the first wins
  and the second becomes a detail.
- **Collections without a unit:** a size column is kept as a detail.

### The `/admin/inventory` page

- Replaces `/admin/plots`, which was never pushed.
- Every heading, column, message and Thai counter word comes from the
  collection's words:
  - land: "Status changed for 2 plots", "เปลี่ยนสถานะแล้ว 2 แปลง";
  - cars: "Mileage (km)", "รถทั้งหมด", "2 คัน".
- A settings section edits the collection's name, kind, words and unit. The
  unit picker is locked once the collection has items.
- **Price changes:**
  - Proposing and confirming both need a person signed in with their own
    Cloudflare Access email.
  - The shared admin password can change status, reject a price change, and
    make a business's very first import. Any later import needs a named
    person (owner decision 2026-12-11).
  - The person who proposed a price can withdraw it while it waits, client
    staff included. This is an action of its own: the store checks the person
    (`ErrNotYours`), and the shared admin password cannot use it. It is stored
    as "rejected", decided by the person who proposed it.
- **Names:** on the client address, anyone who is not a client person is shown
  as "Pronto team"; `/admin` shows the email.
- Uploads are refused when they are over 576 KB, sent from another site, or
  sent without signing in.

## Not in part 2

- No bot change: part 3 adds the bot lookup.
- No bulk price change by group.
- No per-item history screen.

## Scope of part 3: the bot's item lookup

- Before each reply, the bot reads the business's inventory (`Catalog`, one
  account only) and adds one system message after the knowledge excerpts
  (`BotView` and `Prompt` in `botview.go`, used by `internal/bot/inventory.go`):
  - one summary per collection: item counts by status, the available price
    range, and available counts by group;
  - the items the customer's last three messages name, by code ("D7",
    "115-01", "115/01", Thai digits, a plate split by a space) or by group
    ("เฟส 116", "phase 116"; a group that is a bare number needs the group
    word, so a price is not read as a group);
  - when a named item is reserved, sold or not for sale, up to 4 available
    items in its group, closest in size first;
  - when nothing is named, the 8 cheapest available items;
  - at most 25 item lines and 20 collection summaries in all.
- The prompt says the table is the only source for which items exist, their
  status and exact price; it wins over a price for a single item in the
  knowledge base or profile. Only available items may be offered. An item
  not in the list gets "the team will check", never a guessed price.
- Business-typed text (names, details, codes, and the collection's own item
  and group words) is kept on one line and cannot open or close the
  `<inventory>` block.
- The read has its own 2-second limit. A slow database costs the reply its
  live prices, not its time budget.
- The reply number guard accepts the listed items' prices and per-unit
  prices, so "1050000" without "บาท" is not held as an account number. Any
  other long number is still held.
- After a reply is sent (a reply with a hand-off included), each listed item
  it quoted is recorded in `conversation_items` with its price
  (`quoted_by = 'bot'`). Quoted means: the item is available, and one line
  of the reply names its code and its exact price. Naming a taken item, or
  giving a different price, records nothing. The
  `/admin` test page, MCP `test_bot` and answer-eval record nothing.
- If the inventory cannot be read, the bot is told not to state an item's
  status or exact price and still replies. A business with no inventory gets
  no extra message.
- answer-eval: `-no-inventory` answers without it (for comparisons); its
  judge always sees the whole list (`ListAll`, at most 300 lines).

## Not in part 3

- No change to the business profile or knowledge sheet of any client. A
  profile rule such as "availability always goes to staff" still applies
  alongside the table; changing it is the owner's call per business.
- Quotes are recorded but not shown anywhere yet.

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
TEST_DATABASE_URL=postgres://... go test -p 1 -count=1 ./...   # scratch database only
```

## Evidence

- 2026-12-10, part 1:
  - migration review with no blockers;
  - 16 plot tests passing on the LOCAL scratch database;
  - mutation checks on the two-person rule and on the account filter.
  - See PR #174.
- 2026-12-11, LOCAL scratch database `ai_service_test`:
  - 24 of 24 `TestPostgres_*` inventory tests pass, plus
    `TestMigrate_V29AddsInventoryTablesClosedToAPIRoles` and the restore
    check's table list.
  - The full `go test -race ./...` is clean.
- 2026-12-11, migration review (ai-service-migration-reviewer): no
  blockers. Fixed: the v28 upgrade test now also drops the v29 tables, so it
  proves a clean v27 → v29 run (the PRODUCTION path); sizes below 0.01 are
  refused before the database rounds them to 0.
- 2026-12-11, security review (ai-service-security-reviewer): no exploitable
  issue. Fixed:
  - the store itself refuses the shared admin password for proposing and
    confirming (`ErrNoPerson`), not only the page;
  - database refusal text (table and constraint names) is never shown;
  - a carried CSV is measured after undoing the browser's CRLF line breaks,
    so a file that passed the preview is not refused at import.
  - Added negative tests: business text escaped on the page and the preview,
    propose and reject on another business, reject of a decided change,
    malformed ids, and a store-level settings change by another business.
- 2026-12-11, owner decision on the security review's open point: importing
  into a collection that already has items needs a person signed in with
  their own email. An automated review then showed the shared password could
  create a new empty collection and import there, so the rule is applied per
  business: the shared admin password may import only while the business has
  no items at all (its very first import); it can still check a file. The
  store enforces it (`TestPostgres_SharedPasswordImportsOnlyForANewBusiness`)
  and the page says so before the import step
  (`TestInventory_SharedPasswordImportsOnlyForANewBusiness`).
