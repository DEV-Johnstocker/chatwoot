package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres keeps inventory on schema v29. Every method filters by account id.
type Postgres struct {
	Pool *pgxpool.Pool
}

// listLimit caps list reads; a collection page shows a few hundred items at most.
const listLimit = MaxItems

func pgCode(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

// mapErr turns constraint failures into package errors.
func mapErr(err error) error {
	switch code := pgCode(err); {
	case err == nil:
		return nil
	case code == "23505":
		return errors.Join(ErrDuplicate, err)
	case code == "23503":
		return errors.Join(ErrNotFound, err)
	case strings.HasPrefix(code, "22"), strings.HasPrefix(code, "23"):
		return errors.Join(ErrInvalid, err)
	}
	return err
}

// inTx runs fn in one transaction, committed only when fn succeeds. An fn
// that returns errKeep with a cause commits and still returns the cause.
func (p *Postgres) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	ferr := fn(tx)
	var keep *keepErr
	if ferr != nil && !errors.As(ferr, &keep) {
		return ferr
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if keep != nil {
		return keep.err
	}
	return nil
}

// keepErr asks inTx to commit and then return err.
type keepErr struct{ err error }

func (k *keepErr) Error() string { return k.err.Error() }

// AddCollection adds a collection to the business. An empty kind is
// KindOther; the size unit is taken as given ("" for no size).
func (p *Postgres) AddCollection(ctx context.Context, acct int64, c Collection) (Collection, error) {
	c, err := cleanCollection(c)
	if err != nil {
		return Collection{}, err
	}
	c.AccountID = acct
	err = p.Pool.QueryRow(ctx, `
		INSERT INTO inventory_collections (account_id, name, location, kind, item_label, group_label, size_unit)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		acct, c.Name, c.Location, string(c.Kind), c.ItemLabel, c.GroupLabel, string(c.SizeUnit)).Scan(&c.ID)
	return c, mapErr(err)
}

// UpdateCollection changes a collection's name, location, kind and labels.
// The size unit changes only while the collection has no items: sizes
// already saved were measured in the old unit.
func (p *Postgres) UpdateCollection(ctx context.Context, acct int64, c Collection) (Collection, error) {
	c, err := cleanCollection(c)
	if err != nil {
		return Collection{}, err
	}
	c.AccountID = acct
	err = p.inTx(ctx, func(tx pgx.Tx) error {
		var unit string
		var items int
		err := tx.QueryRow(ctx, `
			SELECT size_unit, (SELECT count(*) FROM inventory_items WHERE account_id = $1 AND collection_id = $2)
			FROM inventory_collections WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, c.ID).Scan(&unit, &items)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if Unit(unit) != c.SizeUnit && items > 0 {
			return ErrUnitLocked
		}
		_, err = tx.Exec(ctx, `
			UPDATE inventory_collections SET name = $3, location = $4, kind = $5, item_label = $6, group_label = $7, size_unit = $8
			WHERE account_id = $1 AND id = $2`,
			acct, c.ID, c.Name, c.Location, string(c.Kind), c.ItemLabel, c.GroupLabel, string(c.SizeUnit))
		return mapErr(err)
	})
	if err != nil {
		return Collection{}, err
	}
	return c, nil
}

