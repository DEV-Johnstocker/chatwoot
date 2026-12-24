// Postgres keeps, on schema v31, which Chatwoot user belongs to whom and which
// businesses a person was added to there. Work on one Chatwoot user holds a
// lease on its row instead of a lock, so no database connection waits while
// Chatwoot answers.
// Issue: DEV-Johnstocker/chatwoot#1
package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the store behind Service.
type Postgres struct {
	Pool *pgxpool.Pool
}

// leaseFor is longer than any piece of work takes (workLimit and lowerLimit
// together), so a lease only runs out when its worker died.
const leaseFor = time.Minute

// settle is how long a call that was given up may still take effect in
// Chatwoot. What it could undo is done once more after that.
const settle = 5 * time.Minute

var (
	errBusy   = errors.New("another request is working on this Chatwoot user")
	errNotDue = errors.New("nothing to remove")
	errLost   = errors.New("the lease on this Chatwoot user ran out")
)

// claim is a held lease on a row of pronto_chatwoot_users.
type claim struct {
	row     int64
	until   time.Time // tells this lease from a later one
	address string
	userID  int64 // the Chatwoot user's id; 0 before there is one
	toLower bool  // a lowering was still to come when the lease was taken
}

type membership struct{ person, account int64 }

// mayUse is people.Person.MayUse in SQL, for the person u and business $2.
const mayUse = `u.disabled_at IS NULL AND u.password_hash <> '' AND (u.role = 'team'
	OR EXISTS (SELECT 1 FROM pronto_user_accounts a WHERE a.user_id = u.id AND a.account_id = $2))`

// lostAccess finds memberships m of a person u that Pronto has ended. It reads
// what Disable and RemoveFromAccount wrote, so a removal cannot be forgotten.
const lostAccess = `(u.disabled_at IS NOT NULL OR (u.role <> 'team'
	AND NOT EXISTS (SELECT 1 FROM pronto_user_accounts a WHERE a.user_id = u.id AND a.account_id = m.account_id)))`

