package people

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests: need TEST_DATABASE_URL (a scratch database with
// pgvector). They drop and recreate the people tables. The inventory tables go
// too: replaying the schema from the start needs them gone.
func openDB(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS pronto_chatwoot_members, pronto_chatwoot_users, pronto_backup_codes, pronto_links, pronto_sessions, pronto_user_accounts, pronto_users, conversation_items, inventory_events, inventory_price_proposals, inventory_items, inventory_collections, conversation_plots, plot_events, price_proposals, plots, plot_projects, kb_schema_version"); err != nil {
		t.Fatal(err)
	}
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return &Postgres{Pool: pool}
}

const by = "team@example.com"

func invite(t *testing.T, db *Postgres, email string, role Role, account int64) Person {
	t.Helper()
	p, err := db.Invite(context.Background(), email, role, account, by)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// link gives the person a new one-time link and returns its hash.
func link(t *testing.T, db *Postgres, id int64, kind, token string) [32]byte {
	t.Helper()
	hash := HashToken(token)
	if err := db.NewLink(context.Background(), id, kind, hash, by, time.Hour); err != nil {
		t.Fatal(err)
	}
	return hash
}

// activate sets the person's password through an invite link.
func activate(t *testing.T, db *Postgres, id int64) {
	t.Helper()
	token, _ := NewToken() // a person may be activated twice
	hash := link(t, db, id, LinkInvite, token)
	if _, err := db.UseLink(context.Background(), hash, "Mali", "stored-hash"); err != nil {
		t.Fatal(err)
	}
}

func signIn(t *testing.T, db *Postgres, id int64, token string) [32]byte {
	t.Helper()
	hash := HashToken(token)
	if err := db.NewSession(context.Background(), id, password(t, db, id), hash, true, TeamMaxAge); err != nil {
		t.Fatal(err)
	}
	return hash
}

// password returns the person's stored hash, setting one if there is none.
func password(t *testing.T, db *Postgres, id int64) (hash string) {
	t.Helper()
	err := db.Pool.QueryRow(context.Background(), "UPDATE pronto_users SET password_hash = coalesce(nullif(password_hash, ''), 'stored-hash') WHERE id = $1 RETURNING password_hash", id).Scan(&hash)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

// waitForLock returns once some statement is waiting for a row.
func waitForLock(t *testing.T, db *Postgres) {
	t.Helper()
	for waiting, deadline := 0, time.Now().Add(5*time.Second); waiting == 0; {
		err := db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)
		if err != nil || time.Now().After(deadline) {
			t.Fatal("nothing waited for the row:", err)
		}
	}
}

// snapshot is everything stored about people, to prove a refused request
// changed nothing.
func snapshot(t *testing.T, db *Postgres) string {
	t.Helper()
	var out strings.Builder
	for _, table := range []string{"pronto_users", "pronto_user_accounts", "pronto_sessions", "pronto_links", "pronto_backup_codes"} {
		var rows string
		err := db.Pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(t::text, E'\n' ORDER BY t::text), '') FROM `+table+` t`).Scan(&rows)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&out, "%s:\n%s\n", table, rows)
	}
	return out.String()
}

// both runs fn twice at the same moment and returns the two errors.
func both(fn func(i int) error) [2]error {
	var errs [2]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range errs {
		wg.Go(func() {
			<-start
			errs[i] = fn(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

func TestPerson_MayUse(t *testing.T) {
	team := Person{Role: RoleTeam, Active: true}
	owner := Person{Role: RoleOwner, Accounts: []int64{1, 3}, Active: true}
	staff := Person{Role: RoleStaff, Accounts: []int64{2}, Active: true}
	disabledTeam := Person{Role: RoleTeam}
	disabledOwner := Person{Role: RoleOwner, Accounts: []int64{1}}
	for _, c := range []struct {
		name    string
		person  Person
		account int64
		want    bool
	}{
		{"team, any business", team, 99, true},
		{"team, no business", team, 0, false},
		{"team, negative", team, -1, false},
		{"owner, listed", owner, 3, true},
		{"owner, not listed", owner, 2, false},
		{"staff, listed", staff, 2, true},
		{"staff, not listed", staff, 1, false},
		{"disabled team", disabledTeam, 1, false},
		{"disabled owner", disabledOwner, 1, false},
		{"nobody", Person{}, 1, false},
	} {
		// Act
		got := c.person.MayUse(c.account)

		// Assert
		if got != c.want {
			t.Errorf("%s: MayUse(%d) = %v, want %v", c.name, c.account, got, c.want)
		}
	}
}

func TestInvite(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()

	// Act
	first := invite(t, db, "  Staff@Example.com ", RoleStaff, 1)
	second := invite(t, db, "staff@example.com", RoleStaff, 2)
	again := invite(t, db, "staff@example.com", RoleStaff, 2)
	boss := invite(t, db, "boss@example.com", RoleTeam, 7)

	// Assert
	if first.ID == 0 || first.Email != "staff@example.com" || first.Role != RoleStaff || first.Active || first.HasCode || !first.LastSeen.IsZero() || !slices.Equal(first.Accounts, []int64{1}) {
		t.Fatalf("new person %+v", first)
	}
	if second.ID != first.ID || !slices.Equal(second.Accounts, []int64{1, 2}) || !reflect.DeepEqual(again, second) {
		t.Fatalf("second business %+v, again %+v", second, again)
	}
	if boss.Role != RoleTeam || len(boss.Accounts) != 0 {
		t.Fatalf("team person %+v", boss)
	}
	var creator string
	if err := db.Pool.QueryRow(ctx, "SELECT created_by FROM pronto_users WHERE id = $1", first.ID).Scan(&creator); err != nil || creator != by {
		t.Fatalf("created_by %q, %v", creator, err)
	}
}

func TestInvite_Refused(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	invite(t, db, "staff@example.com", RoleStaff, 1)
	gone := invite(t, db, "gone@example.com", RoleOwner, 1)
	if err := db.Disable(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, db)
	for _, c := range []struct {
		name, email string
		role        Role
		account     int64
		want        error
	}{
		{"staff as team", "staff@example.com", RoleTeam, 0, ErrRoleConflict},
		{"staff as owner", "staff@example.com", RoleOwner, 2, ErrRoleConflict},
		{"disabled, other role", "gone@example.com", RoleStaff, 1, ErrRoleConflict},
		{"unknown role", "new@example.com", Role("admin"), 1, ErrInvalid},
		{"client with no business", "new@example.com", RoleStaff, 0, ErrInvalid},
		{"not an email", "nobody", RoleStaff, 1, ErrInvalid},
		{"zero byte", "a\x00@example.com", RoleStaff, 1, ErrInvalid},
		{"too long", strings.Repeat("a", 320) + "@example.com", RoleStaff, 1, ErrInvalid},
	} {
		// Act
		_, err := db.Invite(ctx, c.email, c.role, c.account, by)

		// Assert
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		} else if strings.Contains(err.Error(), "@") {
			t.Errorf("%s: error carries an email: %v", c.name, err)
		}
		if after := snapshot(t, db); after != before {
			t.Fatalf("%s changed the database:\n%s", c.name, after)
		}
	}
}

func TestInvite_SameNewPersonTwiceAtOnce(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()

	// Act
	errs := both(func(i int) error {
		_, err := db.Invite(ctx, "owner@example.com", RoleOwner, int64(i+1), by)
		return err
	})
	p, _, err := db.ByEmail(ctx, "owner@example.com")

	// Assert
	if errs[0] != nil || errs[1] != nil || err != nil {
		t.Fatal(errs, err)
	}
	if !slices.Equal(p.Accounts, []int64{1, 2}) {
		t.Fatalf("accounts %v", p.Accounts)
	}
}

func TestInvite_DisabledPersonStartsAgain(t *testing.T) {
	db := openDB(t)
	// Arrange: a person with a password, a code, backup codes and an unused
	// link, then disabled.
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	activate(t, db, p.ID)
	if err := db.SaveTOTP(ctx, p.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ConfirmTOTP(ctx, p.ID, []byte("sealed"), 100); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := db.SaveBackupCodes(ctx, p.ID, [][32]byte{sha256.Sum256([]byte("c"))}); err != nil {
		t.Fatal(err)
	}
	session := signIn(t, db, p.ID, "s")
	old := link(t, db, p.ID, LinkReset, "old")
	if err := db.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	back := invite(t, db, "staff@example.com", RoleStaff, 1)
	_, password, err := db.ByEmail(ctx, "staff@example.com")
	_, _, errTOTP := db.TOTP(ctx, p.ID)
	usedCode, errCode := db.UseBackupCode(ctx, p.ID, sha256.Sum256([]byte("c")))
	_, errSession := db.Session(ctx, session, time.Now())
	_, errLink := db.UseLink(ctx, old, "Mali", "attacker-hash")

	// Assert
	if back.ID != p.ID || back.Active || back.HasCode || password != "" || err != nil {
		t.Fatalf("re-invited %+v password set=%v err=%v", back, password != "", err)
	}
	if !errors.Is(errTOTP, ErrNotFound) || usedCode || errCode != nil || !errors.Is(errSession, ErrNotFound) || !errors.Is(errLink, ErrLinkUsed) {
		t.Fatalf("totp=%v code=%v,%v session=%v link=%v", errTOTP, usedCode, errCode, errSession, errLink)
	}
	activate(t, db, p.ID)
}

func TestInvite_DisabledPersonLosesEarlierBusinesses(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	invite(t, db, "staff@example.com", RoleStaff, 2)
	if err := db.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	back := invite(t, db, "staff@example.com", RoleStaff, 3)

	// Assert
	if !slices.Equal(back.Accounts, []int64{3}) {
		t.Fatalf("accounts %v, want [3]", back.Accounts)
	}
}

func TestByEmail(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	activate(t, db, p.ID)

	// Act
	got, password, err := db.ByEmail(ctx, " OWNER@example.com")
	_, _, unknown := db.ByEmail(ctx, "nobody@example.com")
	_, _, garbage := db.ByEmail(ctx, "a\x00\xff@example.com")
	if err := db.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	off, offPassword, errOff := db.ByEmail(ctx, "owner@example.com")

	// Assert
	if err != nil || got.ID != p.ID || !got.Active || password != "stored-hash" {
		t.Fatalf("got %+v password=%q err=%v", got, password, err)
	}
	if !errors.Is(unknown, ErrNotFound) || !errors.Is(garbage, ErrNotFound) {
		t.Fatalf("unknown=%v garbage=%v", unknown, garbage)
	}
	if errOff != nil || off.Active || offPassword != "" {
		t.Fatalf("disabled %+v password set=%v err=%v", off, offPassword != "", errOff)
	}
}

func TestSession(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 4)
	activate(t, db, p.ID)
	hash := HashToken("half")
	if err := db.NewSession(ctx, p.ID, "stored-hash", hash, false, time.Hour); err != nil {
		t.Fatal(err)
	}

	// Act
	got, err := db.Session(ctx, hash, time.Now())
	one, err1 := db.CountCodeTry(ctx, hash)
	two, err2 := db.CountCodeTry(ctx, hash)
	_, unknown := db.Session(ctx, HashToken("other"), time.Now())
	_, unknownTry := db.CountCodeTry(ctx, HashToken("other"))
	_, past := db.Session(ctx, hash, time.Now().Add(CodeStepLimit+time.Minute))
	errEnd := db.EndSession(ctx, hash)
	_, ended := db.Session(ctx, hash, time.Now())

	// Assert
	if err != nil || got.CodeOK || got.Person.ID != p.ID || !got.Person.MayUse(4) || got.Person.MayUse(5) {
		t.Fatalf("session %+v err=%v", got, err)
	}
	if one != 1 || two != 2 || err1 != nil || err2 != nil {
		t.Fatalf("tries %d,%d %v,%v", one, two, err1, err2)
	}
	if !errors.Is(unknown, ErrNotFound) || !errors.Is(unknownTry, ErrNotFound) || !errors.Is(past, ErrNotFound) || errEnd != nil || !errors.Is(ended, ErrNotFound) {
		t.Fatalf("unknown=%v try=%v past=%v end=%v ended=%v", unknown, unknownTry, past, errEnd, ended)
	}
}

func TestSession_DisabledPersonIsRefusedAtOnce(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	other := invite(t, db, "other@example.com", RoleStaff, 1)
	hash, otherHash := signIn(t, db, p.ID, "s"), signIn(t, db, other.ID, "o")
	if _, err := db.Session(ctx, hash, time.Now()); err != nil {
		t.Fatal(err)
	}
	// The join alone must refuse, whether or not the session row was removed.
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_users SET disabled_at = now() WHERE id = $1", other.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	errDisable := db.Disable(ctx, p.ID)
	_, err := db.Session(ctx, hash, time.Now())
	_, otherErr := db.Session(ctx, otherHash, time.Now())
	newErr := db.NewSession(ctx, p.ID, "stored-hash", HashToken("late"), true, time.Hour)
	missing := db.Disable(ctx, 999)

	// Assert
	if errDisable != nil || !errors.Is(err, ErrNotFound) || !errors.Is(otherErr, ErrNotFound) || !errors.Is(newErr, ErrNotFound) || !errors.Is(missing, ErrNotFound) {
		t.Fatalf("disable=%v session=%v other=%v new=%v missing=%v", errDisable, err, otherErr, newErr, missing)
	}
}

func TestDisable_LeavesNoSessionOrLink(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	activate(t, db, p.ID)
	signIn(t, db, p.ID, "one")
	waiting(t, db, p.ID, "two")
	link(t, db, p.ID, LinkInvite, "i")
	link(t, db, p.ID, LinkReset, "r")

	// Act
	err := db.Disable(ctx, p.ID)

	// Assert
	var sessions, unused int
	if scanErr := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pronto_sessions WHERE user_id = $1),
		(SELECT count(*) FROM pronto_links WHERE user_id = $1 AND used_at IS NULL)`, p.ID).Scan(&sessions, &unused); err != nil || scanErr != nil || sessions != 0 || unused != 0 {
		t.Fatalf("sessions=%d unused links=%d %v %v", sessions, unused, err, scanErr)
	}
}