// Collections lists the business's collections by name.
func (p *Postgres) Collections(ctx context.Context, acct int64) ([]Collection, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT id, account_id, name, location, kind, item_label, group_label, size_unit
		FROM inventory_collections WHERE account_id = $1 ORDER BY name LIMIT $2`, acct, listLimit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Collection, error) {
		var c Collection
		var kind, unit string
		err := r.Scan(&c.ID, &c.AccountID, &c.Name, &c.Location, &kind, &c.ItemLabel, &c.GroupLabel, &unit)
		c.Kind, c.SizeUnit = Kind(kind), Unit(unit)
		return c, err
	})
}

// lockCollection reads the collection's size unit, locking its row: share
// for adding one item, update for an import (two imports run in turn).
func lockCollection(ctx context.Context, tx pgx.Tx, acct, id int64, lock string) (Unit, error) {
	var unit string
	err := tx.QueryRow(ctx, `SELECT size_unit FROM inventory_collections WHERE account_id = $1 AND id = $2 FOR `+lock, acct, id).Scan(&unit)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return Unit(unit), err
}

func detailsJSON(ds []Detail) string {
	if len(ds) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(ds) // strings only: cannot fail
	return string(b)
}

func addedValue(it Item) string {
	return strconv.FormatInt(it.PriceBaht, 10) + " " + string(it.Status)
}

func event(ctx context.Context, tx pgx.Tx, acct, itemID int64, kind EventKind, old, new, actor string) error {
	_, err := tx.Exec(ctx, `INSERT INTO inventory_events (account_id, item_id, kind, old_value, new_value, actor) VALUES ($1, $2, $3, $4, $5, $6)`,
		acct, itemID, string(kind), old, new, actor)
	return err
}

// cleanItem trims an item's code and group and sets its collection.
func cleanItem(it Item, collectionID int64) Item {
	it.CollectionID = collectionID
	it.Code = strings.TrimSpace(it.Code)
	it.Group = strings.TrimSpace(it.Group)
	return it
}

// AddItem adds an item to one of the business's collections. A code the
// collection already has (ignoring case) is ErrDuplicate.
func (p *Postgres) AddItem(ctx context.Context, acct int64, it Item, actor string) (Item, error) {
	it = cleanItem(it, it.CollectionID)
	if err := checkActor(actor); err != nil {
		return Item{}, err
	}
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		unit, err := lockCollection(ctx, tx, acct, it.CollectionID, "SHARE")
		if err != nil {
			return err
		}
		if err := validateItem(it, unit != UnitNone); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO inventory_items (account_id, collection_id, code, group_name, size, price_baht, status, details, updated_by)
			VALUES ($1, $2, $3, $4, NULLIF($5::numeric, 0), $6, $7, $8::jsonb, $9) RETURNING id`,
			acct, it.CollectionID, it.Code, it.Group, it.Size, it.PriceBaht, string(it.Status), detailsJSON(it.Details), actor).Scan(&it.ID); err != nil {
			return mapErr(err)
		}
		return event(ctx, tx, acct, it.ID, EventAdded, "", addedValue(it), actor)
	})
	if err != nil {
		return Item{}, err
	}
	return p.Item(ctx, acct, it.ID)
}

const itemColumns = `id, account_id, collection_id, code, group_name, coalesce(size, 0)::float8, price_baht, status, details, version, updated_by, updated_at`

func scanItem(r pgx.CollectableRow) (Item, error) {
	var it Item
	var st string
	var details []byte
	err := r.Scan(&it.ID, &it.AccountID, &it.CollectionID, &it.Code, &it.Group, &it.Size, &it.PriceBaht, &st, &details, &it.Version, &it.UpdatedBy, &it.UpdatedAt)
	if err != nil {
		return it, err
	}
	it.Status = Status(st)
	if err := json.Unmarshal(details, &it.Details); err != nil {
		return it, err
	}
	return it, nil
}

// Item reads one of the business's items.
func (p *Postgres) Item(ctx context.Context, acct, id int64) (Item, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT `+itemColumns+` FROM inventory_items WHERE account_id = $1 AND id = $2`, acct, id)
	it, err := pgx.CollectExactlyOneRow(rows, scanItem)
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	return it, err
}

// Items lists a collection's items by group and code. Another business's
// collection gives an empty list.
func (p *Postgres) Items(ctx context.Context, acct, collectionID int64) ([]Item, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT `+itemColumns+` FROM inventory_items WHERE account_id = $1 AND collection_id = $2 ORDER BY group_name, code LIMIT $3`,
		acct, collectionID, listLimit)
	return pgx.CollectRows(rows, scanItem)
}

// catalogLimit caps the items the bot reads for one message.
const catalogLimit = 5 * listLimit

// Catalog reads everything a business sells, for the bot. A business with
// no collections costs one small query and gets an empty catalog.
func (p *Postgres) Catalog(ctx context.Context, acct int64) (Catalog, error) {
	cols, err := p.Collections(ctx, acct)
	if err != nil || len(cols) == 0 {
		return Catalog{}, err
	}
	rows, _ := p.Pool.Query(ctx, `SELECT `+itemColumns+` FROM inventory_items WHERE account_id = $1 ORDER BY collection_id, group_name, code LIMIT $2`,
		acct, catalogLimit)
	items, err := pgx.CollectRows(rows, scanItem)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Collections: cols, Items: items}, nil
}

