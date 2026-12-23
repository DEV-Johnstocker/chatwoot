// Postgres keeps people, sessions and links on schema v30. A rule that must
// hold once is one conditional UPDATE, and every transaction that writes a
// person locks their pronto_users row first, so two of them cannot deadlock.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the Store.
type Postgres struct {
	Pool *pgxpool.Pool
}

var _ Store = (*Postgres)(nil)

// disableLock makes Disable run one at a time (pg_advisory_xact_lock key), so
// two calls cannot each count the other's team person as still there.
const disableLock = 7_301_266

// lastSeenEvery spares a write on most requests.
const lastSeenEvery = time.Minute

// selectPerson reads the columns scanPerson expects.
const selectPerson = `SELECT u.id, u.email, u.name, u.role,
	ARRAY(SELECT a.account_id FROM pronto_user_accounts a WHERE a.user_id = u.id ORDER BY a.account_id),
	u.totp_confirmed_at IS NOT NULL, u.password_hash <> '' AND u.disabled_at IS NULL, u.last_seen_at`

// scanPerson reads selectPerson's columns, then any the query adds after them.
func scanPerson(row pgx.Row, more ...any) (Person, error) {
	var p Person
	var seen *time.Time
	dest := append([]any{&p.ID, &p.Email, &p.Name, &p.Role, &p.Accounts, &p.HasCode, &p.Active, &seen}, more...)
	if err := row.Scan(dest...); err != nil {
		return Person{}, mapErr(err)
	}
	if p.Role == RoleTeam {
		p.Accounts = nil
	}
	if seen != nil {
		p.LastSeen = *seen
	}
	return p, nil
}

// mapErr turns database errors into package errors. A refused value is not
// wrapped: the database's detail can quote the row, email and all.
func mapErr(err error) error {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case errors.As(err, &pg) && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "23")):
		return ErrInvalid
	}
	return err
}

// inTx runs fn in one transaction, committed only when fn succeeds.
func (p *Postgres) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return mapErr(pgx.BeginFunc(ctx, p.Pool, fn))
}

// lockPerson locks the person's row until the transaction ends.
func lockPerson(ctx context.Context, tx pgx.Tx, id int64) (disabled bool, err error) {
	err = tx.QueryRow(ctx, "SELECT disabled_at IS NOT NULL FROM pronto_users WHERE id = $1 FOR UPDATE", id).Scan(&disabled)
	return disabled, mapErr(err)
}

// endSessions signs the person out everywhere.
func endSessions(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "DELETE FROM pronto_sessions WHERE user_id = $1", id)
	return err
}

// voidLinks marks the person's unused links as used.
func voidLinks(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "UPDATE pronto_links SET used_at = now() WHERE user_id = $1 AND used_at IS NULL", id)
	return err
}

// dropCode forgets the one-time code and its backup codes.
func dropCode(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "UPDATE pronto_users SET totp_secret = NULL, totp_confirmed_at = NULL, totp_last_step = 0 WHERE id = $1", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM pronto_backup_codes WHERE user_id = $1", id)
	return err
}

func personByID(ctx context.Context, tx pgx.Tx, id int64) (Person, error) {
	return scanPerson(tx.QueryRow(ctx, selectPerson+" FROM pronto_users u WHERE u.id = $1", id))
}

// cleanEmail gives the stored spelling. Text the database cannot hold is
// refused here.
func cleanEmail(email string) (string, bool) {
	email = strings.ToLower(strings.TrimSpace(email))
	return email, utf8.ValidString(email) && !strings.ContainsRune(email, 0)
}

// Invite adds a person or a business to one; see Store.
func (p *Postgres) Invite(ctx context.Context, email string, role Role, account int64, by string) (Person, error) {
	email, ok := cleanEmail(email)
	switch {
	case !ok:
		return Person{}, ErrInvalid
	case role == RoleTeam:
		account = 0
	case (role != RoleOwner && role != RoleStaff) || account <= 0:
		return Person{}, ErrInvalid
	}
	var person Person
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		var id int64
		var has Role
		var disabled bool
		// The empty update locks an existing row, also one that another
		// Invite is adding right now.
		err := tx.QueryRow(ctx, `
			INSERT INTO pronto_users (email, role, created_by) VALUES ($1, $2, $3)
			ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
			RETURNING id, role, disabled_at IS NOT NULL`, email, role, by).Scan(&id, &has, &disabled)
		if err != nil {
			return err
		}
		if has != role {
			return ErrRoleConflict
		}
		if disabled {
			if err := startAgain(ctx, tx, id); err != nil {
				return err
			}
		}
		if account > 0 {
			if _, err := tx.Exec(ctx, "INSERT INTO pronto_user_accounts (user_id, account_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", id, account); err != nil {
				return err
			}
		}
		person, err = personByID(ctx, tx, id)
		return err
	})
	if err != nil {
		return Person{}, err
	}
	return person, nil
}