func TestSession_Expiry(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	staff := invite(t, db, "staff@example.com", RoleStaff, 1)
	owner := invite(t, db, "owner@example.com", RoleOwner, 1)
	team := invite(t, db, "team@example.com", RoleTeam, 0)
	const day = 24 * time.Hour
	now := time.Now().Truncate(time.Second)
	for i, c := range []struct {
		name      string
		id        int64
		age, idle time.Duration
		ok        bool
	}{
		{"staff idle inside", staff.ID, 8 * day, 7*day - time.Second, true},
		{"staff idle over", staff.ID, 8 * day, 7*day + time.Second, false},
		{"staff age inside", staff.ID, 30*day - time.Second, 0, true},
		{"staff age over", staff.ID, 30*day + time.Second, 0, false},
		{"owner idle inside", owner.ID, 8 * day, 7*day - time.Second, true},
		{"owner idle over", owner.ID, 8 * day, 7*day + time.Second, false},
		{"team idle inside", team.ID, day, 12*time.Hour - time.Second, true},
		{"team idle over", team.ID, day, 12*time.Hour + time.Second, false},
		{"team age inside", team.ID, 7*day - time.Second, 0, true},
		{"team age over", team.ID, 7*day + time.Second, 0, false},
	} {
		hash := signIn(t, db, c.id, fmt.Sprint("expiry", i))
		// expires_at is far off, so only the limit under test can refuse.
		if _, err := db.Pool.Exec(ctx, "UPDATE pronto_sessions SET created_at = $2, last_seen_at = $3, expires_at = $4 WHERE token_hash = $1",
			hash[:], now.Add(-c.age), now.Add(-c.idle), now.Add(365*day)); err != nil {
			t.Fatal(err)
		}

		// Act
		_, err := db.Session(ctx, hash, now)

		// Assert
		if c.ok && err != nil || !c.ok && !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestSession_LastSeenMovesOncePerMinute(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	hash := signIn(t, db, p.ID, "s")
	start := time.Now().Truncate(time.Second)
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_sessions SET last_seen_at = $1", start); err != nil {
		t.Fatal(err)
	}
	seen := func(at time.Time) (session time.Time, person time.Time) {
		t.Helper()
		if _, err := db.Session(ctx, hash, at); err != nil {
			t.Fatal(err)
		}
		var u *time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT s.last_seen_at, u.last_seen_at FROM pronto_sessions s JOIN pronto_users u ON u.id = s.user_id").Scan(&session, &u); err != nil {
			t.Fatal(err)
		}
		if u != nil {
			person = *u
		}
		return session, person
	}

	// Act
	early, earlyPerson := seen(start.Add(59 * time.Second))
	late, latePerson := seen(start.Add(time.Minute))

	// Assert
	if !early.Equal(start) || !earlyPerson.IsZero() {
		t.Fatalf("within a minute: session %v person %v", early, earlyPerson)
	}
	if want := start.Add(time.Minute); !late.Equal(want) || !latePerson.Equal(want) {
		t.Fatalf("after a minute: session %v person %v, want %v", late, latePerson, want)
	}
}