// SetStatus moves the given items to status at once and returns how many
// changed. All items must belong to the business, or nothing changes.
func (p *Postgres) SetStatus(ctx context.Context, acct int64, ids []int64, st Status, actor string) (int, error) {
	if _, err := ParseStatus(string(st)); err != nil {
		return 0, err
	}
	if err := checkActor(actor); err != nil {
		return 0, err
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	if len(ids) == 0 {
		return 0, nil
	}
	changed := 0
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `SELECT id, status FROM inventory_items WHERE account_id = $1 AND id = ANY($2) ORDER BY id FOR UPDATE`, acct, ids)
		type cur struct {
			id     int64
			status string
		}
		found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (cur, error) {
			var c cur
			return c, r.Scan(&c.id, &c.status)
		})
		if err != nil {
			return err
		}
		if len(found) != len(ids) {
			return ErrNotFound
		}
		for _, c := range found {
			if c.status == string(st) {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE inventory_items SET status = $3, version = version + 1, updated_by = $4, updated_at = now() WHERE account_id = $1 AND id = $2`,
				acct, c.id, string(st), actor); err != nil {
				return err
			}
			if err := event(ctx, tx, acct, c.id, EventStatus, c.status, string(st), actor); err != nil {
				return err
			}
			changed++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return changed, nil
}

// Propose opens a price change for one item. The item keeps its price until
// someone else confirms it.
func (p *Postgres) Propose(ctx context.Context, acct, itemID, newPrice int64, note, actor string) (Proposal, error) {
	if newPrice < 0 {
		return Proposal{}, invalid("price must not be negative")
	}
	if err := checkLen(FieldNote, note, 0, maxNote); err != nil {
		return Proposal{}, err
	}
	if err := checkPerson(actor); err != nil {
		return Proposal{}, err
	}
	pr := Proposal{AccountID: acct, ItemID: itemID, NewPrice: newPrice, Note: note, ProposedBy: actor, Status: ProposalPending}
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT price_baht, code FROM inventory_items WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, itemID).Scan(&pr.OldPrice, &pr.ItemCode)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if pr.OldPrice == newPrice {
			return ErrSamePrice
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO inventory_price_proposals (account_id, item_id, old_price, new_price, note, proposed_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, proposed_at`,
			acct, itemID, pr.OldPrice, newPrice, note, actor).Scan(&pr.ID, &pr.ProposedAt)
		if pgCode(err) == "23505" {
			return ErrOpenProposal
		}
		return mapErr(err)
	})
	if err != nil {
		return Proposal{}, err
	}
	return pr, nil
}

