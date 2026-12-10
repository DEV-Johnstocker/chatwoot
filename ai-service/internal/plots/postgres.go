package plots

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres keeps plots on schema v28. Every method filters by account id.
type Postgres struct {
	Pool *pgxpool.Pool
}

// listLimit caps list reads; a project page shows a few hundred plots at most.
const listLimit = 2000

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

// AddProject adds a project to the business.
func (p *Postgres) AddProject(ctx context.Context, acct int64, name, location string) (Project, error) {
	name = strings.TrimSpace(name)
	if err := checkLen("project name", name, 1, maxName); err != nil {
		return Project{}, err
	}
	if err := checkLen("location", location, 0, maxLocation); err != nil {
		return Project{}, err
	}
	pr := Project{AccountID: acct, Name: name, Location: location}
	err := p.Pool.QueryRow(ctx, `INSERT INTO plot_projects (account_id, name, location) VALUES ($1, $2, $3) RETURNING id`,
		acct, name, location).Scan(&pr.ID)
	return pr, mapErr(err)
}

// Projects lists the business's projects by name.
func (p *Postgres) Projects(ctx context.Context, acct int64) ([]Project, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT id, account_id, name, location FROM plot_projects WHERE account_id = $1 ORDER BY name LIMIT $2`, acct, listLimit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Project, error) {
		var pr Project
		err := r.Scan(&pr.ID, &pr.AccountID, &pr.Name, &pr.Location)
		return pr, err
	})
}

func event(ctx context.Context, tx pgx.Tx, acct, plotID int64, kind EventKind, old, new, actor string) error {
	_, err := tx.Exec(ctx, `INSERT INTO plot_events (account_id, plot_id, kind, old_value, new_value, actor) VALUES ($1, $2, $3, $4, $5, $6)`,
		acct, plotID, string(kind), old, new, actor)
	return err
}

// AddPlot adds a plot to one of the business's projects.
func (p *Postgres) AddPlot(ctx context.Context, acct int64, pl Plot, actor string) (Plot, error) {
	pl.Number = strings.TrimSpace(pl.Number)
	pl.Phase = strings.TrimSpace(pl.Phase)
	if err := validatePlot(pl); err != nil {
		return Plot{}, err
	}
	if err := checkActor(actor); err != nil {
		return Plot{}, err
	}
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		// The foreign key already ties a plot to its business's project; this
		// gives the clear error and keeps the id sequence untouched.
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM plot_projects WHERE account_id = $1 AND id = $2)`, acct, pl.ProjectID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO plots (account_id, project_id, number, phase, size_sq_wah, price_baht, status, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			acct, pl.ProjectID, pl.Number, pl.Phase, pl.SizeSqWah, pl.PriceBaht, string(pl.Status), actor).Scan(&pl.ID); err != nil {
			return mapErr(err)
		}
		return event(ctx, tx, acct, pl.ID, EventAdded, "", strconv.FormatInt(pl.PriceBaht, 10)+" "+string(pl.Status), actor)
	})
	if err != nil {
		return Plot{}, err
	}
	return p.Plot(ctx, acct, pl.ID)
}

const plotColumns = `id, account_id, project_id, number, phase, size_sq_wah::float8, price_baht, status, version, updated_by, updated_at`

func scanPlot(r pgx.CollectableRow) (Plot, error) {
	var pl Plot
	var st string
	err := r.Scan(&pl.ID, &pl.AccountID, &pl.ProjectID, &pl.Number, &pl.Phase, &pl.SizeSqWah, &pl.PriceBaht, &st, &pl.Version, &pl.UpdatedBy, &pl.UpdatedAt)
	pl.Status = Status(st)
	return pl, err
}

// Plot reads one of the business's plots.
func (p *Postgres) Plot(ctx context.Context, acct, id int64) (Plot, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT `+plotColumns+` FROM plots WHERE account_id = $1 AND id = $2`, acct, id)
	pl, err := pgx.CollectExactlyOneRow(rows, scanPlot)
	if errors.Is(err, pgx.ErrNoRows) {
		return Plot{}, ErrNotFound
	}
	return pl, err
}

// Plots lists a project's plots by phase and number. Another business's
// project gives an empty list.
func (p *Postgres) Plots(ctx context.Context, acct, projectID int64) ([]Plot, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT `+plotColumns+` FROM plots WHERE account_id = $1 AND project_id = $2 ORDER BY phase, number LIMIT $3`,
		acct, projectID, listLimit)
	return pgx.CollectRows(rows, scanPlot)
}