func TestPeekSession_IsNoUse(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	hash := signIn(t, db, p.ID, "s")
	start := time.Now().Truncate(time.Second)
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_sessions SET last_seen_at = $1, expires_at = $2", start, start.Add(ClientMaxAge)); err != nil {
		t.Fatal(err)
	}

	// Act: a page that nobody looks at asks for a week.
	var early error
	var got Session
	for at := time.Hour; at <= ClientIdleLimit; at += time.Hour {
		s, err := db.PeekSession(ctx, hash, start.Add(at))
		got, early = s, errors.Join(early, err)
	}
	_, idle := db.PeekSession(ctx, hash, start.Add(ClientIdleLimit+time.Second))
	_, used := db.Session(ctx, hash, start.Add(ClientIdleLimit+time.Second))
	var seen time.Time
	var person *time.Time
	if err := db.Pool.QueryRow(ctx, "SELECT s.last_seen_at, u.last_seen_at FROM pronto_sessions s JOIN pronto_users u ON u.id = s.user_id").Scan(&seen, &person); err != nil {
		t.Fatal(err)
	}

	// Assert
	if early != nil || got.Person.ID != p.ID || !got.CodeOK {
		t.Fatalf("before the limit: %+v %v", got, early)
	}
	if !errors.Is(idle, ErrNotFound) || !errors.Is(used, ErrNotFound) || !seen.Equal(start) || person != nil {
		t.Fatalf("at the limit: peek %v, session %v, last seen %v and %v", idle, used, seen, person)
	}
}

func TestPeekSession_RefusesWhatSessionRefuses(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	hash := signIn(t, db, p.ID, "s")

	// Act
	_, unknown := db.PeekSession(ctx, HashToken("other"), time.Now())
	_, old := db.PeekSession(ctx, hash, time.Now().Add(ClientMaxAge+time.Hour))
	if err := db.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	_, disabled := db.PeekSession(ctx, hash, time.Now())
	other := invite(t, db, "other@example.com", RoleStaff, 1)
	out := signIn(t, db, other.ID, "o")
	_, before := db.PeekSession(ctx, out, time.Now())
	if err := db.EndSession(ctx, out); err != nil {
		t.Fatal(err)
	}
	_, signedOut := db.PeekSession(ctx, out, time.Now())

	// Assert
	if before != nil {
		t.Errorf("before signing out: %v", before)
	}
	for name, err := range map[string]error{"unknown": unknown, "too old": old, "disabled": disabled, "signed out": signedOut} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestList_LastSeen(t *testing.T) {
	db := openDB(t)
	// Arrange: one never signed in, one signed in but not yet counted on the
	// person's row, and one with two sessions.
	ctx := context.Background()
	invite(t, db, "a@example.com", RoleStaff, 1)
	fresh := invite(t, db, "b@example.com", RoleStaff, 1)
	twice := invite(t, db, "c@example.com", RoleStaff, 1)
	activate(t, db, fresh.ID)
	activate(t, db, twice.ID)
	signIn(t, db, fresh.ID, "f")
	signIn(t, db, twice.ID, "one")
	newest := time.Now().Add(time.Hour).Truncate(time.Second)
	later := signIn(t, db, twice.ID, "two")
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_sessions SET last_seen_at = $1 WHERE token_hash = $2", newest, later[:]); err != nil {
		t.Fatal(err)
	}

	// Act
	got, err := db.List(ctx, 1)

	// Assert
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	if !got[0].LastSeen.IsZero() || got[1].LastSeen.IsZero() || !got[2].LastSeen.Equal(newest) {
		t.Fatalf("last seen %v, %v, %v", got[0].LastSeen, got[1].LastSeen, got[2].LastSeen)
	}
}