// startAgain re-enables a disabled person with nothing they could sign in with,
// and no business from before.
func startAgain(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "DELETE FROM pronto_user_accounts WHERE user_id = $1", id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE pronto_users SET disabled_at = NULL, password_hash = '' WHERE id = $1", id); err != nil {
		return err
	}
	if err := dropCode(ctx, tx, id); err != nil {
		return err
	}
	if err := endSessions(ctx, tx, id); err != nil {
		return err
	}
	return voidLinks(ctx, tx, id)
}

// ByEmail finds a person for sign-in.
func (p *Postgres) ByEmail(ctx context.Context, email string) (Person, string, error) {
	email, ok := cleanEmail(email)
	if !ok {
		return Person{}, "", ErrNotFound
	}
	var hash string
	person, err := scanPerson(p.Pool.QueryRow(ctx, selectPerson+`,
		CASE WHEN u.disabled_at IS NULL THEN u.password_hash ELSE '' END
		FROM pronto_users u WHERE u.email = $1`, email), &hash)
	if err != nil {
		return Person{}, "", err
	}
	return person, hash, nil
}

// List returns the business's people and the team, without disabled ones.
// Each person comes with all their Accounts, other businesses included, so the
// result is for the Pronto team only. LastSeen here also counts a session too
// new to have reached the person's row; one still waiting for its code does not.
func (p *Postgres) List(ctx context.Context, account int64) ([]Person, error) {
	rows, _ := p.Pool.Query(ctx, selectPerson+`,
		(SELECT max(s.last_seen_at) FROM pronto_sessions s WHERE s.user_id = u.id AND s.code_ok),
		u.password_hash = '' AND NOT EXISTS (SELECT 1 FROM pronto_links l
			WHERE l.user_id = u.id AND l.kind = 'invite' AND l.used_at IS NULL AND l.expires_at > now())
		FROM pronto_users u
		WHERE u.disabled_at IS NULL AND (u.role = 'team'
			OR EXISTS (SELECT 1 FROM pronto_user_accounts a WHERE a.user_id = u.id AND a.account_id = $1))
		ORDER BY u.email`, account)
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Person, error) {
		var session *time.Time
		var expired bool
		person, err := scanPerson(r, &session, &expired)
		person.InviteExpired = expired
		if session != nil && session.After(person.LastSeen) {
			person.LastSeen = *session
		}
		return person, err
	})
}

// Emails is for showing whom a change was about.
func (p *Postgres) Emails(ctx context.Context, ids []int64) (map[int64]string, error) {
	rows, _ := p.Pool.Query(ctx, "SELECT id, email FROM pronto_users WHERE id = ANY($1)", ids)
	out := map[int64]string{}
	var id int64
	var email string
	_, err := pgx.ForEachRow(rows, []any{&id, &email}, func() error {
		out[id] = email
		return nil
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// ClientEmails names the two client roles, so that a role added later is left
// out until someone decides otherwise.
func (p *Postgres) ClientEmails(ctx context.Context, emails []string) ([]string, error) {
	var clean []string
	for _, e := range emails {
		if e, ok := cleanEmail(e); ok {
			clean = append(clean, e)
		}
	}
	rows, _ := p.Pool.Query(ctx, "SELECT email FROM pronto_users WHERE email = ANY($1) AND role IN ('client_owner', 'client_staff')", clean)
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return out, mapErr(err)
}

// Disable shuts the person out at once.
func (p *Postgres) Disable(ctx context.Context, id int64) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", disableLock); err != nil {
			return err
		}
		if _, err := lockPerson(ctx, tx, id); err != nil {
			return err
		}
		// A team person counts once they can sign in: enabled, password set.
		var last bool
		err := tx.QueryRow(ctx, `
			SELECT role = 'team' AND password_hash <> '' AND disabled_at IS NULL AND NOT EXISTS (
				SELECT 1 FROM pronto_users o
				WHERE o.id <> $1 AND o.role = 'team' AND o.password_hash <> '' AND o.disabled_at IS NULL)
			FROM pronto_users WHERE id = $1`, id).Scan(&last)
		if err != nil {
			return err
		}
		if last {
			return ErrLastTeam
		}
		if _, err := tx.Exec(ctx, "UPDATE pronto_users SET disabled_at = coalesce(disabled_at, now()) WHERE id = $1", id); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, id); err != nil {
			return err
		}
		return voidLinks(ctx, tx, id)
	})
}

