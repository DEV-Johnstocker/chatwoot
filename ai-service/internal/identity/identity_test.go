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
	return &Service{Store: &Postgres{Pool: e.people.Pool}, Platform: chatwoot.NewPlatform(e.cw.URL, platformToken),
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

// After a database was restored or copied, the stored id can be a stranger's.
func TestAgent_StrangersUserIsNeverUsed(t *testing.T) {
	for name, foreign := range map[string]bool{"another person's": false, "not made by Pronto": true} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newEnv(t)
			p := e.person(t, "Mali", people.RoleStaff, shopA)
			a := e.agent(t, p, shopA)
			e.s.Drop(p.ID, shopA)
			e.cw.set(func() {
				e.cw.users[a.UserID].Email, e.cw.users[a.UserID].Name = "stranger@example.com", "Stranger"
				e.cw.foreign[a.UserID] = foreign
			})

			// Act
			_, err := e.s.Agent(context.Background(), p, shopA)
			if e := e.people.Disable(context.Background(), p.ID); e != nil {
				t.Fatal(e)
			}
			e.s.removeDue(context.Background())

			// Assert: neither acted as, renamed, nor removed.
			if !errors.Is(err, ErrRefused) || len(e.cw.made("Stranger")) != 1 || e.cw.role(shopA, a.UserID) != "agent" {
				t.Fatalf("%v, role %q", err, e.cw.role(shopA, a.UserID))
			}
		})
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
		e.s.removeDue(ctx)

		// Assert
		if e.cw.role(shopA, a.UserID) != "" || e.cw.role(shopB, a.UserID) != "agent" || !slices.Equal(e.cw.inboxesOf(a.UserID), []int64{41}) {
			t.Fatalf("A %q B %q", e.cw.role(shopA, a.UserID), e.cw.role(shopB, a.UserID))
		}
		if e.count(t, "pronto_chatwoot_members") != 1 || e.leases(t) != 0 {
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
		e.s.removeDue(ctx)

		// Assert
		if e.cw.role(shopA, a.UserID) != "" || e.cw.role(shopB, a.UserID) != "" || e.count(t, "pronto_chatwoot_members") != 0 {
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
	e.s.removeDue(context.Background())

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
	e.s.removeDue(ctx)
	_, refused := e.s.Agent(ctx, p, shopA)
	calls := e.cw.callCount()
	e.s.removeDue(ctx) // too soon: put off
	putOff := e.cw.callCount() == calls
	e.cw.set(func() { e.cw.fail = nil })
	if _, err := e.people.Pool.Exec(ctx, "UPDATE pronto_chatwoot_members SET remove_after = now() - interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	e.service().removeDue(ctx) // after a restart

	// Assert
	if !errors.Is(refused, ErrNotAllowed) {
		t.Errorf("access while the removal waits: %v", refused)
	}
	if !putOff {
		t.Error("tried again at once")
	}
	if e.cw.role(shopA, a.UserID) != "" || e.count(t, "pronto_chatwoot_members") != 0 {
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
	wg.Go(func() { e.service().removeDue(ctx) })
	time.Sleep(3 * busyWait)
	close(goOn)
	wg.Wait()

	// Assert
	made := e.cw.made("Mali")
	if len(made) != 1 || e.cw.role(shopA, made[0].ID) != "" || e.count(t, "pronto_chatwoot_members") != 0 {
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
	for e.count(t, "pronto_chatwoot_members") > 0 && time.Now().Before(deadline) {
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
