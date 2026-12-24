package identity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// Each person's own Chatwoot user: made once, in their businesses only, and
// taken out with them. Issue: DEV-Johnstocker/chatwoot#1

const (
	shopA = int64(3)
	shopB = int64(4)
)

type env struct {
	cw     *fakeChatwoot
	people *people.Postgres
	s      *Service
	logs   *lockedBuffer
	clock  time.Time
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// newEnv has two businesses in Chatwoot: A with two inboxes, B with one.
func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `TRUNCATE pronto_chatwoot_members, pronto_chatwoot_users, pronto_backup_codes,
		pronto_links, pronto_sessions, pronto_user_accounts, pronto_users`); err != nil {
		t.Fatal(err)
	}
	e := &env{cw: newFakeChatwoot(t), people: &people.Postgres{Pool: pool}, logs: &lockedBuffer{}, clock: time.Now()}
	e.cw.accounts = map[int64][]int64{shopA: {31, 32}, shopB: {41}}
	e.s = e.service()
	return e
}

// service is another process on the same database and Chatwoot.
func (e *env) service() *Service {
	return &Service{Store: &Postgres{Pool: e.people.Pool}, Inboxes: e.cw.inboxes, Platform: chatwoot.NewPlatform(e.cw.URL, platformToken),
		Logger: slog.New(slog.NewJSONHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})), Now: func() time.Time { return e.clock }}
}