// RemoveFromAccount takes one business away from a person.
func (p *Postgres) RemoveFromAccount(ctx context.Context, id, account int64) error {
	tag, err := p.Pool.Exec(ctx, "DELETE FROM pronto_user_accounts WHERE user_id = $1 AND account_id = $2", id, account)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return mapErr(err)
}

// NewSession signs a person in, while they are active and their password is
// still the one that was checked. FOR SHARE waits for a change to the person
// that is under way, such as a reset, and then looks at the new row. Their
// expired sessions go with it, so the table does not only grow; the delete
// comes after the insert has the person's row, the lock order everywhere.
func (p *Postgres) NewSession(ctx context.Context, userID int64, passwordHash string, hash [32]byte, codeOK bool, maxAge time.Duration) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO pronto_sessions (token_hash, user_id, code_ok, expires_at)
			SELECT $2, id, $3, now() + make_interval(secs => $4)
			FROM pronto_users
			WHERE id = $1 AND disabled_at IS NULL AND password_hash <> '' AND password_hash = $5
			FOR SHARE`,
			userID, hash[:], codeOK, maxAge.Seconds(), passwordHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(ctx, "DELETE FROM pronto_sessions WHERE user_id = $1 AND expires_at < now()", userID)
		return err
	})
}

// PeekSession implements Store.
func (p *Postgres) PeekSession(ctx context.Context, hash [32]byte, now time.Time) (Session, error) {
	s, _, err := p.readSession(ctx, hash, now)
	return s, err
}

// readSession reads the person afresh on every call, so disabling them or
// taking a business away works on their next request. seen is when the session
// was last used.
func (p *Postgres) readSession(ctx context.Context, hash [32]byte, now time.Time) (s Session, seen time.Time, err error) {
	var disabled bool
	var created, expires time.Time
	person, err := scanPerson(p.Pool.QueryRow(ctx, selectPerson+`,
		u.disabled_at IS NOT NULL, s.code_ok, s.created_at, s.last_seen_at, s.expires_at
		FROM pronto_sessions s JOIN pronto_users u ON u.id = s.user_id
		WHERE s.token_hash = $1`, hash[:]), &disabled, &s.CodeOK, &created, &seen, &expires)
	if err != nil {
		return Session{}, seen, err
	}
	idle, age := sessionLimits(person.Role)
	if !s.CodeOK {
		age = CodeStepLimit
	}
	if disabled || now.After(expires) || now.Sub(seen) > idle || now.Sub(created) > age {
		return Session{}, seen, ErrNotFound
	}
	s.Person = person
	return s, seen, nil
}

// Session implements Store.
func (p *Postgres) Session(ctx context.Context, hash [32]byte, now time.Time) (Session, error) {
	s, seen, err := p.readSession(ctx, hash, now)
	if err != nil {
		return Session{}, err
	}
	// A session still waiting for its code proves only the password, so it
	// must not show the person as having been here.
	if s.CodeOK && now.Sub(seen) >= lastSeenEvery {
		// The person's row first, as everywhere: the other order can deadlock
		// with a transaction that is signing them out.
		tag, err := p.Pool.Exec(ctx, `
			WITH u AS (UPDATE pronto_users SET last_seen_at = $2 WHERE id = $3 RETURNING id)
			UPDATE pronto_sessions s SET last_seen_at = $2 FROM u WHERE s.token_hash = $1 AND s.user_id = u.id`,
			hash[:], now, s.Person.ID)
		if err != nil {
			return Session{}, mapErr(err)
		}
		// The session was ended between the read and here.
		if tag.RowsAffected() == 0 {
			return Session{}, ErrNotFound
		}
	}
	return s, nil
}

// sessionLimits gives a role's idle limit and maximum age. Only the two
// client roles get the longer ones.
func sessionLimits(role Role) (idle, age time.Duration) {
	if role == RoleOwner || role == RoleStaff {
		return ClientIdleLimit, ClientMaxAge
	}
	return TeamIdleLimit, TeamMaxAge
}

// UpgradeSession passes the code step. The new token means one that was seen
// before the code is worth nothing after it.
func (p *Postgres) UpgradeSession(ctx context.Context, old, new [32]byte, now time.Time) error {
	ok, err := p.changed(ctx, `
		UPDATE pronto_sessions s SET token_hash = $2, code_ok = true, created_at = $3, last_seen_at = $3,
			expires_at = $3 + make_interval(secs => CASE WHEN u.role IN ('client_owner', 'client_staff') THEN $5::float8 ELSE $6::float8 END)
		FROM pronto_users u
		WHERE s.token_hash = $1 AND u.id = s.user_id AND u.disabled_at IS NULL
			AND NOT s.code_ok AND s.created_at >= $4 AND s.expires_at >= $3`,
		old[:], new[:], now, now.Add(-CodeStepLimit), ClientMaxAge.Seconds(), TeamMaxAge.Seconds())
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// EndSession signs one browser out. An unknown session is already out.
func (p *Postgres) EndSession(ctx context.Context, hash [32]byte) error {
	_, err := p.Pool.Exec(ctx, "DELETE FROM pronto_sessions WHERE token_hash = $1", hash[:])
	return mapErr(err)
}

// CountCodeTry adds one try at the second step and returns the total.
func (p *Postgres) CountCodeTry(ctx context.Context, hash [32]byte) (tries int, err error) {
	err = p.Pool.QueryRow(ctx, "UPDATE pronto_sessions SET code_tries = code_tries + 1 WHERE token_hash = $1 RETURNING code_tries", hash[:]).Scan(&tries)
	return tries, mapErr(err)
}

// NewLink stores a link in place of the earlier unused ones of its kind.
func (p *Postgres) NewLink(ctx context.Context, userID int64, kind string, hash [32]byte, by string, ttl time.Duration) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		disabled, err := lockPerson(ctx, tx, userID)
		if err != nil {
			return err
		}
		if disabled {
			return ErrNotFound
		}
		return replaceLink(ctx, tx, userID, kind, hash, by, ttl)
	})
}

// replaceLink voids the person's unused links of the kind and stores a new one,
// and drops their expired ones (an unknown link answers the same). The caller
// holds the lock on the person.
func replaceLink(ctx context.Context, tx pgx.Tx, userID int64, kind string, hash [32]byte, by string, ttl time.Duration) error {
	if _, err := tx.Exec(ctx, "DELETE FROM pronto_links WHERE user_id = $1 AND expires_at <= now()", userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE pronto_links SET used_at = now() WHERE user_id = $1 AND kind = $2 AND used_at IS NULL", userID, kind); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO pronto_links (token_hash, user_id, kind, created_by, expires_at)
		VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5))`,
		hash[:], userID, kind, by, ttl.Seconds())
	return err
}