// claimPerson takes the lease on the person's Chatwoot user and notes that
// they are about to be in the business, if they may use it at this moment. A
// refusal writes nothing. The address is used when the row is new.
func (p *Postgres) claimPerson(ctx context.Context, person, account int64, address string) (claim, error) {
	var c claim
	err := pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		// The person's row first, as in internal/people. The share lock makes a
		// Disable wait for this transaction or the other way round.
		var one int
		err := tx.QueryRow(ctx, "SELECT 1 FROM pronto_users u WHERE u.id = $1 AND "+mayUse+" FOR SHARE OF u", person, account).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotAllowed
		}
		if err != nil {
			return err
		}
		if c, err = lease(ctx, tx, "user_id", person, address); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO pronto_chatwoot_members (user_id, account_id) VALUES ($1, $2)
			ON CONFLICT (user_id, account_id) DO UPDATE SET remove_tries = 0, remove_after = NULL, removed_at = NULL`, person, account)
		return err
	})
	return c, err
}

// claimService takes the lease on the business's service user.
func (p *Postgres) claimService(ctx context.Context, account int64, address string) (claim, error) {
	return lease(ctx, p.Pool, "service_account_id", account, address)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// lease adds the owner's row or takes its free lease, in one statement, so two
// first uses at the same moment get one row and one of them waits. The column
// is one of this file's own two names.
func lease(ctx context.Context, q querier, column string, owner int64, address string) (claim, error) {
	return scanClaim(q.QueryRow(ctx, `
		INSERT INTO pronto_chatwoot_users AS c (`+column+`, address, busy_until)
		VALUES ($1, $2, clock_timestamp() + make_interval(secs => $3))
		ON CONFLICT (`+column+`) DO UPDATE SET busy_until = EXCLUDED.busy_until
			WHERE c.busy_until IS NULL OR c.busy_until < clock_timestamp()
		RETURNING `+claimed, owner, address, leaseFor.Seconds()))
}

const claimed = "id, busy_until, address, coalesce(chatwoot_user_id, 0), lower_after IS NOT NULL"

func scanClaim(row pgx.Row) (claim, error) {
	var c claim
	err := row.Scan(&c.row, &c.until, &c.address, &c.userID, &c.toLower)
	if errors.Is(err, pgx.ErrNoRows) {
		return claim{}, errBusy
	}
	return c, err
}

// release ends the lease, unless it ran out and is now another worker's.
func (p *Postgres) release(ctx context.Context, c claim) error {
	_, err := p.Pool.Exec(ctx, "UPDATE pronto_chatwoot_users SET busy_until = NULL WHERE id = $1 AND busy_until = $2", c.row, c.until)
	return err
}

// setUser stores which Chatwoot user the row is. userID has the row's address,
// so another row with the same id is out of date: it is emptied, and its owner
// found again by address when needed.
func (p *Postgres) setUser(ctx context.Context, c claim, userID int64) error {
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		// Both rows in one order, so that two people whose ids changed places
		// do not wait for each other.
		if _, err := tx.Exec(ctx, "SELECT 1 FROM pronto_chatwoot_users WHERE id = $1 OR chatwoot_user_id = $2 ORDER BY id FOR UPDATE", c.row, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE pronto_chatwoot_users SET chatwoot_user_id = NULL WHERE chatwoot_user_id = $2 AND id <> $1", c.row, userID); err != nil {
			return err
		}
		return held(tx.Exec(ctx, "UPDATE pronto_chatwoot_users SET chatwoot_user_id = $3 WHERE id = $1 AND busy_until = $2", c.row, c.until, userID))
	})
}

// held is errLost when a write that needs the lease found it gone.
func held(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return errLost
	}
	return err
}

// toLower notes that the service user may be an administrator from now on, and
// is to be made an agent after wait if nobody has cleared the note by then. A
// later time that is already noted stays: a call that was given up needs it.
func (p *Postgres) toLower(ctx context.Context, c claim, wait time.Duration) error {
	return held(p.Pool.Exec(ctx, `UPDATE pronto_chatwoot_users SET lower_after = greatest(lower_after, now() + make_interval(secs => $3))
		WHERE id = $1 AND busy_until = $2`, c.row, c.until, wait.Seconds()))
}

// lowered clears that note.
func (p *Postgres) lowered(ctx context.Context, c claim) error {
	return held(p.Pool.Exec(ctx, "UPDATE pronto_chatwoot_users SET lower_after = NULL WHERE id = $1 AND busy_until = $2", c.row, c.until))
}

const lowerDue = "lower_after <= now() AND (busy_until IS NULL OR busy_until < clock_timestamp())"

// raised lists the businesses whose service user was left an administrator.
func (p *Postgres) raised(ctx context.Context) ([]int64, error) {
	rows, _ := p.Pool.Query(ctx, "SELECT service_account_id FROM pronto_chatwoot_users WHERE "+lowerDue+" ORDER BY lower_after LIMIT 100")
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// claimRaised takes the lease on such a user, or is errNotDue: a set-up that
// has the lease lowers it itself.
func (p *Postgres) claimRaised(ctx context.Context, account int64) (claim, error) {
	c, err := scanClaim(p.Pool.QueryRow(ctx, `
		UPDATE pronto_chatwoot_users SET busy_until = clock_timestamp() + make_interval(secs => $2)
		WHERE service_account_id = $1 AND `+lowerDue+`
		RETURNING `+claimed, account, leaseFor.Seconds()))
	if errors.Is(err, errBusy) {
		err = errNotDue
	}
	return c, err
}

const removeDue = "(m.remove_after IS NULL OR m.remove_after <= now()) AND " + lostAccess

// due lists people to take out of a business in Chatwoot.
func (p *Postgres) due(ctx context.Context) ([]membership, error) {
	rows, _ := p.Pool.Query(ctx, `
		SELECT m.user_id, m.account_id FROM pronto_chatwoot_members m JOIN pronto_users u ON u.id = m.user_id
		WHERE `+removeDue+`
		ORDER BY m.remove_after NULLS FIRST, m.user_id, m.account_id LIMIT 100`)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (m membership, err error) {
		err = r.Scan(&m.person, &m.account)
		return m, err
	})
}

// claimRemoval takes the lease for a removal that is still due: the person may
// have been invited again since it was listed, or another process was quicker.
func (p *Postgres) claimRemoval(ctx context.Context, m membership) (claim, error) {
	var c claim
	err := pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM pronto_chatwoot_members m JOIN pronto_users u ON u.id = m.user_id
			WHERE m.user_id = $1 AND m.account_id = $2 AND `+removeDue+` FOR SHARE OF u`, m.person, m.account).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotDue
		}
		if err != nil {
			return err
		}
		c, err = scanClaim(tx.QueryRow(ctx, `
			UPDATE pronto_chatwoot_users SET busy_until = clock_timestamp() + make_interval(secs => $2)
			WHERE user_id = $1 AND (busy_until IS NULL OR busy_until < clock_timestamp())
			RETURNING `+claimed, m.person, leaseFor.Seconds()))
		return err
	})
	return c, err
}

// removed notes that a membership has ended in Chatwoot, and forgets it the
// second time (settle).
func (p *Postgres) removed(ctx context.Context, m membership) error {
	return pgx.BeginFunc(ctx, p.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM pronto_chatwoot_members WHERE user_id = $1 AND account_id = $2 AND removed_at IS NOT NULL", m.person, m.account)
		if err != nil || tag.RowsAffected() > 0 {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE pronto_chatwoot_members SET removed_at = now(), remove_tries = 0,
			remove_after = now() + make_interval(secs => $3) WHERE user_id = $1 AND account_id = $2`, m.person, m.account, settle.Seconds())
		return err
	})
}

// removeLater puts a failed removal off: a minute, then twice as long each
// time, up to an hour.
func (p *Postgres) removeLater(ctx context.Context, m membership) error {
	_, err := p.Pool.Exec(ctx, `UPDATE pronto_chatwoot_members SET remove_tries = remove_tries + 1,
		remove_after = now() + make_interval(mins => least(60, (2 ^ least(remove_tries, 6))::int))
		WHERE user_id = $1 AND account_id = $2`, m.person, m.account)
	return err
}