// SetStatus moves the given plots to status at once and returns how many
// changed. All plots must belong to the business, or nothing changes.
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
		rows, _ := tx.Query(ctx, `SELECT id, status FROM plots WHERE account_id = $1 AND id = ANY($2) ORDER BY id FOR UPDATE`, acct, ids)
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
			if _, err := tx.Exec(ctx, `UPDATE plots SET status = $3, version = version + 1, updated_by = $4, updated_at = now() WHERE account_id = $1 AND id = $2`,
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

// Propose opens a price change for one plot. The plot keeps its price until
// someone else confirms it.
func (p *Postgres) Propose(ctx context.Context, acct, plotID, newPrice int64, note, actor string) (Proposal, error) {
	if newPrice < 0 {
		return Proposal{}, invalid("price must not be negative")
	}
	if err := checkLen("note", note, 0, maxNote); err != nil {
		return Proposal{}, err
	}
	if err := checkActor(actor); err != nil {
		return Proposal{}, err
	}
	pr := Proposal{AccountID: acct, PlotID: plotID, NewPrice: newPrice, Note: note, ProposedBy: actor, Status: ProposalPending}
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT price_baht, number FROM plots WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, plotID).Scan(&pr.OldPrice, &pr.PlotNumber)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if pr.OldPrice == newPrice {
			return invalid("the new price is the same as the current one")
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO price_proposals (account_id, plot_id, old_price, new_price, note, proposed_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, proposed_at`,
			acct, plotID, pr.OldPrice, newPrice, note, actor).Scan(&pr.ID, &pr.ProposedAt)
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
	err := tx.QueryRow(ctx, `SELECT id, plot_id, old_price, new_price, proposed_by, status FROM price_proposals WHERE account_id = $1 AND id = $2 FOR UPDATE`,
		acct, id).Scan(&pr.ID, &pr.PlotID, &pr.OldPrice, &pr.NewPrice, &pr.ProposedBy, &st)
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
	_, err := tx.Exec(ctx, `UPDATE price_proposals SET status = $3, decided_by = $4, decided_at = now() WHERE account_id = $1 AND id = $2`,
		acct, id, string(st), actor)
	return err
}

// Confirm applies a pending price change. The person who proposed it cannot
// confirm it. If the plot's price moved since the proposal, the proposal is
// marked stale, the price stays, and ErrStale is returned.
func (p *Postgres) Confirm(ctx context.Context, acct, id int64, actor string) error {
	if err := checkActor(actor); err != nil {
		return err
	}
	return p.inTx(ctx, func(tx pgx.Tx) error {
		pr, err := lockPending(ctx, tx, acct, id)
		if err != nil {
			return err
		}
		if samePerson(pr.ProposedBy, actor) {
			return ErrOwnProposal
		}
		var price int64
		if err := tx.QueryRow(ctx, `SELECT price_baht FROM plots WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, pr.PlotID).Scan(&price); err != nil {
			return err
		}
		if price != pr.OldPrice {
			if err := decide(ctx, tx, acct, id, ProposalStale, actor); err != nil {
				return err
			}
			return &keepErr{ErrStale}
		}
		if _, err := tx.Exec(ctx, `UPDATE plots SET price_baht = $3, version = version + 1, updated_by = $4, updated_at = now() WHERE account_id = $1 AND id = $2`,
			acct, pr.PlotID, pr.NewPrice, actor); err != nil {
			return err
		}
		if err := event(ctx, tx, acct, pr.PlotID, EventPrice, strconv.FormatInt(pr.OldPrice, 10), strconv.FormatInt(pr.NewPrice, 10), actor); err != nil {
			return err
		}
		return decide(ctx, tx, acct, id, ProposalConfirmed, actor)
	})
}

// Reject closes a pending price change without applying it. Anyone may
// reject, the proposer included (withdrawing it).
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