// NewInviteLink replaces the invitation of someone without a password.
func (p *Postgres) NewInviteLink(ctx context.Context, userID int64, hash [32]byte, by string, ttl time.Duration) (Person, error) {
	var person Person
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		disabled, err := lockPerson(ctx, tx, userID)
		if err != nil {
			return err
		}
		if disabled {
			return ErrNotFound
		}
		var set bool
		if err := tx.QueryRow(ctx, "SELECT password_hash <> '' FROM pronto_users WHERE id = $1", userID).Scan(&set); err != nil {
			return err
		}
		if set {
			return ErrHasPassword
		}
		if err := replaceLink(ctx, tx, userID, LinkInvite, hash, by, ttl); err != nil {
			return err
		}
		person, err = personByID(ctx, tx, userID)
		return err
	})
	if err != nil {
		return Person{}, err
	}
	return person, nil
}

// querier is what a pool and a transaction share.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// readLink returns whose link it is, or why it cannot be used.
func readLink(ctx context.Context, q querier, hash [32]byte) (Person, string, error) {
	var kind string
	var dead, used bool
	person, err := scanPerson(q.QueryRow(ctx, selectPerson+`,
		l.kind, l.expires_at <= now() OR u.disabled_at IS NOT NULL, l.used_at IS NOT NULL
		FROM pronto_links l JOIN pronto_users u ON u.id = l.user_id
		WHERE l.token_hash = $1`, hash[:]), &kind, &dead, &used)
	switch {
	case err != nil:
		return Person{}, "", err
	case dead:
		return Person{}, "", ErrNotFound
	case used:
		return Person{}, "", ErrLinkUsed
	}
	return person, kind, nil
}

// Link reads a link without using it.
func (p *Postgres) Link(ctx context.Context, hash [32]byte) (Person, string, error) {
	return readLink(ctx, p.Pool, hash)
}