func TestNewInviteLink(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	waiting := invite(t, db, "waiting@example.com", RoleStaff, 1)
	active := invite(t, db, "active@example.com", RoleStaff, 1)
	activate(t, db, active.ID)
	off := invite(t, db, "off@example.com", RoleStaff, 1)
	if err := db.Disable(ctx, off.ID); err != nil {
		t.Fatal(err)
	}
	old := link(t, db, waiting.ID, LinkInvite, "old")
	links := func(id int64) (n int) {
		t.Helper()
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM pronto_links WHERE user_id = $1 AND used_at IS NULL", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Act
	got, err := db.NewInviteLink(ctx, waiting.ID, HashToken("new"), by, time.Hour)
	_, errActive := db.NewInviteLink(ctx, active.ID, HashToken("a"), by, time.Hour)
	_, errOff := db.NewInviteLink(ctx, off.ID, HashToken("b"), by, time.Hour)
	_, errNone := db.NewInviteLink(ctx, 999, HashToken("c"), by, time.Hour)

	// Assert: the new link replaces the old one; the others get none, and the
	// disabled person stays disabled.
	if err != nil || got.Email != "waiting@example.com" || got.Role != RoleStaff || links(waiting.ID) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := db.Link(ctx, old); !errors.Is(err, ErrLinkUsed) {
		t.Fatalf("old link: %v", err)
	}
	if !errors.Is(errActive, ErrHasPassword) || !errors.Is(errOff, ErrNotFound) || !errors.Is(errNone, ErrNotFound) {
		t.Fatalf("active %v, disabled %v, unknown %v", errActive, errOff, errNone)
	}
	var disabled bool
	if err := db.Pool.QueryRow(ctx, "SELECT disabled_at IS NOT NULL FROM pronto_users WHERE id = $1", off.ID).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if !disabled || links(off.ID) != 0 || links(active.ID) != 0 {
		t.Fatalf("disabled %v, links %d and %d", disabled, links(off.ID), links(active.ID))
	}
}

func TestSession_DoesNotDeadlockWithSigningOut(t *testing.T) {
	db := openDB(t)
	// Arrange: a change to the person is under way, holding their row as
	// Disable, ClearCode and UseLink do.
	ctx := context.Background()
	p := invite(t, db, "staff@example.com", RoleStaff, 1)
	hash := signIn(t, db, p.ID, "s")
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, "SELECT 1 FROM pronto_users WHERE id = $1 FOR UPDATE", p.ID); err != nil {
		t.Fatal(err)
	}
	read := make(chan error, 1)
	go func() {
		_, err := db.Session(ctx, hash, time.Now().Add(2*time.Minute))
		read <- err
	}()
	waitForLock(t, db)

	// Act: now the change signs the person out.
	_, errDelete := tx.Exec(ctx, "DELETE FROM pronto_sessions WHERE user_id = $1", p.ID)
	errCommit := tx.Commit(ctx)
	errRead := <-read

	// Assert: a deadlock would be another error; the session that was ended
	// meanwhile is no longer good.
	if errDelete != nil || errCommit != nil || !errors.Is(errRead, ErrNotFound) {
		t.Fatalf("delete=%v commit=%v session=%v", errDelete, errCommit, errRead)
	}
}

func TestNewSession_NeedsTheCurrentPassword(t *testing.T) {
	db := openDB(t)
	// Arrange: the old password was checked, then a reset changed it.
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	activate(t, db, p.ID)
	old := password(t, db, p.ID)
	if _, err := db.UseLink(ctx, link(t, db, p.ID, LinkReset, "r"), "Mali", "new-hash"); err != nil {
		t.Fatal(err)
	}
	pending := invite(t, db, "pending@example.com", RoleOwner, 1)
	before := snapshot(t, db)

	// Act
	errOld := db.NewSession(ctx, p.ID, old, HashToken("old"), true, time.Hour)
	errNone := db.NewSession(ctx, pending.ID, "", HashToken("none"), true, time.Hour)
	after := snapshot(t, db)
	errNew := db.NewSession(ctx, p.ID, "new-hash", HashToken("new"), true, time.Hour)

	// Assert
	if !errors.Is(errOld, ErrNotFound) || !errors.Is(errNone, ErrNotFound) || after != before {
		t.Fatalf("old=%v none=%v changed=%v", errOld, errNone, after != before)
	}
	if errNew != nil {
		t.Fatal(errNew)
	}
}

func TestNewSession_WaitsForAResetUnderWay(t *testing.T) {
	db := openDB(t)
	// Arrange: a reset holds the person's row and has not committed yet.
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	activate(t, db, p.ID)
	old := password(t, db, p.ID)
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if _, err := tx.Exec(ctx, "SELECT 1 FROM pronto_users WHERE id = $1 FOR UPDATE", p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "UPDATE pronto_users SET password_hash = 'new-hash' WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
	signedIn := make(chan error, 1)
	go func() { signedIn <- db.NewSession(ctx, p.ID, old, HashToken("s"), true, time.Hour) }()
	waitForLock(t, db)

	// Act
	errCommit := tx.Commit(ctx)
	errSession := <-signedIn

	// Assert
	var sessions int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM pronto_sessions").Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if errCommit != nil || !errors.Is(errSession, ErrNotFound) || sessions != 0 {
		t.Fatalf("commit=%v session=%v rows=%d", errCommit, errSession, sessions)
	}
}

