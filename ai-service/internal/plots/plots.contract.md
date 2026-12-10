# Contract: Plots & Prices (stage 1)

Issue: DEV-Johnstocker/chatwoot#1. Design: "Pronto Inbox + Plots & Prices"
(https://claude.ai/artifact/M7k3jWVS75MTZgstymovxH), stage 1, approved by the
owner on 2026-12-10. Each real-estate business keeps its plots and prices in
Pronto; staff change a plot's status at once, a price only with a second
person's confirmation, and the bot quotes from the table.

Stage 1 ships in three pull requests:

| Part | What | Status |
|---|---|---|
| 1 | Schema v28 and the `internal/plots` store | this PR |
| 2 | CSV import and the `/admin` Plots page (before/after page for the owner) | next |
| 3 | The bot's plot lookup and The Hill Land price cases read from the table | after 2 |

## Scope of part 1

- Schema v28 (`internal/knowledge/schema_v28.sql`), additive only:
  `plot_projects`, `plots`, `price_proposals`, `plot_events`,
  `conversation_plots`. Row level security on, `anon` and `authenticated`
  revoked. The tables are prefixed (`plot_projects`, not the design's
  `projects`) so they cannot collide with anything else in the shared
  database.
- Separation between businesses is enforced twice:
  - every query in `internal/plots` filters by account id, and another
    business's id is `ErrNotFound` with nothing changed;
  - the schema's composite foreign keys (`account_id, id`) make it impossible
    to store a plot in another business's project, or a proposal, event or
    quote for another business's plot.
- Status changes (`SetStatus`) take effect at once, for one plot or many. A
  list with any plot outside the business is refused as a whole. Each change
  is kept in `plot_events` with who and when; setting the same status again
  records nothing.
- Price changes:
  - `Propose` opens one change for one plot, against its current price. A
    second open change on the same plot is refused (`ErrOpenProposal`, a
    partial unique index), and so is a change to the same price.
  - `Confirm` applies it. The proposer cannot confirm (`ErrOwnProposal`;
    names compared without case or surrounding space). A proposal whose plot
    price moved in between is marked `stale` and changes nothing (`ErrStale`).
    A decided proposal cannot be decided again (`ErrDecided`).
  - `Reject` closes it without a change; the proposer may withdraw their own.
  - Until confirmed, the plot keeps its old price, which is the one the bot
    will quote.
- Who: an actor name is required for every write. In `/admin` today that is
  the owner's Cloudflare Access email, or "admin password" for the shared
  password. Two changes made through the shared password have the same name,
  so one cannot confirm the other: the safe side. Client staff sign-in
  (`pronto_users`) is stage 2.
- History is never deleted with a plot: no foreign key cascades, so a plot
  or project with events, proposals or quotes cannot be deleted. A plot that
  is gone is marked `not_for_sale`.
- Prices are whole baht (`BIGINT`); sizes are square wah with two decimals
  (`NUMERIC(9,2)`).
- `RecordQuote`/`Quotes` keep which plots and prices a conversation was
  given, newest quote of a plot wins.

## Not in part 1

- No page, no import, no bot change: nothing reads these tables yet, so this
  PR changes nothing a person sees.
- Bulk price changes by phase (amount or percent) are built on `Propose` in
  part 2.
- Retention of `conversation_plots`: it holds ids and prices, no personal
  data; a purge is decided with the Inbox (stage 3).

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
TEST_DATABASE_URL=postgres://... go test -p 1 -count=1 ./internal/plots ./internal/knowledge   # scratch database only
```

`internal/plots/postgres_test.go` covers: added event, another business's
project refused, duplicate number, status change and its history, a mixed
list with another business's plot changing nothing, reads scoped to the
business, the two-person rule, confirm once and scoped, one open proposal per
plot, invalid proposals, reject keeps the price, stale proposals, quotes per
conversation and business.

## Evidence

- 2026-12-10, migration review (ai-service-migration-reviewer): no blockers.
  Fixed before the file froze: a v27→v28 upgrade test with Supabase's API
  roles (`TestMigrate_V28AddsPlotTablesClosedToAPIRoles`: data kept, RLS on
  all 5 tables, `anon`/`authenticated` shut out of tables and sequences,
  another business's plot refused, a plot with history cannot be deleted),
  an index on `price_proposals (account_id, plot_id)`, and no cascading
  deletes. Removing `plots` from the REVOKE makes the new test fail.
- 2026-12-10, read-only name check: PRODUCTION (Supabase) and STAGING
  (`ai_service`) are at v27 and have none of the five table names.

- 2026-12-10, LOCAL scratch database `ai_service_test`: 16 of 16 plots tests
  pass (13 against Postgres), knowledge tests pass with v28.
- Mutation check: turning off the two-person comparison fails
  `TestPostgres_PriceChangeNeedsASecondPerson`; dropping the account filter in
  `SetStatus` fails `TestPostgres_SetStatusOnAnotherBusinessChangesNothing`.