// UseLink spends a link on a name and a new password.
func (p *Postgres) UseLink(ctx context.Context, hash [32]byte, name, passwordHash string) (Person, error) {
	// An empty hash means "no password set".
	if passwordHash == "" {
		return Person{}, ErrInvalid
	}
	var person Person
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `
			SELECT u.id FROM pronto_links l JOIN pronto_users u ON u.id = l.user_id
			WHERE l.token_hash = $1 FOR UPDATE OF u`, hash[:]).Scan(&id)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE pronto_links l SET used_at = now() FROM pronto_users u
			WHERE l.token_hash = $1 AND l.used_at IS NULL AND l.expires_at > now()
				AND u.id = l.user_id AND u.disabled_at IS NULL`, hash[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if _, _, err := readLink(ctx, tx, hash); err != nil {
				return err
			}
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, "UPDATE pronto_users SET password_hash = $2, name = $3 WHERE id = $1", id, passwordHash, name); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, id); err != nil {
			return err
		}
		if err := voidLinks(ctx, tx, id); err != nil {
			return err
		}
		person, err = personByID(ctx, tx, id)
		return err
	})
	if err != nil {
		return Person{}, err
	}
	return person, nil
}

// SetName implements Store.
func (p *Postgres) SetName(ctx context.Context, id int64, name string) error {
	ok, err := p.changed(ctx, "UPDATE pronto_users SET name = $2 WHERE id = $1 AND disabled_at IS NULL", id, name)
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// SaveTOTP stores a secret while none is confirmed.
func (p *Postgres) SaveTOTP(ctx context.Context, id int64, sealed []byte) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE pronto_users SET totp_secret = $2, totp_last_step = 0 WHERE id = $1 AND totp_confirmed_at IS NULL", id, sealed)
		if err != nil || tag.RowsAffected() == 1 {
			return err
		}
		if _, err := lockPerson(ctx, tx, id); err != nil {
			return err
		}
		return ErrCodeAlreadySet
	})
}

// ConfirmTOTP turns the waiting secret into the person's code.
func (p *Postgres) ConfirmTOTP(ctx context.Context, id int64, sealed []byte, step int64) (bool, error) {
	return p.changed(ctx, `UPDATE pronto_users SET totp_confirmed_at = now(), totp_last_step = $2
		WHERE id = $1 AND totp_confirmed_at IS NULL AND totp_secret = $3`, id, step, sealed)
}

// TOTP returns the sealed secret, confirmed or not; Person.HasCode tells which.
func (p *Postgres) TOTP(ctx context.Context, id int64) (sealed []byte, lastStep int64, err error) {
	err = p.Pool.QueryRow(ctx, "SELECT totp_secret, totp_last_step FROM pronto_users WHERE id = $1 AND totp_secret IS NOT NULL", id).Scan(&sealed, &lastStep)
	return sealed, lastStep, mapErr(err)
}

// AcceptTOTPStep spends a time step; a later one only.
func (p *Postgres) AcceptTOTPStep(ctx context.Context, id, step int64) (bool, error) {
	return p.changed(ctx, "UPDATE pronto_users SET totp_last_step = $2 WHERE id = $1 AND totp_last_step < $2", id, step)
}

// changed runs a conditional update and reports whether it applied.
func (p *Postgres) changed(ctx context.Context, sql string, args ...any) (bool, error) {
	tag, err := p.Pool.Exec(ctx, sql, args...)
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() == 1, nil
}

// SaveBackupCodes replaces the person's backup codes.
func (p *Postgres) SaveBackupCodes(ctx context.Context, id int64, hashes [][32]byte) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockPerson(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM pronto_backup_codes WHERE user_id = $1", id); err != nil {
			return err
		}
		for _, hash := range hashes {
			if _, err := tx.Exec(ctx, "INSERT INTO pronto_backup_codes (user_id, code_hash) VALUES ($1, $2)", id, hash[:]); err != nil {
				return err
			}
		}
		return nil
	})
}

// UseBackupCode spends one of the person's codes.
func (p *Postgres) UseBackupCode(ctx context.Context, id int64, hash [32]byte) (bool, error) {
	return p.changed(ctx, "UPDATE pronto_backup_codes SET used_at = now() WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL", id, hash[:])
}

// ClearCode is for a lost phone: the person sets a code up again.
func (p *Postgres) ClearCode(ctx context.Context, id int64) error {
	return p.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockPerson(ctx, tx, id); err != nil {
			return err
		}
		if err := dropCode(ctx, tx, id); err != nil {
			return err
		}
		return endSessions(ctx, tx, id)
	})
}