// waiting signs a person in as far as the password step.
func waiting(t *testing.T, db *Postgres, id int64, token string) [32]byte {
	t.Helper()
	hash := HashToken(token)
	if err := db.NewSession(context.Background(), id, password(t, db, id), hash, false, TeamMaxAge); err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestUpgradeSession_Once(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	old := waiting(t, db, p.ID, "old")
	now := time.Now().Add(time.Minute).Truncate(time.Second)
	fresh := [2][32]byte{HashToken("new-0"), HashToken("new-1")}

	// Act
	errs := both(func(i int) error { return db.UpgradeSession(ctx, old, fresh[i], now) })

	// Assert
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], ErrNotFound) {
		t.Fatal(errs)
	}
	got, err := db.Session(ctx, fresh[winner], now)
	if err != nil || !got.CodeOK || got.Person.ID != p.ID {
		t.Fatalf("new session %+v %v", got, err)
	}
	if _, err := db.Session(ctx, old, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old token: %v", err)
	}
	var created, seen, expires time.Time
	if err := db.Pool.QueryRow(ctx, "SELECT created_at, last_seen_at, expires_at FROM pronto_sessions").Scan(&created, &seen, &expires); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(now) || !seen.Equal(now) || !expires.Equal(now.Add(ClientMaxAge)) {
		t.Fatalf("created %v seen %v expires %v, now %v", created, seen, expires, now)
	}
}

func TestUpgradeSession_TeamMaxAge(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "team@example.com", RoleTeam, 0)
	old := waiting(t, db, p.ID, "old")
	now := time.Now().Add(time.Minute).Truncate(time.Second)

	// Act
	err := db.UpgradeSession(ctx, old, HashToken("new"), now)

	// Assert
	var expires time.Time
	if scanErr := db.Pool.QueryRow(ctx, "SELECT expires_at FROM pronto_sessions").Scan(&expires); err != nil || scanErr != nil || !expires.Equal(now.Add(TeamMaxAge)) {
		t.Fatalf("expires %v, want %v: %v %v", expires, now.Add(TeamMaxAge), err, scanErr)
	}
}

func TestUpgradeSession_Refused(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	team := invite(t, db, "team@example.com", RoleTeam, 0)
	reset := invite(t, db, "reset@example.com", RoleOwner, 1)
	ended := waiting(t, db, reset.ID, "ended")
	if _, err := db.UseLink(ctx, link(t, db, reset.ID, LinkReset, "r"), "Mali", "new-hash"); err != nil {
		t.Fatal(err)
	}
	done := signIn(t, db, team.ID, "done")
	off := invite(t, db, "off@example.com", RoleStaff, 1)
	disabled := waiting(t, db, off.ID, "disabled")
	// The session row stays, so the person's state alone must refuse.
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_users SET disabled_at = now() WHERE id = $1", off.ID); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, db)
	for name, old := range map[string][32]byte{"ended by a reset": ended, "code already passed": done, "disabled person": disabled, "unknown": HashToken("unknown")} {
		// Act
		err := db.UpgradeSession(ctx, old, HashToken("new"), time.Now())

		// Assert
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
		if after := snapshot(t, db); after != before {
			t.Fatalf("%s changed the database:\n%s", name, after)
		}
	}
}

func TestSession_WaitingForTheCodeIsShort(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "team@example.com", RoleTeam, 0)
	hash := waiting(t, db, p.ID, "w")
	now := time.Now().Truncate(time.Second)
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_sessions SET created_at = $1, last_seen_at = $2", now.Add(-CodeStepLimit), now); err != nil {
		t.Fatal(err)
	}
	late := now.Add(time.Second)

	// Act
	_, inside := db.Session(ctx, hash, now)
	_, over := db.Session(ctx, hash, late)
	overUpgrade := db.UpgradeSession(ctx, hash, HashToken("new"), late)
	insideUpgrade := db.UpgradeSession(ctx, hash, HashToken("new"), now)

	// Assert
	if CodeStepLimit != 10*time.Minute {
		t.Fatalf("limit %v", CodeStepLimit)
	}
	if inside != nil || !errors.Is(over, ErrNotFound) || !errors.Is(overUpgrade, ErrNotFound) || insideUpgrade != nil {
		t.Fatalf("inside=%v over=%v upgrade over=%v inside=%v", inside, over, overUpgrade, insideUpgrade)
	}
}

func TestUseLink_Once(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	hash := link(t, db, p.ID, LinkInvite, "l")
	read, kind, err := db.Link(ctx, hash)
	if err != nil || read.ID != p.ID || kind != LinkInvite {
		t.Fatal(read, kind, err)
	}

	// Act
	var people [2]Person
	errs := both(func(i int) (err error) {
		people[i], err = db.UseLink(ctx, hash, "Mali", fmt.Sprint("password-", i))
		return err
	})
	_, password, err := db.ByEmail(ctx, "owner@example.com")
	_, _, readUsed := db.Link(ctx, hash)

	// Assert
	winner := 0
	if errs[0] != nil {
		winner = 1
	}
	if errs[winner] != nil || !errors.Is(errs[1-winner], ErrLinkUsed) {
		t.Fatal(errs)
	}
	if err != nil || password != fmt.Sprint("password-", winner) || !people[winner].Active || people[winner].Name != "Mali" {
		t.Fatalf("winner %d, password %q, person %+v, %v", winner, password, people[winner], err)
	}
	if !errors.Is(readUsed, ErrLinkUsed) {
		t.Fatalf("reading a used link: %v", readUsed)
	}
}

func TestSetName_Stored(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	other := invite(t, db, "other@example.com", RoleOwner, 1)
	gone := invite(t, db, "gone@example.com", RoleOwner, 1)
	if err := db.Disable(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.SetName(ctx, p.ID, "มะลิ")
	before := snapshot(t, db)
	disabled, unknown := db.SetName(ctx, gone.ID, "Nok"), db.SetName(ctx, 999999, "Nok")
	after := snapshot(t, db)

	// Assert
	got, _, _ := db.ByEmail(ctx, "owner@example.com")
	same, _, _ := db.ByEmail(ctx, other.Email)
	if err != nil || got.Name != "มะลิ" || same.Name != "" {
		t.Fatalf("%v, %q, other person %q", err, got.Name, same.Name)
	}
	if !errors.Is(disabled, ErrNotFound) || !errors.Is(unknown, ErrNotFound) || before != after {
		t.Errorf("disabled %v, unknown %v, or a refusal changed something", disabled, unknown)
	}
}

func TestUseLink_Refused(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	expired := HashToken("expired")
	if err := db.NewLink(ctx, p.ID, LinkReset, expired, by, -time.Second); err != nil {
		t.Fatal(err)
	}
	voided := link(t, db, p.ID, LinkInvite, "first")
	link(t, db, p.ID, LinkInvite, "second")
	off := invite(t, db, "gone@example.com", RoleOwner, 1)
	disabled := link(t, db, off.ID, LinkInvite, "disabled")
	if _, err := db.Pool.Exec(ctx, "UPDATE pronto_users SET disabled_at = now() WHERE id = $1", off.ID); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, db)
	for _, c := range []struct {
		name     string
		hash     [32]byte
		password string
		want     error
	}{
		{"unknown", HashToken("unknown"), "h", ErrNotFound},
		{"expired", expired, "h", ErrNotFound},
		{"disabled person", disabled, "h", ErrNotFound},
		{"replaced by a newer link", voided, "h", ErrLinkUsed},
		{"no password", HashToken("second"), "", ErrInvalid},
	} {
		// Act
		_, err := db.UseLink(ctx, c.hash, "Mali", c.password)
		_, _, readErr := db.Link(ctx, c.hash)

		// Assert
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if c.password != "" && !errors.Is(readErr, c.want) {
			t.Errorf("%s, reading: %v, want %v", c.name, readErr, c.want)
		}
		if after := snapshot(t, db); after != before {
			t.Fatalf("%s changed the database:\n%s", c.name, after)
		}
	}
}