// samePerson compares who proposed and who decides, ignoring case and
// surrounding space, so "Owner@x.com " cannot confirm "owner@x.com"'s change.
func samePerson(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// lockPending reads a pending proposal of the business for update.
func lockPending(ctx context.Context, tx pgx.Tx, acct, id int64) (Proposal, error) {
	var pr Proposal
	var st string
	err := tx.QueryRow(ctx, `SELECT id, item_id, old_price, new_price, proposed_by, status FROM inventory_price_proposals WHERE account_id = $1 AND id = $2 FOR UPDATE`,
		acct, id).Scan(&pr.ID, &pr.ItemID, &pr.OldPrice, &pr.NewPrice, &pr.ProposedBy, &st)
	if errors.Is(err, pgx.ErrNoRows) {
		return pr, ErrNotFound
	}
	if err != nil {
		return pr, err
	}
	if ProposalStatus(st) != ProposalPending {
		return pr, ErrDecided
	}
	return pr, nil
}

func decide(ctx context.Context, tx pgx.Tx, acct, id int64, st ProposalStatus, actor string) error {
	_, err := tx.Exec(ctx, `UPDATE inventory_price_proposals SET status = $3, decided_by = $4, decided_at = now() WHERE account_id = $1 AND id = $2`,
		acct, id, string(st), actor)
	return err
}

// Confirm applies a pending price change and returns it. The person who
// proposed it cannot confirm it. If the item's price moved since the proposal,
// the proposal is marked stale, the price stays, and ErrStale is returned. A
// big change needs checked, the person's word that they looked at the price;
// it is measured against the locked price, so the answer cannot be out of date.
func (p *Postgres) Confirm(ctx context.Context, acct, id int64, actor string, checked bool) (Proposal, error) {
	if err := checkPerson(actor); err != nil {
		return Proposal{}, err
	}
	var pr Proposal
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		if pr, err = lockPending(ctx, tx, acct, id); err != nil {
			return err
		}
		if samePerson(pr.ProposedBy, actor) {
			return ErrOwnProposal
		}
		var price int64
		if err := tx.QueryRow(ctx, `SELECT price_baht FROM inventory_items WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, pr.ItemID).Scan(&price); err != nil {
			return err
		}
		if price != pr.OldPrice {
			if err := decide(ctx, tx, acct, id, ProposalStale, actor); err != nil {
				return err
			}
			return &keepErr{ErrStale}
		}
		if _, _, big := PriceMove(price, pr.NewPrice); big && !checked {
			return ErrCheckPrice
		}

		if _, err := tx.Exec(ctx, `UPDATE inventory_items SET price_baht = $3, version = version + 1, updated_by = $4, updated_at = now() WHERE account_id = $1 AND id = $2`,
			acct, pr.ItemID, pr.NewPrice, actor); err != nil {
			return err
		}
		if err := event(ctx, tx, acct, pr.ItemID, EventPrice, strconv.FormatInt(pr.OldPrice, 10), strconv.FormatInt(pr.NewPrice, 10), actor); err != nil {
			return err
		}
		return decide(ctx, tx, acct, id, ProposalConfirmed, actor)
	})
	if err != nil {
		return Proposal{}, err
	}
	return pr, nil
}

// Withdraw closes a pending price change for the person who proposed it. It is
// apart from Reject because a role may be allowed this and not that. The row
// keeps the status "rejected", decided by the person who proposed it.
func (p *Postgres) Withdraw(ctx context.Context, acct, id int64, actor string) error {
	if err := checkPerson(actor); err != nil {
		return err
	}
	return p.inTx(ctx, func(tx pgx.Tx) error {
		pr, err := lockPending(ctx, tx, acct, id)
		if err != nil {
			return err
		}
		if !samePerson(pr.ProposedBy, actor) {
			return ErrNotYours
		}
		return decide(ctx, tx, acct, id, ProposalRejected, actor)
	})
}

// Reject closes a pending price change without applying it. It does not ask
// who proposed it; which roles may reject is the page's rule.
func (p *Postgres) Reject(ctx context.Context, acct, id int64, actor string) error {
	if err := checkActor(actor); err != nil {
		return err
	}
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockPending(ctx, tx, acct, id); err != nil {
			return err
		}
		return decide(ctx, tx, acct, id, ProposalRejected, actor)
	})
}

// proposalColumns is the start of every proposal list, in scanProposal's order.
const proposalColumns = `pp.id, pp.account_id, pp.item_id, it.code, pp.old_price, pp.new_price, pp.note, pp.proposed_by, pp.proposed_at,
		       pp.status, pp.decided_by, coalesce(pp.decided_at, 'epoch')
		FROM inventory_price_proposals pp JOIN inventory_items it ON it.account_id = pp.account_id AND it.id = pp.item_id`

func scanProposal(r pgx.CollectableRow) (Proposal, error) {
	var pr Proposal
	var s string
	err := r.Scan(&pr.ID, &pr.AccountID, &pr.ItemID, &pr.ItemCode, &pr.OldPrice, &pr.NewPrice, &pr.Note, &pr.ProposedBy, &pr.ProposedAt,
		&s, &pr.DecidedBy, &pr.DecidedAt)
	pr.Status = ProposalStatus(s)
	return pr, err
}

// Proposals lists the business's price changes in one status, newest first.
func (p *Postgres) Proposals(ctx context.Context, acct int64, st ProposalStatus) ([]Proposal, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT `+proposalColumns+`
		WHERE pp.account_id = $1 AND pp.status = $2
		ORDER BY pp.proposed_at DESC, pp.id DESC LIMIT $3`, acct, string(st), listLimit)
	return pgx.CollectRows(rows, scanProposal)
}

// Rejections lists the price changes someone turned down since then, only the
// newest proposal of each item: a later one, whatever became of it, is what
// people look at now. A withdrawn proposal is not among them; the person who
// proposed it took it back (see Withdraw).
func (p *Postgres) Rejections(ctx context.Context, acct int64, since time.Time) ([]Proposal, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT `+proposalColumns+`
		WHERE pp.account_id = $1 AND pp.status = $2 AND pp.decided_at >= $3
		  AND NOT EXISTS (SELECT 1 FROM inventory_price_proposals newer
		                  WHERE newer.account_id = pp.account_id AND newer.item_id = pp.item_id AND newer.id > pp.id)
		ORDER BY pp.id DESC LIMIT $4`, acct, string(ProposalRejected), since, listLimit)
	list, err := pgx.CollectRows(rows, scanProposal)
	return slices.DeleteFunc(list, func(pr Proposal) bool { return samePerson(pr.ProposedBy, pr.DecidedBy) }), err
}

// Events lists an item's history, newest first.
func (p *Postgres) Events(ctx context.Context, acct, itemID int64, limit int) ([]Event, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT kind, old_value, new_value, actor, at FROM inventory_events WHERE account_id = $1 AND item_id = $2 ORDER BY at DESC, id DESC LIMIT $3`,
		acct, itemID, limit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		var k string
		err := r.Scan(&k, &e.Old, &e.New, &e.Actor, &e.At)
		e.Kind = EventKind(k)
		return e, err
	})
}