// Proposals lists the business's price changes in one status, newest first.
func (p *Postgres) Proposals(ctx context.Context, acct int64, st ProposalStatus) ([]Proposal, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT pp.id, pp.account_id, pp.plot_id, pl.number, pp.old_price, pp.new_price, pp.note, pp.proposed_by, pp.proposed_at,
		       pp.status, pp.decided_by, coalesce(pp.decided_at, 'epoch')
		FROM price_proposals pp JOIN plots pl ON pl.account_id = pp.account_id AND pl.id = pp.plot_id
		WHERE pp.account_id = $1 AND pp.status = $2
		ORDER BY pp.proposed_at DESC, pp.id DESC LIMIT $3`, acct, string(st), listLimit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Proposal, error) {
		var pr Proposal
		var s string
		err := r.Scan(&pr.ID, &pr.AccountID, &pr.PlotID, &pr.PlotNumber, &pr.OldPrice, &pr.NewPrice, &pr.Note, &pr.ProposedBy, &pr.ProposedAt,
			&s, &pr.DecidedBy, &pr.DecidedAt)
		pr.Status = ProposalStatus(s)
		return pr, err
	})
}

// Events lists a plot's history, newest first.
func (p *Postgres) Events(ctx context.Context, acct, plotID int64, limit int) ([]Event, error) {
	rows, _ := p.Pool.Query(ctx, `SELECT kind, old_value, new_value, actor, at FROM plot_events WHERE account_id = $1 AND plot_id = $2 ORDER BY at DESC, id DESC LIMIT $3`,
		acct, plotID, limit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		var k string
		err := r.Scan(&k, &e.Old, &e.New, &e.Actor, &e.At)
		e.Kind = EventKind(k)
		return e, err
	})
}

// RecordQuote notes that a conversation was given a plot at a price; a later
// quote of the same plot replaces it.
func (p *Postgres) RecordQuote(ctx context.Context, acct, conversationID, plotID, price int64, by string) error {
	if price < 0 || conversationID <= 0 {
		return invalid("quote needs a conversation and a price")
	}
	_, err := p.Pool.Exec(ctx, `
		INSERT INTO conversation_plots (account_id, conversation_id, plot_id, price_baht, quoted_by)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (account_id, conversation_id, plot_id)
		DO UPDATE SET price_baht = excluded.price_baht, quoted_by = excluded.quoted_by, quoted_at = now()`,
		acct, conversationID, plotID, price, by)
	return mapErr(err)
}

// Quotes lists the plots a conversation was given, newest first.
func (p *Postgres) Quotes(ctx context.Context, acct, conversationID int64) ([]Quote, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT cp.plot_id, pl.number, pl.phase, cp.price_baht, cp.quoted_by, cp.quoted_at
		FROM conversation_plots cp JOIN plots pl ON pl.account_id = cp.account_id AND pl.id = cp.plot_id
		WHERE cp.account_id = $1 AND cp.conversation_id = $2
		ORDER BY cp.quoted_at DESC LIMIT $3`, acct, conversationID, listLimit)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Quote, error) {
		var q Quote
		err := r.Scan(&q.PlotID, &q.Number, &q.Phase, &q.PriceBaht, &q.QuotedBy, &q.QuotedAt)
		return q, err
	})
}

// ImportResult says what an import did.
type ImportResult struct {
	Added    int // new plots
	Existing int // plot numbers the project already had: left as they are
}

// Import adds a project's plots in one go (the first load from the client's
// file). A plot number the project already has (ignoring case) is left as it
// is: an import never changes a saved price or status, so prices still change
// only through a confirmed proposal. All rows go in, or none.
func (p *Postgres) Import(ctx context.Context, acct, projectID int64, list []Plot, actor string) (ImportResult, error) {
	if err := checkActor(actor); err != nil {
		return ImportResult{}, err
	}
	if len(list) > MaxImportRows {
		return ImportResult{}, ErrCSVTooMany
	}
	for i := range list {
		list[i].ProjectID = projectID
		list[i].Number = strings.TrimSpace(list[i].Number)
		list[i].Phase = strings.TrimSpace(list[i].Phase)
		if err := validatePlot(list[i]); err != nil {
			return ImportResult{}, err
		}
	}
	var res ImportResult
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		// Locks the project row: two imports into one project run one after the other.
		var have int
		err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM plots WHERE account_id = $1 AND project_id = $2)
			FROM plot_projects WHERE account_id = $1 AND id = $2 FOR UPDATE`, acct, projectID).Scan(&have)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		for _, pl := range list {
			var id int64
			err := tx.QueryRow(ctx, `
				INSERT INTO plots (account_id, project_id, number, phase, size_sq_wah, price_baht, status, updated_by)
				SELECT $1, $2, $3, $4, $5, $6, $7, $8
				WHERE NOT EXISTS (SELECT 1 FROM plots WHERE account_id = $1 AND project_id = $2 AND lower(number) = lower($3))
				ON CONFLICT (project_id, number) DO NOTHING
				RETURNING id`,
				acct, projectID, pl.Number, pl.Phase, pl.SizeSqWah, pl.PriceBaht, string(pl.Status), actor).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				res.Existing++
				continue
			}
			if err != nil {
				return mapErr(err)
			}
			if err := event(ctx, tx, acct, id, EventAdded, "", strconv.FormatInt(pl.PriceBaht, 10)+" "+string(pl.Status), actor); err != nil {
				return err
			}
			res.Added++
		}
		if have+res.Added > listLimit {
			return invalid("a project can have at most %d plots", listLimit)
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return res, nil
}