func TestNewLink(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	inviteHash := link(t, db, p.ID, LinkInvite, "i")

	// Act: a link of the other kind leaves the invite alone.
	resetHash := link(t, db, p.ID, LinkReset, "r")
	_, _, errInvite := db.Link(ctx, inviteHash)
	_, errUse := db.UseLink(ctx, resetHash, "Mali", "h")
	_, _, errAfter := db.Link(ctx, inviteHash)
	unknown := db.NewLink(ctx, 999, LinkReset, HashToken("x"), by, time.Hour)
	badKind := db.NewLink(ctx, p.ID, "magic", HashToken("y"), by, time.Hour)
	if err := db.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	disabled := db.NewLink(ctx, p.ID, LinkReset, HashToken("z"), by, time.Hour)

	// Assert
	if errInvite != nil || errUse != nil {
		t.Fatal(errInvite, errUse)
	}
	// Once a password is set, no older link may set another.
	if !errors.Is(errAfter, ErrLinkUsed) {
		t.Fatalf("invite after the reset was used: %v", errAfter)
	}
	if !errors.Is(unknown, ErrNotFound) || !errors.Is(badKind, ErrInvalid) || !errors.Is(disabled, ErrNotFound) {
		t.Fatalf("unknown=%v kind=%v disabled=%v", unknown, badKind, disabled)
	}
}