// RecordQuote notes that a conversation was given an item at a price; a later
// quote of the same item replaces it.
func (p *Postgres) RecordQuote(ctx context.Context, acct, conversationID, itemID, price int64, by string) error {
	if price < 0 || conversationID <= 0 {
		return invalid("quote needs a conversation and a price")
	}
	_, err := p.Pool.Exec(ctx, `
		INSERT INTO conversation_items (account_id, conversation_id, item_id, price_baht, quoted_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (account_id, conversation_id, item_id)
		DO UPDATE SET price_baht = excluded.price_baht, quoted_by = excluded.quoted_by, quoted_at = now()`,
		acct, conversationID, itemID, price, by)
	return mapErr(err)
}

// Quotes lists the items a conversation was given, newest first.
func (p *Postgres) Quotes(ctx context.Context, acct, conversationID int64) ([]Quote, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT cp.item_id, it.code, it.group_name, cp.price_baht, cp.quoted_by, cp.quoted_at,
			COALESCE(it.size, 0), it.status, c.id, c.kind, c.item_label, c.group_label, c.size_unit
		FROM conversation_items cp JOIN inventory_items it ON it.account_id = cp.account_id AND it.id = cp.item_id
		JOIN inventory_collections c ON c.account_id = it.account_id AND c.id = it.collection_id
		WHERE cp.account_id = $1 AND cp.conversation_id = $2
		ORDER BY cp.quoted_at DESC LIMIT $3`, acct, conversationID, listLimit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Quote, error) {
		var q Quote
		c := &q.Collection
		c.AccountID = acct
		err := r.Scan(&q.ItemID, &q.Code, &q.Group, &q.PriceBaht, &q.QuotedBy, &q.QuotedAt,
			&q.Size, &q.Status, &c.ID, &c.Kind, &c.ItemLabel, &c.GroupLabel, &c.SizeUnit)
		return q, err
	})
}

// ImportResult says what an import did.
type ImportResult struct {
	Added    int // new items
	Existing int // codes the collection already had: left as they are
}

// Import adds a collection's items in one go (the first load from the
// business's file). A code the collection already has (ignoring case) is
// left as it is: an import never changes a saved price or status, so prices
// still change only through a confirmed proposal. All rows go in, or none.
func (p *Postgres) Import(ctx context.Context, acct, collectionID int64, list []Item, actor string) (ImportResult, error) {
	if err := checkActor(actor); err != nil {
		return ImportResult{}, err
	}
	if len(list) > MaxImportRows {
		return ImportResult{}, ErrCSVTooMany
	}
	var res ImportResult
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		unit, err := lockCollection(ctx, tx, acct, collectionID, "UPDATE")
		if err != nil {
			return err
		}
		for i := range list {
			list[i] = cleanItem(list[i], collectionID)
			if err := validateItem(list[i], unit != UnitNone); err != nil {
				return err
			}
		}
		var have int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM inventory_items WHERE account_id = $1 AND collection_id = $2`, acct, collectionID).Scan(&have); err != nil {
			return err
		}
		// Owner decision 2026-12-11: adding items once the business has
		// some needs a named person. Otherwise the shared password could
		// mark an item not for sale and import a look-alike code at a lower
		// price, in this collection or a new empty one, with no second
		// person involved. The first import of a new business is fine.
		if isShared(actor) {
			var any bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory_items WHERE account_id = $1)`, acct).Scan(&any); err != nil {
				return err
			}
			if any {
				return ErrNoPerson
			}
		}
		for _, it := range list {
			var id int64
			err := tx.QueryRow(ctx, `
				INSERT INTO inventory_items (account_id, collection_id, code, group_name, size, price_baht, status, details, updated_by)
				VALUES ($1, $2, $3, $4, NULLIF($5::numeric, 0), $6, $7, $8::jsonb, $9)
				ON CONFLICT (collection_id, lower(code)) DO NOTHING
				RETURNING id`,
				acct, collectionID, it.Code, it.Group, it.Size, it.PriceBaht, string(it.Status), detailsJSON(it.Details), actor).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				res.Existing++
				continue
			}
			if err != nil {
				return mapErr(err)
			}
			if err := event(ctx, tx, acct, id, EventAdded, "", addedValue(it), actor); err != nil {
				return err
			}
			res.Added++
		}
		if have+res.Added > listLimit {
			return ErrFull
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return res, nil
}