// person is somebody who has set a password; the name is theirs.
func (e *env) person(t *testing.T, name string, role people.Role, accounts ...int64) people.Person {
	t.Helper()
	ctx := context.Background()
	email := strings.ToLower(name) + "@example.com"
	var p people.Person
	var err error
	if role == people.RoleTeam {
		accounts = []int64{0}
	}
	for _, account := range accounts {
		if p, err = e.people.Invite(ctx, email, role, account, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.people.Pool.Exec(ctx, "UPDATE pronto_users SET password_hash = 'hash', name = $2 WHERE id = $1", p.ID, name); err != nil {
		t.Fatal(err)
	}
	p, _, err = e.people.ByEmail(ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) count(t *testing.T, table string) (n int) {
	t.Helper()
	if err := e.people.Pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) agent(t *testing.T, p people.Person, account int64) Agent {
	t.Helper()
	a, err := e.s.Agent(context.Background(), p, account)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// leases counts rows somebody still holds.
func (e *env) leases(t *testing.T) int {
	return e.count(t, "pronto_chatwoot_users WHERE busy_until IS NOT NULL")
}

// inside counts memberships not yet ended in Chatwoot.
func (e *env) inside(t *testing.T) int {
	return e.count(t, "pronto_chatwoot_members WHERE removed_at IS NULL")
}

// soon makes everything that was put off due.
func (e *env) soon(t *testing.T) {
	t.Helper()
	if _, err := e.people.Pool.Exec(context.Background(), `UPDATE pronto_chatwoot_members SET remove_after = now() - interval '1 second' WHERE remove_after IS NOT NULL;
		UPDATE pronto_chatwoot_users SET lower_after = now() - interval '1 second' WHERE lower_after IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
}

func TestAgent_FirstUse(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)

	// Act
	a := e.agent(t, p, shopA)

	// Assert: an agent of A in both inboxes, who gets no email.
	made := e.cw.made("Mali")
	if len(made) != 1 || a.UserID != made[0].ID || a.AccountID != shopA || a.Client == nil {
		t.Fatalf("agent %d, made %+v", a.UserID, made)
	}
	if role := e.cw.role(shopA, a.UserID); role != "agent" {
		t.Errorf("role %q", role)
	}
	if got := e.cw.inboxesOf(a.UserID); !slices.Equal(got, []int64{31, 32}) {
		t.Errorf("inboxes %v", got)
	}
	if !e.cw.muted[[2]int64{shopA, a.UserID}] {
		t.Error("assignment emails are still on")
	}
	if !strings.HasSuffix(made[0].Email, "@inbox.invalid") || strings.Contains(made[0].Email, "mali") {
		t.Errorf("address %q", made[0].Email)
	}
	if e.leases(t) != 0 {
		t.Error("a lease is still held")
	}
	// The client acts as that person.
	if inboxes, err := a.Client.Inboxes(context.Background(), shopA); err != nil || len(inboxes) != 2 {
		t.Errorf("as the person: %v %v", inboxes, err)
	}
}

func TestAgent_ServiceUserIsAdministratorOnlyWhileItWorks(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)

	// Act
	e.agent(t, p, shopA)

	// Assert
	service := e.cw.made(serviceName)
	if len(service) != 1 || e.cw.role(shopA, service[0].ID) != "agent" || len(e.cw.inboxesOf(service[0].ID)) != 0 {
		t.Fatalf("service users %+v, role %q", service, e.cw.role(shopA, service[0].ID))
	}
	if len(e.cw.admins) == 0 {
		t.Error("nobody was an administrator, so who added the inboxes?")
	}
}

func TestAgent_ServiceUserIsLoweredAfterAFailure(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	e.cw.fail = func(call string) int {
		if strings.HasSuffix(call, "/inbox_members") {
			return 500
		}
		return 0
	}

	// Act
	_, err := e.s.Agent(context.Background(), p, shopA)

	// Assert
	service := e.cw.made(serviceName)
	if !errors.Is(err, ErrUnavailable) || len(service) != 1 || e.cw.role(shopA, service[0].ID) != "agent" {
		t.Fatalf("%v, service %+v", err, service)
	}
}

func TestAgent_KnownAgentAsksNobodyUntilItIsTimeToCheck(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	first := e.agent(t, p, shopA)
	calls := e.cw.callCount()

	// Act
	again := e.agent(t, p, shopA)
	quiet := e.cw.callCount() == calls
	// By hand in Chatwoot: a new inbox, a higher role. In Pronto: a new name.
	e.cw.set(func() {
		e.cw.accounts[shopA] = []int64{31, 32, 33}
		e.cw.roles[[2]int64{shopA, first.UserID}] = "administrator"
	})
	p.Name = "Malee"
	e.clock = e.clock.Add(checkEvery)
	later := e.agent(t, p, shopA)

	// Assert
	if !quiet || again != first {
		t.Errorf("asked Chatwoot again, or another agent: %+v %+v", first, again)
	}
	if later.UserID != first.UserID || !slices.Equal(e.cw.inboxesOf(later.UserID), []int64{31, 32, 33}) ||
		e.cw.role(shopA, later.UserID) != "agent" || len(e.cw.made("Malee")) != 1 {
		t.Errorf("not put right: inboxes %v role %q", e.cw.inboxesOf(later.UserID), e.cw.role(shopA, later.UserID))
	}
}

func TestAgent_DropAsksAgain(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	e.cw.set(func() { delete(e.cw.roles, [2]int64{shopA, a.UserID}) })

	// Act
	e.s.Drop(p.ID, shopA)
	e.agent(t, p, shopA)

	// Assert
	if e.cw.role(shopA, a.UserID) != "agent" {
		t.Fatal("not back in the business")
	}
}

func TestAgent_OtherBusinessRefused(t *testing.T) {
	// Arrange
	e := newEnv(t)
	staff := e.person(t, "Mali", people.RoleStaff, shopA)
	owner := e.person(t, "Somchai", people.RoleOwner, shopA)
	// A session read before the change says more than the database.
	stale := owner
	stale.Accounts = []int64{shopA, shopB}
	disabled := e.person(t, "Nok", people.RoleOwner, shopB)
	if err := e.people.Disable(context.Background(), disabled.ID); err != nil {
		t.Fatal(err)
	}
	invited := e.person(t, "Lek", people.RoleOwner, shopB)
	invited.Active = false

	for name, p := range map[string]people.Person{"staff of A": staff, "owner of A": owner, "stale session": stale,
		"disabled since": disabled, "no password yet": invited, "nobody": {}} {
		// Act
		a, err := e.s.Agent(context.Background(), p, shopB)

		// Assert
		if !errors.Is(err, ErrNotAllowed) || a != (Agent{}) {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
	if n := e.cw.callCount(); n != 0 {
		t.Errorf("Chatwoot was asked %d times", n)
	}
	if u, m := e.count(t, "pronto_chatwoot_users"), e.count(t, "pronto_chatwoot_members"); u != 0 || m != 0 {
		t.Errorf("stored %d users, %d memberships", u, m)
	}
	// Being an agent of A does not open B.
	e.agent(t, staff, shopA)
	if _, err := e.s.Agent(context.Background(), staff, shopB); !errors.Is(err, ErrNotAllowed) || e.cw.touched(shopB) {
		t.Errorf("after A: %v, B touched %v", err, e.cw.touched(shopB))
	}
}

func TestAgent_TwoBusinessesOneUser(t *testing.T) {
	// Arrange
	e := newEnv(t)
	client := e.person(t, "Mali", people.RoleOwner, shopA, shopB)
	team := e.person(t, "Admin", people.RoleTeam)

	// Act
	a, b := e.agent(t, client, shopA), e.agent(t, client, shopB)
	ta, tb := e.agent(t, team, shopA), e.agent(t, team, shopB)

	// Assert
	if a.UserID != b.UserID || ta.UserID != tb.UserID || a.UserID == ta.UserID {
		t.Fatalf("users %d %d, team %d %d", a.UserID, b.UserID, ta.UserID, tb.UserID)
	}
	if got := e.cw.inboxesOf(ta.UserID); !slices.Equal(got, []int64{31, 32, 41}) || e.cw.role(shopB, tb.UserID) != "agent" {
		t.Errorf("team person: inboxes %v", got)
	}
}

func TestAgent_FirstUsesTogetherMakeOneUser(t *testing.T) {
	// Arrange: two processes, as while a new version starts.
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	services := []*Service{e.s, e.service()}
	e.cw.hold = func(string) { time.Sleep(10 * time.Millisecond) } // all are under way at once
	ids, errs := make([]int64, 12), make([]error, 12)

	// Act
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			a, err := services[i%2].Agent(context.Background(), p, shopA)
			ids[i], errs[i] = a.UserID, err
		})
	}
	wg.Wait()

	// Assert
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if len(e.cw.made("Mali")) != 1 || len(e.cw.made(serviceName)) != 1 || len(slices.Compact(ids)) != 1 {
		t.Fatalf("%d users, %d service users, ids %v", len(e.cw.made("Mali")), len(e.cw.made(serviceName)), ids)
	}
	creates := 0
	for _, c := range e.cw.calls {
		if c == "POST /platform/api/v1/users" {
			creates++
		}
	}
	if creates != 2 {
		t.Errorf("Chatwoot was asked to make a user %d times, want 2", creates)
	}
}

// Chatwoot made the user, and Pronto never learned the id.
func TestAgent_LostAnswerFindsTheSameUser(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	e.cw.after = func(call string) int {
		if call == "POST /platform/api/v1/users" {
			return 502
		}
		return 0
	}
	_, err := e.s.Agent(context.Background(), p, shopA)
	orphans := len(e.cw.made("Mali"))
	e.cw.set(func() { e.cw.after = nil })

	// Act
	a := e.agent(t, p, shopA)

	// Assert
	if !errors.Is(err, ErrUnavailable) || orphans != 1 {
		t.Fatalf("first try: %v, %d users", err, orphans)
	}
	if made := e.cw.made("Mali"); len(made) != 1 || made[0].ID != a.UserID {
		t.Fatalf("a second user: %+v", made)
	}
}

func TestAgent_EveryFailureIsClearAndCanBeRepeated(t *testing.T) {
	steps := []string{"POST /platform/api/v1/users", "/token", "POST /platform/api/v1/accounts/3/account_users",
		"/notification_settings", "GET /api/v1/accounts/3/inboxes", "POST /api/v1/accounts/3/inbox_members"}
	for _, step := range steps {
		for code, want := range map[int]error{500: ErrUnavailable, 429: ErrUnavailable, 302: ErrRefused, 401: ErrRefused, 422: ErrRefused} {
			t.Run(fmt.Sprintf("%s %d", step, code), func(t *testing.T) {
				// Arrange
				e := newEnv(t)
				p := e.person(t, "Mali", people.RoleStaff, shopA)
				e.cw.fail = func(call string) int {
					if strings.Contains(call, step) {
						return code
					}
					return 0
				}

				// Act
				a, err := e.s.Agent(context.Background(), p, shopA)
				held := e.leases(t)
				e.cw.set(func() { e.cw.fail = nil })
				after := e.agent(t, p, shopA)

				// Assert: no agent, no token in the error, and the next try works.
				if !errors.Is(err, want) || a != (Agent{}) || held != 0 {
					t.Errorf("%+v %v, %d leases", a, err, held)
				}
				if text := err.Error() + e.logs.String(); strings.Contains(text, "secret") || strings.Contains(text, "invalid") {
					t.Errorf("says too much: %s", text)
				}
				if len(e.cw.made("Mali")) != 1 || !slices.Equal(e.cw.inboxesOf(after.UserID), []int64{31, 32}) {
					t.Errorf("after: %+v inboxes %v", e.cw.made("Mali"), e.cw.inboxesOf(after.UserID))
				}
			})
		}
	}
}

func TestAgent_BusinessNotGivenToTheToken(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, 9)

	// Act
	_, err := e.s.Agent(context.Background(), p, 9)

	// Assert
	if !errors.Is(err, ErrNotConnected) {
		t.Fatal(err)
	}
}

func TestAgent_ChatwootDown(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	e.s.Platform = chatwoot.NewPlatform(gone.URL, platformToken)

	// Act
	_, err := e.s.Agent(context.Background(), p, shopA)

	// Assert
	if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), platformToken) {
		t.Fatal(err)
	}
}

func TestAgent_DeletedInChatwootIsMadeAgain(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	old := e.agent(t, p, shopA)
	e.cw.set(func() { delete(e.cw.users, old.UserID) })
	e.s.Drop(p.ID, shopA)

	// Act
	a := e.agent(t, p, shopA)

	// Assert
	if a.UserID == old.UserID || len(e.cw.made("Mali")) != 1 || len(e.cw.inboxesOf(a.UserID)) != 2 {
		t.Fatalf("old %d new %d", old.UserID, a.UserID)
	}
}

// restored makes the id Pronto stored for the person somebody else's, as after
// one of the two databases was restored: their own user has another id now.
func (e *env) restored(stored int64, foreign bool) (own int64) {
	e.cw.set(func() {
		u := *e.cw.users[stored]
		u.ID, u.Token = 900, "user-token-secret-900"
		e.cw.users[900] = &u
		e.cw.roles[[2]int64{shopA, 900}] = "agent"
		e.cw.users[stored].Email, e.cw.users[stored].Name = "stranger@example.com", "Stranger"
		e.cw.foreign[stored] = foreign
	})
	return 900
}

func TestAgent_StoredIDIsAStrangers(t *testing.T) {
	for name, foreign := range map[string]bool{"another person's": false, "not made by Pronto": true} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newEnv(t)
			p := e.person(t, "Mali", people.RoleStaff, shopA)
			stranger := e.agent(t, p, shopA).UserID
			own := e.restored(stranger, foreign)
			e.s.Drop(p.ID, shopA)

			// Act
			a, err := e.s.Agent(context.Background(), p, shopA)

			// Assert: their own user again, the stranger untouched.
			if err != nil || a.UserID != own || len(e.cw.made("Mali")) != 1 {
				t.Fatalf("user %d, want %d: %v", a.UserID, own, err)
			}
			if len(e.cw.made("Stranger")) != 1 || e.cw.role(shopA, stranger) != "agent" {
				t.Error("the stranger was changed")
			}
		})
	}
}

func TestRemoved_StoredIDIsNoLongerTheirs(t *testing.T) {
	for name, change := range map[string]func(e *env, stored int64) (own int64){
		"another person's":   func(e *env, stored int64) int64 { return e.restored(stored, false) },
		"not made by Pronto": func(e *env, stored int64) int64 { return e.restored(stored, true) },
		"nobody's": func(e *env, stored int64) int64 {
			own := e.restored(stored, false)
			e.cw.set(func() { delete(e.cw.users, stored) })
			return own
		},
		"never stored": func(e *env, stored int64) int64 {
			if _, err := e.people.Pool.Exec(context.Background(), "UPDATE pronto_chatwoot_users SET chatwoot_user_id = NULL"); err != nil {
				panic(err)
			}
			return e.restored(stored, true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newEnv(t)
			p := e.person(t, "Mali", people.RoleStaff, shopA)
			stored := e.agent(t, p, shopA).UserID
			own := change(e, stored)
			if err := e.people.Disable(context.Background(), p.ID); err != nil {
				t.Fatal(err)
			}

			// Act
			e.s.round(context.Background())

			// Assert: they are out, and the stranger is not.
			if e.cw.role(shopA, own) != "" || e.cw.role(shopA, stored) != "agent" || e.inside(t) != 0 {
				t.Fatalf("own %q, stranger %q, %d left", e.cw.role(shopA, own), e.cw.role(shopA, stored), e.inside(t))
			}
		})
	}
}

// Two people's ids changed places: neither may stand in the other's way.
func TestAgent_ReusedIDOfAnotherRow(t *testing.T) {
	// Arrange
	e := newEnv(t)
	mali, nok := e.person(t, "Mali", people.RoleStaff, shopA), e.person(t, "Nok", people.RoleStaff, shopA)
	m, n := e.agent(t, mali, shopA).UserID, e.agent(t, nok, shopA).UserID
	e.cw.set(func() {
		um, un := e.cw.users[m], e.cw.users[n]
		um.Email, un.Email, um.Name, un.Name = un.Email, um.Email, un.Name, um.Name
	})
	e.s.Drop(mali.ID, shopA)
	e.s.Drop(nok.ID, shopA)

	// Act
	m2, n2 := e.agent(t, mali, shopA).UserID, e.agent(t, nok, shopA).UserID

	// Assert
	if m2 != n || n2 != m || len(e.cw.made("Mali")) != 1 || len(e.cw.made("Nok")) != 1 {
		t.Fatalf("Mali %d to %d, Nok %d to %d", m, m2, n, n2)
	}
}

// The Platform App was replaced, so it reaches none of the users it made.
func TestAgent_AppMayNotUseItsOwnUser(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	e.cw.set(func() { e.cw.foreign[a.UserID] = true })
	e.s.Drop(p.ID, shopA)

	// Act
	_, err := e.s.Agent(ctx, p, shopA)
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	e.s.round(ctx)

	// Assert: said clearly, and nobody counts as removed.
	if !errors.Is(err, ErrRefused) || e.inside(t) != 1 {
		t.Fatalf("%v, %d memberships", err, e.inside(t))
	}
	logs := e.logs.String()
	if n := strings.Count(logs, `"level":"ERROR"`); n != 2 || !strings.Contains(logs, fmt.Sprintf(`"user_id":%d`, p.ID)) || strings.Contains(logs, "invalid") {
		t.Errorf("%d errors in the log: %s", n, logs)
	}
}

// While Chatwoot restarts, the proxy in front answers 404 for it.
func TestProxy404MeansUnavailable(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	e.s.Drop(p.ID, shopA)
	for _, step := range []string{"/token", "/account_users"} {
		e.cw.set(func() { e.cw.proxy = func(call string) bool { return strings.HasSuffix(call, step) } })

		// Act
		_, err := e.s.Agent(ctx, p, shopA)

		// Assert
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", step, err)
		}
		e.s.Drop(p.ID, shopA)
	}
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"/token", "/account_users"} {
		e.cw.set(func() { e.cw.proxy = func(call string) bool { return strings.HasSuffix(call, step) } })
		e.soon(t)

		// Act
		e.s.round(ctx)

		// Assert
		if e.inside(t) != 1 || len(e.cw.made("Mali")) != 1 {
			t.Fatalf("%s: a 404 of the proxy ended the removal", step)
		}
	}
	e.cw.set(func() { e.cw.proxy = nil })
	e.soon(t)
	e.s.round(ctx)
	if e.cw.role(shopA, a.UserID) != "" || e.inside(t) != 0 {
		t.Error("not removed once Chatwoot was back")
	}
}

func TestRemoved_BusinessDeletedInChatwoot(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	e.agent(t, p, shopA)
	e.cw.set(func() { e.cw.deleted[shopA] = true })
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	e.s.round(ctx)
	e.soon(t)
	e.s.round(ctx)

	// Assert
	if n := e.count(t, "pronto_chatwoot_members"); n != 0 || strings.Contains(e.logs.String(), "will try again") {
		t.Fatalf("%d left: %s", n, e.logs)
	}
}

// A call that added the person was given up, and Chatwoot does it after all.
func TestRemoved_RepeatedOnceForALateCall(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	e.s.round(ctx)
	e.cw.set(func() { e.cw.roles[[2]int64{shopA, a.UserID}] = "agent" })
	calls := e.cw.callCount()

	// Act
	e.s.round(ctx)
	e.s.remove(ctx, membership{p.ID, shopA}) // another process listed it a moment ago
	waited := e.cw.callCount() == calls
	e.soon(t)
	e.s.round(ctx)

	// Assert
	if !waited {
		t.Error("repeated at once, too soon for the late call")
	}
	if e.cw.role(shopA, a.UserID) != "" || e.count(t, "pronto_chatwoot_members") != 0 {
		t.Error("the late call put them back for good")
	}
}

// Invited again between the removal and its repeat.
func TestRemoved_InvitedAgainStays(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	if err := e.people.RemoveFromAccount(ctx, p.ID, shopA); err != nil {
		t.Fatal(err)
	}
	e.s.round(ctx)
	p = e.person(t, "Mali", people.RoleStaff, shopA)
	e.agent(t, p, shopA)

	// Act
	e.soon(t)
	e.s.round(ctx)

	// Assert
	if e.cw.role(shopA, a.UserID) != "agent" || e.inside(t) != 1 {
		t.Fatal("removed although invited again")
	}
	if err := e.people.RemoveFromAccount(ctx, p.ID, shopA); err != nil {
		t.Fatal(err)
	}
	e.s.round(ctx)
	if e.cw.role(shopA, a.UserID) != "" || e.count(t, "pronto_chatwoot_members") != 1 {
		t.Error("the new removal is not a first one")
	}
}

// Somebody else holds the lease for the whole try.
func TestRemoved_BusyUserIsPutOff(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	e.agent(t, p, shopA)
	if err := e.people.Disable(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.people.Pool.Exec(context.Background(), "UPDATE pronto_chatwoot_users SET busy_until = now() + interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*busyWait)
	defer cancel()

	// Act
	e.s.round(ctx)

	// Assert
	if n := e.count(t, "pronto_chatwoot_members WHERE remove_tries = 1 AND remove_after > now()"); n != 1 {
		t.Fatal("it is first in line again")
	}
}

// serviceRole is the role of the business's service user.
func (e *env) serviceRole(t *testing.T) string {
	t.Helper()
	made := e.cw.made(serviceName)
	if len(made) != 1 {
		t.Fatalf("%d service users", len(made))
	}
	return e.cw.role(shopA, made[0].ID)
}

func TestLower_RepeatedUntilItWorks(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	e.cw.set(func() { e.cw.stuck = true })
	e.agent(t, e.person(t, "Mali", people.RoleStaff, shopA), shopA)
	left := e.serviceRole(t)

	// Act
	e.s.round(ctx)
	calls := e.cw.callCount()
	e.s.round(ctx) // too soon: put off
	putOff := e.cw.callCount() == calls
	e.cw.set(func() { e.cw.stuck = false })
	e.soon(t)
	e.service().round(ctx) // after a restart
	lowered := e.serviceRole(t)
	calls = e.cw.callCount()
	e.soon(t)
	e.s.round(ctx)

	// Assert
	if left != "administrator" || lowered != "agent" {
		t.Fatalf("%q, then %q", left, lowered)
	}
	if !putOff || e.cw.callCount() != calls {
		t.Error("asked again too soon, or after it had worked")
	}
}

// The process dies while the service user is an administrator.
func TestLower_AfterACrash(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	died := make(chan struct{})
	e.cw.hold = func(call string) {
		if strings.HasSuffix(call, "/inbox_members") {
			close(died)
			<-ctx.Done()
			time.Sleep(10 * time.Millisecond)
		}
	}
	dead := e.service()
	ended := make(chan error, 1)
	go func() {
		_, err := dead.Agent(ctx, p, shopA)
		ended <- err
	}()
	select {
	case <-died:
	case err := <-ended:
		t.Fatalf("never got as far as adding an inbox: %v", err)
	}
	atWork := e.serviceRole(t)
	e.s.round(context.Background())
	stillAtWork := e.serviceRole(t)
	if _, err := e.people.Pool.Exec(ctx, "UPDATE pronto_chatwoot_users SET busy_until = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}

	// Act: a new process starts.
	e.s.round(context.Background())

	// Assert
	if atWork != "administrator" || stillAtWork != "administrator" {
		t.Errorf("a worker with a lease was disturbed: %q %q", atWork, stillAtWork)
	}
	if got := e.serviceRole(t); got != "agent" {
		t.Fatalf("role %q", got)
	}
}

// The call that raised it was given up, and Chatwoot does it after all.
func TestLower_RepeatedForALateRaise(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	roles := 0
	e.cw.after = func(call string) int {
		if strings.HasSuffix(call, "/account_users") {
			if roles++; roles == 2 { // the person's, then the raise
				return 504
			}
		}
		return 0
	}
	_, err := e.s.Agent(ctx, p, shopA)
	service := e.cw.made(serviceName)[0].ID
	e.cw.set(func() { e.cw.after = nil; e.cw.roles[[2]int64{shopA, service}] = "administrator" })

	// Act
	e.soon(t)
	e.s.round(ctx)

	// Assert
	if !errors.Is(err, ErrUnavailable) || e.serviceRole(t) != "agent" {
		t.Fatalf("%v, role %q", err, e.serviceRole(t))
	}
}

// A raise that got no answer can still happen after the next person's set-up,
// so that one must not take the repeated lowering away.
func TestLower_AnotherSetUpKeepsTheRepeat(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	mali, nok := e.person(t, "Mali", people.RoleStaff, shopA), e.person(t, "Nok", people.RoleStaff, shopA)
	roles := 0
	e.cw.after = func(call string) int {
		if strings.HasSuffix(call, "/account_users") {
			if roles++; roles == 2 { // the person's, then the raise
				return 504
			}
		}
		return 0
	}
	_, lost := e.s.Agent(ctx, mali, shopA)
	before := e.lowerIn(t)

	// Act: Nok's set-up works at once, then the lost raise happens after all.
	e.agent(t, nok, shopA)
	between := e.lowerIn(t)
	service := e.cw.made(serviceName)[0].ID
	e.cw.set(func() { e.cw.roles[[2]int64{shopA, service}] = "administrator" })
	e.soon(t)
	e.s.round(ctx)
	lowered := e.serviceRole(t)

	// Assert
	if !errors.Is(lost, ErrUnavailable) || before < 4*time.Minute || between < before-time.Second {
		t.Errorf("%v: due in %v, then in %v", lost, before, between)
	}
	if lowered != "agent" || e.lowerIn(t) != 0 {
		t.Fatalf("role %q, still due in %v", lowered, e.lowerIn(t))
	}
}

// lowerIn is how long the business's service user is left as it is; 0 when
// nothing is due.
func (e *env) lowerIn(t *testing.T) time.Duration {
	t.Helper()
	var secs float64
	if err := e.people.Pool.QueryRow(context.Background(), `SELECT coalesce(extract(epoch FROM max(lower_after) - now()), 0)::float8
		FROM pronto_chatwoot_users`).Scan(&secs); err != nil {
		t.Fatal(err)
	}
	return time.Duration(secs * float64(time.Second))
}

// Chatwoot refuses for good: asking every five minutes repairs nothing and
// fills the log. An outage is tried again as soon as before.
func TestLower_RefusedForGoodBacksOff(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	e.cw.set(func() { e.cw.stuck = true })
	e.agent(t, e.person(t, "Mali", people.RoleStaff, shopA), shopA)
	answer := 403
	e.cw.set(func() {
		e.cw.fail = func(call string) int {
			if strings.HasSuffix(call, "/account_users") {
				return answer
			}
			return 0
		}
	})
	wait := func() time.Duration {
		e.soon(t)
		e.s.round(ctx)
		return e.lowerIn(t).Round(time.Minute)
	}

	// Act
	var refused []time.Duration
	for range 6 {
		refused = append(refused, wait())
	}
	e.cw.set(func() { answer = 503 })
	outage := wait()
	e.cw.set(func() { answer = 403 })
	again := wait()

	// Assert
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour}
	if !slices.Equal(refused, want) || outage != 5*time.Minute || again != 5*time.Minute {
		t.Fatalf("refused %v, outage %v, refused again %v", refused, outage, again)
	}
}

func TestAgent_RaisesNobodyWhenNoInboxIsMissing(t *testing.T) {
	list := func(ids ...int64) func(context.Context, int64) ([]int64, error) {
		return func(context.Context, int64) ([]int64, error) { return ids, nil }
	}
	for name, tc := range map[string]struct {
		inboxes func(context.Context, int64) ([]int64, error)
		raised  bool
	}{
		"in all of them":       {list(31, 32), false},
		"a new one":            {list(31, 32, 33), true},
		"a business with none": {list(), false},
		"no list to compare":   {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newEnv(t)
			p := e.person(t, "Mali", people.RoleStaff, shopA)
			e.agent(t, p, shopA)
			e.cw.set(func() { e.cw.admins = nil; e.cw.accounts[shopA] = []int64{31, 32, 33} })
			e.s.Inboxes = tc.inboxes
			e.s.Drop(p.ID, shopA)

			// Act
			a := e.agent(t, p, shopA)

			// Assert
			if raised := len(e.cw.admins) > 0; raised != tc.raised || slices.Contains(e.cw.inboxesOf(a.UserID), 33) != tc.raised {
				t.Fatalf("raised %v, inboxes %v", raised, e.cw.inboxesOf(a.UserID))
			}
		})
	}
}

func TestAgent_InboxListUnreadable(t *testing.T) {
	for want, given := range map[error]error{ErrUnavailable: errors.New("timeout"), ErrNotConnected: fmt.Errorf("%w (reader)", ErrNotConnected)} {
		// Arrange
		e := newEnv(t)
		p := e.person(t, "Mali", people.RoleStaff, shopA)
		e.s.Inboxes = func(context.Context, int64) ([]int64, error) { return nil, given }

		// Act
		_, err := e.s.Agent(context.Background(), p, shopA)

		// Assert
		if !errors.Is(err, want) || len(e.cw.admins) != 0 {
			t.Errorf("%v, want %v", err, want)
		}
	}
}

func TestExpiredTokensLeaveMemory(t *testing.T) {
	for name, act := range map[string]func(e *env, p people.Person){
		"on lookup": func(e *env, p people.Person) { e.s.known(membership{p.ID, shopA}) },
		"in Run":    func(e *env, _ people.Person) { e.s.round(context.Background()) },
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newEnv(t)
			p := e.person(t, "Mali", people.RoleStaff, shopA)
			e.agent(t, p, shopA)
			act(e, p)
			fresh := len(e.s.agents)
			e.clock = e.clock.Add(checkEvery)

			// Act
			act(e, p)

			// Assert
			if fresh != 1 || len(e.s.agents) != 0 {
				t.Fatalf("kept %d while fresh, %d after", fresh, len(e.s.agents))
			}
		})
	}
}

func TestAgent_NewNameReachesChatwootAtTheNextCheck(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	e.agent(t, p, shopA)

	// Act
	err := (&people.Service{Store: e.people}).SetName(ctx, p, " Malee ")
	if err != nil {
		t.Fatal(err)
	}
	if p, _, err = e.people.ByEmail(ctx, p.Email); err != nil {
		t.Fatal(err)
	}
	e.clock = e.clock.Add(checkEvery)
	e.agent(t, p, shopA)

	// Assert
	if len(e.cw.made("Malee")) != 1 || len(e.cw.made("Mali")) != 0 {
		t.Fatal("Chatwoot still shows the old name")
	}
}

func TestRemoved_LeavesChatwoot(t *testing.T) {
	ctx := context.Background()
	t.Run("one business", func(t *testing.T) {
		// Arrange
		e := newEnv(t)
		p := e.person(t, "Mali", people.RoleStaff, shopA, shopB)
		a := e.agent(t, p, shopA)
		e.agent(t, p, shopB)
		if err := e.people.RemoveFromAccount(ctx, p.ID, shopA); err != nil {
			t.Fatal(err)
		}

		// Act
		e.s.round(ctx)

		// Assert
		if e.cw.role(shopA, a.UserID) != "" || e.cw.role(shopB, a.UserID) != "agent" || !slices.Equal(e.cw.inboxesOf(a.UserID), []int64{41}) {
			t.Fatalf("A %q B %q", e.cw.role(shopA, a.UserID), e.cw.role(shopB, a.UserID))
		}
		if e.inside(t) != 1 || e.leases(t) != 0 {
			t.Error("the membership or a lease stayed")
		}
	})
	t.Run("disabled", func(t *testing.T) {
		// Arrange
		e := newEnv(t)
		e.person(t, "Other", people.RoleTeam) // the last one cannot be disabled
		p := e.person(t, "Admin", people.RoleTeam)
		a := e.agent(t, p, shopA)
		e.agent(t, p, shopB)
		if err := e.people.Disable(ctx, p.ID); err != nil {
			t.Fatal(err)
		}

		// Act
		e.s.round(ctx)

		// Assert
		if e.cw.role(shopA, a.UserID) != "" || e.cw.role(shopB, a.UserID) != "" || e.inside(t) != 0 {
			t.Fatal("still in a business")
		}
	})
}

func TestRemoved_NobodyElse(t *testing.T) {
	// Arrange
	e := newEnv(t)
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	calls := e.cw.callCount()

	// Act
	e.s.round(context.Background())

	// Assert
	if e.cw.role(shopA, a.UserID) != "agent" || e.cw.callCount() != calls {
		t.Fatal("someone with access was touched")
	}
}

func TestRemoved_RetriedUntilChatwootAnswers(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	e.cw.set(func() {
		e.cw.fail = func(call string) int {
			if strings.HasPrefix(call, "DELETE ") {
				return 503
			}
			return 0
		}
	})
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	e.s.round(ctx)
	_, refused := e.s.Agent(ctx, p, shopA)
	calls := e.cw.callCount()
	e.s.round(ctx) // too soon: put off
	putOff := e.cw.callCount() == calls
	e.cw.set(func() { e.cw.fail = nil })
	e.soon(t)
	e.service().round(ctx) // after a restart

	// Assert
	if !errors.Is(refused, ErrNotAllowed) {
		t.Errorf("access while the removal waits: %v", refused)
	}
	if !putOff {
		t.Error("tried again at once")
	}
	if e.cw.role(shopA, a.UserID) != "" || e.inside(t) != 0 {
		t.Error("never removed")
	}
	if logs := e.logs.String(); strings.Contains(logs, "secret") || strings.Contains(logs, "mali") || strings.Contains(logs, "Mali") {
		t.Errorf("log: %s", logs)
	}
}

// Someone is disabled while Chatwoot is still adding them.
func TestRemoved_DuringFirstUse(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	reached, goOn := make(chan struct{}), make(chan struct{})
	var first atomic.Bool // not a sync.Once: that would hold the removal's call too
	e.cw.hold = func(call string) {
		if strings.HasSuffix(call, "/account_users") && first.CompareAndSwap(false, true) {
			close(reached)
			<-goOn
		}
	}

	// Act
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = e.s.Agent(ctx, p, shopA) })
	<-reached
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Error(err)
	}
	wg.Go(func() { e.service().round(ctx) })
	time.Sleep(3 * busyWait)
	close(goOn)
	wg.Wait()

	// Assert
	made := e.cw.made("Mali")
	if len(made) != 1 || e.cw.role(shopA, made[0].ID) != "" || e.inside(t) != 0 {
		t.Fatalf("still in Chatwoot: %+v", made)
	}
}

func TestRun_RemovesWhenTold(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	a := e.agent(t, p, shopA)
	done := make(chan struct{})
	go func() { e.s.Run(ctx); close(done) }()

	// Act
	if err := e.people.Disable(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	e.s.Removed(p.ID)
	deadline := time.Now().Add(5 * time.Second)
	for e.inside(t) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	stop()

	// Assert
	<-done
	if e.cw.role(shopA, a.UserID) != "" {
		t.Fatal("still in the business")
	}
	if _, ok := e.s.known(membership{p.ID, shopA}); ok {
		t.Error("the token is still in memory")
	}
}

func TestLease_DeadWorkerGivesWay(t *testing.T) {
	// Arrange
	e := newEnv(t)
	ctx := context.Background()
	p := e.person(t, "Mali", people.RoleStaff, shopA)
	dead, err := e.s.Store.claimPerson(ctx, p.ID, shopA, newAddress())
	if err != nil {
		t.Fatal(err)
	}

	// Act
	_, busy := e.s.Store.claimPerson(ctx, p.ID, shopA, newAddress())
	if _, err := e.people.Pool.Exec(ctx, "UPDATE pronto_chatwoot_users SET busy_until = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	next, err := e.s.Store.claimPerson(ctx, p.ID, shopA, newAddress())
	late := e.s.Store.setUser(ctx, dead, 5)
	if e := e.s.Store.release(ctx, dead); e != nil {
		t.Fatal(e)
	}

	// Assert: the same address, and the dead worker can no longer write.
	if !errors.Is(busy, errBusy) || err != nil || next.address != dead.address {
		t.Fatalf("busy %v, next %+v %v", busy, next, err)
	}
	if !errors.Is(late, errLost) || e.leases(t) != 1 {
		t.Errorf("late write %v, %d leases", late, e.leases(t))
	}
}

func TestReason(t *testing.T) {
	// Arrange
	all := []error{ErrNotAllowed, ErrNotConnected, ErrRefused, ErrUnavailable}

	// Act
	seen := map[string]bool{}
	for _, err := range all {
		seen[Reason(fmt.Errorf("%w (detail)", err))] = true
	}

	// Assert
	if len(seen) != len(all) || Reason(errors.New("pool closed")) != Reason(ErrUnavailable) {
		t.Fatalf("%v", seen)
	}
}