func TestUseLink_ResetEndsSessionsAndKeepsTheCode(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	other := invite(t, db, "other@example.com", RoleOwner, 1)
	activate(t, db, p.ID)
	if err := db.SaveTOTP(ctx, p.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ConfirmTOTP(ctx, p.ID, []byte("sealed"), 100); !ok || err != nil {
		t.Fatal(ok, err)
	}
	one, two := signIn(t, db, p.ID, "one"), signIn(t, db, p.ID, "two")
	kept := signIn(t, db, other.ID, "kept")

	// Act
	got, err := db.UseLink(ctx, link(t, db, p.ID, LinkReset, "r"), "Mali", "new-hash")
	_, err1 := db.Session(ctx, one, time.Now())
	_, err2 := db.Session(ctx, two, time.Now())
	_, errKept := db.Session(ctx, kept, time.Now())
	sealed, step, errTOTP := db.TOTP(ctx, p.ID)

	// Assert
	if err != nil || !got.HasCode || errTOTP != nil || string(sealed) != "sealed" || step != 100 {
		t.Fatalf("person %+v err=%v totp=%q %d %v", got, err, sealed, step, errTOTP)
	}
	if !errors.Is(err1, ErrNotFound) || !errors.Is(err2, ErrNotFound) || errKept != nil {
		t.Fatalf("sessions %v, %v, other person %v", err1, err2, errKept)
	}
}

func TestTOTP_ConfirmedCodeIsNeverReplaced(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	_, _, none := db.TOTP(ctx, p.ID)
	early, errEarly := db.ConfirmTOTP(ctx, p.ID, []byte("first"), 1)
	if err := db.SaveTOTP(ctx, p.ID, []byte("first")); err != nil {
		t.Fatal(err)
	}
	// Until it is confirmed, starting again is allowed.
	if err := db.SaveTOTP(ctx, p.ID, []byte("mine")); err != nil {
		t.Fatal(err)
	}
	unconfirmed, _, err := db.ByEmail(ctx, "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	var wins [2]bool
	errs := both(func(i int) (err error) {
		wins[i], err = db.ConfirmTOTP(ctx, p.ID, []byte("mine"), int64(100+i))
		return err
	})
	before := snapshot(t, db)
	saves := both(func(int) error { return db.SaveTOTP(ctx, p.ID, []byte("attacker")) })
	again, errAgain := db.ConfirmTOTP(ctx, p.ID, []byte("mine"), 500)
	missing := db.SaveTOTP(ctx, 999, []byte("x"))
	confirmed, _, err := db.ByEmail(ctx, "owner@example.com")

	// Assert
	if !errors.Is(none, ErrNotFound) || early || errEarly != nil || unconfirmed.HasCode {
		t.Fatalf("before: totp=%v confirm=%v,%v HasCode=%v", none, early, errEarly, unconfirmed.HasCode)
	}
	if errs[0] != nil || errs[1] != nil || wins[0] == wins[1] {
		t.Fatalf("confirm wins=%v errs=%v", wins, errs)
	}
	if !errors.Is(saves[0], ErrCodeAlreadySet) || !errors.Is(saves[1], ErrCodeAlreadySet) || again || errAgain != nil || !errors.Is(missing, ErrNotFound) {
		t.Fatalf("saves=%v again=%v,%v missing=%v", saves, again, errAgain, missing)
	}
	if after := snapshot(t, db); after != before {
		t.Fatalf("a refused request changed the database:\n%s", after)
	}
	sealed, step, errTOTP := db.TOTP(ctx, p.ID)
	winner := int64(100)
	if wins[1] {
		winner = 101
	}
	if errTOTP != nil || string(sealed) != "mine" || step != winner || err != nil || !confirmed.HasCode {
		t.Fatalf("totp=%q %d %v HasCode=%v %v", sealed, step, errTOTP, confirmed.HasCode, err)
	}
}

func TestConfirmTOTP_OnlyTheSecretThatWasChecked(t *testing.T) {
	db := openDB(t)
	// Arrange: the secret is swapped after the caller read it.
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	for _, sealed := range []string{"a", "b"} {
		if err := db.SaveTOTP(ctx, p.ID, []byte(sealed)); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, db)

	// Act
	ok, err := db.ConfirmTOTP(ctx, p.ID, []byte("a"), 100)

	// Assert
	if ok || err != nil {
		t.Fatalf("confirm = %v, %v", ok, err)
	}
	if after := snapshot(t, db); after != before {
		t.Fatalf("changed the database:\n%s", after)
	}
	got, _, err := db.ByEmail(ctx, "owner@example.com")
	if err != nil || got.HasCode {
		t.Fatalf("HasCode=%v %v", got.HasCode, err)
	}
}

func TestAcceptTOTPStep_Once(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	if err := db.SaveTOTP(ctx, p.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ConfirmTOTP(ctx, p.ID, []byte("sealed"), 100); !ok || err != nil {
		t.Fatal(ok, err)
	}

	// Act
	var wins [2]bool
	errs := both(func(i int) (err error) {
		wins[i], err = db.AcceptTOTPStep(ctx, p.ID, 101)
		return err
	})
	older, errOlder := db.AcceptTOTPStep(ctx, p.ID, 100)
	_, step, err := db.TOTP(ctx, p.ID)

	// Assert
	if errs[0] != nil || errs[1] != nil || wins[0] == wins[1] {
		t.Fatalf("wins=%v errs=%v", wins, errs)
	}
	if older || errOlder != nil || step != 101 || err != nil {
		t.Fatalf("older=%v,%v step=%d %v", older, errOlder, step, err)
	}
}

func TestBackupCodes_UseOnce(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	other := invite(t, db, "other@example.com", RoleOwner, 1)
	_, hashes := NewBackupCodes()
	if err := db.SaveBackupCodes(ctx, p.ID, hashes[:2]); err != nil {
		t.Fatal(err)
	}

	// Act
	others, errOther := db.UseBackupCode(ctx, other.ID, hashes[0])
	var wins [2]bool
	errs := both(func(i int) (err error) {
		wins[i], err = db.UseBackupCode(ctx, p.ID, hashes[0])
		return err
	})
	if err := db.SaveBackupCodes(ctx, p.ID, hashes[2:3]); err != nil {
		t.Fatal(err)
	}
	replaced, errReplaced := db.UseBackupCode(ctx, p.ID, hashes[1])
	fresh, errFresh := db.UseBackupCode(ctx, p.ID, hashes[2])
	missing := db.SaveBackupCodes(ctx, 999, hashes)

	// Assert
	if others || errOther != nil || errs[0] != nil || errs[1] != nil || wins[0] == wins[1] {
		t.Fatalf("other=%v,%v wins=%v errs=%v", others, errOther, wins, errs)
	}
	if replaced || errReplaced != nil || !fresh || errFresh != nil || !errors.Is(missing, ErrNotFound) {
		t.Fatalf("replaced=%v,%v fresh=%v,%v missing=%v", replaced, errReplaced, fresh, errFresh, missing)
	}
}

func TestClearCode(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := invite(t, db, "owner@example.com", RoleOwner, 1)
	activate(t, db, p.ID)
	if err := db.SaveTOTP(ctx, p.ID, []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ConfirmTOTP(ctx, p.ID, []byte("sealed"), 100); !ok || err != nil {
		t.Fatal(ok, err)
	}
	code := sha256.Sum256([]byte("c"))
	if err := db.SaveBackupCodes(ctx, p.ID, [][32]byte{code}); err != nil {
		t.Fatal(err)
	}
	session := signIn(t, db, p.ID, "s")

	// Act
	err := db.ClearCode(ctx, p.ID)
	missing := db.ClearCode(ctx, 999)
	got, password, errGet := db.ByEmail(ctx, "owner@example.com")
	_, _, errTOTP := db.TOTP(ctx, p.ID)
	used, errCode := db.UseBackupCode(ctx, p.ID, code)
	_, errSession := db.Session(ctx, session, time.Now())
	errSave := db.SaveTOTP(ctx, p.ID, []byte("new"))

	// Assert
	if err != nil || !errors.Is(missing, ErrNotFound) || errGet != nil || got.HasCode || !got.Active || password != "stored-hash" {
		t.Fatalf("clear=%v missing=%v person %+v %v", err, missing, got, errGet)
	}
	if !errors.Is(errTOTP, ErrNotFound) || used || errCode != nil || !errors.Is(errSession, ErrNotFound) || errSave != nil {
		t.Fatalf("totp=%v code=%v,%v session=%v save=%v", errTOTP, used, errCode, errSession, errSave)
	}
}

func TestList_OneBusiness(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	invite(t, db, "team@example.com", RoleTeam, 0)
	invite(t, db, "a-owner@example.com", RoleOwner, 1)
	invite(t, db, "b-owner@example.com", RoleOwner, 2)
	both1 := invite(t, db, "c-staff@example.com", RoleStaff, 1)
	invite(t, db, "c-staff@example.com", RoleStaff, 2)
	gone := invite(t, db, "gone@example.com", RoleStaff, 1)
	if err := db.Disable(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	emails := func(account int64) []string {
		t.Helper()
		list, err := db.List(ctx, account)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range list {
			out = append(out, p.Email)
		}
		return out
	}

	// Act
	one := emails(1)
	errRemove := db.RemoveFromAccount(ctx, both1.ID, 1)
	afterOne, two := emails(1), emails(2)
	again := db.RemoveFromAccount(ctx, both1.ID, 1)

	// Assert
	if want := []string{"a-owner@example.com", "c-staff@example.com", "team@example.com"}; !slices.Equal(one, want) {
		t.Fatalf("business 1: %v", one)
	}
	if errRemove != nil || !errors.Is(again, ErrNotFound) {
		t.Fatal(errRemove, again)
	}
	if want := []string{"a-owner@example.com", "team@example.com"}; !slices.Equal(afterOne, want) {
		t.Fatalf("business 1 after removal: %v", afterOne)
	}
	if want := []string{"b-owner@example.com", "c-staff@example.com", "team@example.com"}; !slices.Equal(two, want) {
		t.Fatalf("business 2: %v", two)
	}
}

func TestDisable_LastTeamPerson(t *testing.T) {
	db := openDB(t)
	// Arrange: one team person with a password, one only invited.
	ctx := context.Background()
	only := invite(t, db, "team@example.com", RoleTeam, 0)
	activate(t, db, only.ID)
	pending := invite(t, db, "pending@example.com", RoleTeam, 0)
	signIn(t, db, only.ID, "s")
	link(t, db, only.ID, LinkReset, "r")
	before := snapshot(t, db)

	// Act
	err := db.Disable(ctx, only.ID)
	after := snapshot(t, db)
	errPending := db.Disable(ctx, pending.ID)

	// Assert
	if !errors.Is(err, ErrLastTeam) || after != before {
		t.Fatalf("err=%v changed=%v", err, after != before)
	}
	if errPending != nil {
		t.Fatalf("an invited team person: %v", errPending)
	}
}

func TestDisable_TwoTeamPeopleAtOnce(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	var ids [2]int64
	for i := range ids {
		ids[i] = invite(t, db, fmt.Sprintf("team%d@example.com", i), RoleTeam, 0).ID
		activate(t, db, ids[i])
	}
	// One go can pass by luck, so the race is run several times.
	for range 20 {
		if _, err := db.Pool.Exec(ctx, "UPDATE pronto_users SET disabled_at = NULL"); err != nil {
			t.Fatal(err)
		}

		// Act
		errs := both(func(i int) error { return db.Disable(ctx, ids[i]) })

		// Assert
		refused := 0
		for _, err := range errs {
			if errors.Is(err, ErrLastTeam) {
				refused++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if refused != 1 {
			t.Fatalf("refused %d of 2: %v", refused, errs)
		}
	}
}

// rows counts what is stored for one token.
func rows(t *testing.T, db *Postgres, table string, hash [32]byte) (n int) {
	t.Helper()
	if err := db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table+" WHERE token_hash = $1", hash[:]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// expire puts the end of the person's sessions or links in the past.
func expire(t *testing.T, db *Postgres, table string, hash [32]byte) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), "UPDATE "+table+" SET expires_at = now() - interval '1 second' WHERE token_hash = $1", hash[:]); err != nil {
		t.Fatal(err)
	}
}

func TestNewSession_DeletesThatPersonsExpiredSessions(t *testing.T) {
	// Arrange
	db := openDB(t)
	me := invite(t, db, "me@example.com", RoleTeam, 0)
	other := invite(t, db, "other@example.com", RoleTeam, 0)
	old, live := signIn(t, db, me.ID, "old"), signIn(t, db, me.ID, "live")
	theirs := signIn(t, db, other.ID, "theirs")
	expire(t, db, "pronto_sessions", old)
	expire(t, db, "pronto_sessions", theirs)
	before := snapshot(t, db)

	// Act: a refused sign-in first, then a good one.
	refused := db.NewSession(context.Background(), me.ID, "wrong-hash", HashToken("refused"), true, TeamMaxAge)
	untouched := snapshot(t, db) == before
	fresh := signIn(t, db, me.ID, "fresh")

	// Assert
	if !errors.Is(refused, ErrNotFound) || !untouched {
		t.Fatalf("refused=%v, nothing changed=%v", refused, untouched)
	}
	got := [4]int{rows(t, db, "pronto_sessions", old), rows(t, db, "pronto_sessions", live),
		rows(t, db, "pronto_sessions", fresh), rows(t, db, "pronto_sessions", theirs)}
	if got != [4]int{0, 1, 1, 1} {
		t.Fatalf("expired, live, new, other person's = %v", got)
	}
}

func TestNewLink_DeletesThatPersonsExpiredLinks(t *testing.T) {
	// Arrange
	db := openDB(t)
	me := invite(t, db, "me@example.com", RoleTeam, 0)
	other := invite(t, db, "other@example.com", RoleTeam, 0)
	old := link(t, db, me.ID, LinkInvite, "old")
	live := link(t, db, me.ID, LinkReset, "live")
	theirs := link(t, db, other.ID, LinkInvite, "theirs")
	expire(t, db, "pronto_links", old)
	expire(t, db, "pronto_links", theirs)

	// Act
	fresh := link(t, db, me.ID, LinkInvite, "fresh")
	_, _, err := db.Link(context.Background(), old)

	// Assert
	got := [4]int{rows(t, db, "pronto_links", old), rows(t, db, "pronto_links", live),
		rows(t, db, "pronto_links", fresh), rows(t, db, "pronto_links", theirs)}
	if got != [4]int{0, 1, 1, 1} {
		t.Fatalf("expired, live, new, other person's = %v", got)
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("an expired link answers %v", err)
	}
}

// A stolen password gets as far as the code page; that must not read as the
// person having been here.
func TestSession_WaitingForTheCodeIsNotSeen(t *testing.T) {
	// Arrange
	db := openDB(t)
	p := invite(t, db, "me@example.com", RoleTeam, 0)
	hash := waiting(t, db, p.ID, "waiting")

	// Act
	_, err := db.Session(context.Background(), hash, time.Now().Add(2*lastSeenEvery))

	// Assert
	var seen *time.Time
	if e := db.Pool.QueryRow(context.Background(), "SELECT last_seen_at FROM pronto_users WHERE id = $1", p.ID).Scan(&seen); e != nil {
		t.Fatal(e)
	}
	if err != nil || seen != nil {
		t.Fatalf("err=%v, last seen=%v", err, seen)
	}
}

func TestList_InviteExpired(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	fresh := invite(t, db, "fresh@example.com", RoleStaff, 1)
	link(t, db, fresh.ID, LinkInvite, "fresh")
	late := invite(t, db, "late@example.com", RoleStaff, 1)
	expire(t, db, "pronto_links", link(t, db, late.ID, LinkInvite, "late"))
	never := invite(t, db, "never@example.com", RoleStaff, 1) // the link could not be stored
	active := invite(t, db, "active@example.com", RoleStaff, 1)
	activate(t, db, active.ID)
	expired := func() map[string]bool {
		t.Helper()
		list, err := db.List(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, p := range list {
			out[p.Email] = p.InviteExpired
		}
		return out
	}

	// Act
	before := expired()
	link(t, db, late.ID, LinkInvite, "again")
	after := expired()

	// Assert
	if want := map[string]bool{fresh.Email: false, late.Email: true, never.Email: true, active.Email: false}; !maps.Equal(before, want) {
		t.Fatalf("expired %v, want %v", before, want)
	}
	if after[late.Email] {
		t.Fatal("still expired after a new link")
	}
}

func TestEmails(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	team := invite(t, db, "team@example.com", RoleTeam, 0)
	owner := invite(t, db, "owner@example.com", RoleOwner, 1)
	gone := invite(t, db, "gone@example.com", RoleStaff, 1)
	if err := db.Disable(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	byID, errID := db.Emails(ctx, []int64{team.ID, gone.ID, 999999})
	clients, errClients := db.ClientEmails(ctx, []string{" Owner@Example.com", gone.Email, team.Email, "nobody@example.com", "import", "bad\x00"})
	none, errNone := db.ClientEmails(ctx, nil)

	// Assert
	slices.Sort(clients)
	if errID != nil || !maps.Equal(byID, map[int64]string{team.ID: team.Email, gone.ID: gone.Email}) {
		t.Fatalf("by id %v, %v", byID, errID)
	}
	if errClients != nil || !slices.Equal(clients, []string{gone.Email, owner.Email}) {
		t.Fatalf("clients %v, %v", clients, errClients)
	}
	if errNone != nil || len(none) != 0 {
		t.Fatalf("none %v, %v", none, errNone)
	}
}
