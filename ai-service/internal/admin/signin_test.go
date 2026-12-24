package admin

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/cfaccess"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/places"
	"rsc.io/qr"
)

// People signing in to /admin as themselves, over the real people.Service.
// Issue: DEV-Johnstocker/chatwoot#1

const personPW = "correct horse battery"

// A real hash takes a while, so the tests share one.
var personHash = sync.OnceValue(func() string {
	hash, err := people.HashPassword(context.Background(), personPW)
	if err != nil {
		panic(err)
	}
	return hash
})

type signInEnv struct {
	*env
	db   *peopletest.Store
	mail *peopletest.Mailer
}

func newSignInEnv(t *testing.T) *signInEnv {
	t.Helper()
	e := &signInEnv{env: setup(t, nil), db: peopletest.NewStore(), mail: &peopletest.Mailer{}}
	sealer, err := people.NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.h.People = &people.Service{Store: e.db, Sealer: sealer, Mail: e.mail, Logger: e.h.Logger,
		AppURL: "https://app.example.com", TeamURL: "https://team.example.com"}
	e.mux = http.NewServeMux()
	e.h.Routes(e.mux)
	return e
}

// client is the sign-in pages as the client listener will serve them.
func (e *signInEnv) client() *env {
	c := &env{mux: http.NewServeMux(), h: e.h}
	e.h.signInRoutes(c.mux, people.SideClient)
	return c
}

func (e *signInEnv) person(email string, role people.Role) *peopletest.Person {
	return e.db.Add(email, role, personHash())
}

// enrolled is a team person with the code set up, and the secret of their app.
func (e *signInEnv) enrolled(email string) (*peopletest.Person, []byte) {
	p := e.person(email, people.RoleTeam)
	secret := people.NewTOTPSecret()
	p.Sealed, p.HasCode = e.h.People.Sealer.Seal(secret, p.ID), true
	return p, secret
}

// session signs p in without the pages.
func (e *signInEnv) session(t *testing.T, p *peopletest.Person, codeOK bool) string {
	t.Helper()
	token, hash := people.NewToken()
	if err := e.db.NewSession(context.Background(), p.ID, p.Password, hash, codeOK, time.Hour); err != nil {
		t.Fatal(err)
	}
	return token
}

// page is a browser opening a page.
func page(path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	return r
}

// submit is a browser sending one of our forms.
func submit(path string, kv ...string) *http.Request {
	form := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		form.Set(kv[i], kv[i+1])
	}
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Accept", "text/html")
	return r
}

func signed(r *http.Request, token string) *http.Request {
	r.AddCookie(&http.Cookie{Name: "pronto_session", Value: token})
	return r
}

func cookieOf(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "pronto_session" {
			return c
		}
	}
	return nil
}

func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, to string) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != to {
		t.Fatalf("got %d to %q, want 303 to %q", rec.Code, rec.Header().Get("Location"), to)
	}
}

func wantText(t *testing.T, rec *httptest.ResponseRecorder, status int, texts ...string) {
	t.Helper()
	body := html.UnescapeString(rec.Body.String())
	if rec.Code != status {
		t.Fatalf("code %d, want %d", rec.Code, status)
	}
	for _, text := range texts {
		if !strings.Contains(body, text) {
			t.Fatalf("page lacks %q:\n%s", text, body)
		}
	}
}

func TestSignIn_Page(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)

	// Act
	rec := e.do(page("/admin/signin"))
	client := e.client().do(page("/admin/signin"))

	// Assert: it needs no cookie and carries the headers.
	wantText(t, rec, http.StatusOK, "Sign in", `autocomplete="username"`, `autocomplete="current-password"`,
		"Forgot your password?", "/admin?basic=1", "Use the shared admin password", `action="/admin/signin/lang"`)
	if h := rec.Header(); h.Get("Content-Security-Policy") != csp || h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers %v", h)
	}
	if strings.Contains(client.Body.String(), "shared admin password") {
		t.Fatal("the client address offers the shared password")
	}
}

func TestSignIn_Cookie(t *testing.T) {
	for host, secure := range map[string]bool{
		"pronto.example.com": true, "pronto.example.com:8443": true, "192.0.2.1": true, "localhost.example.com": true,
		"localhost": false, "localhost:8080": false, "127.0.0.1:8080": false, "[::1]:8080": false, "[::1]": false,
	} {
		t.Run(host, func(t *testing.T) {
			// Arrange
			e := newSignInEnv(t)
			e.person("owner@example.com", people.RoleOwner)
			r := submit("/admin/signin", "email", "owner@example.com", "password", personPW)
			r.Host = host

			// Act
			rec := e.client().do(r)

			// Assert
			wantRedirect(t, rec, "/admin/inventory")
			c := cookieOf(rec)
			if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" || c.Domain != "" || c.Secure != secure || c.MaxAge <= 0 {
				t.Fatalf("cookie %+v, want secure=%v", c, secure)
			}
		})
	}
}

func TestSignIn_WrongPassword(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")

	// Act
	rec := e.do(submit("/admin/signin", "email", "team@example.com", "password", "not the password"))

	// Assert
	wantText(t, rec, http.StatusUnprocessableEntity, "Email or password is wrong.", `role="alert"`,
		`value="team@example.com"`, `aria-describedby="error"`)
	if cookieOf(rec) != nil || len(e.db.Sessions) != 0 || strings.Contains(rec.Body.String(), "not the password") {
		t.Fatal("a refused sign-in left a trace")
	}
}

func TestSignIn_CrossSitePostRefused(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")
	token := e.session(t, e.person("other@example.com", people.RoleTeam), true)
	in := submit("/admin/signin", "email", "team@example.com", "password", personPW)
	out := signed(submit("/admin/signout"), token)
	forgot := submit("/admin/forgot", "email", "team@example.com")
	for _, r := range []*http.Request{in, out, forgot} {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
	}

	// Act
	recIn, recOut, recForgot := e.do(in), e.do(out), e.do(forgot)
	_ = e.h.People.Close(context.Background())

	// Assert
	for _, rec := range []*httptest.ResponseRecorder{recIn, recOut, recForgot} {
		if rec.Code != http.StatusForbidden || cookieOf(rec) != nil {
			t.Fatalf("code %d", rec.Code)
		}
	}
	if len(e.db.Sessions) != 1 || len(e.db.Links) != 0 || len(e.mail.Sent) != 0 {
		t.Fatalf("sessions=%d links=%d mail=%d", len(e.db.Sessions), len(e.db.Links), len(e.mail.Sent))
	}
}

func TestSignIn_Limits(t *testing.T) {
	// Arrange: a session from before, then ten wrong tries from one address.
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, true)
	for i := range loginMaxFails {
		rec := e.do(from(submit("/admin/signin", "email", p.Email, "password", "wrong"), "203.0.113.5:1000"))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("try %d: %d", i+1, rec.Code)
		}
	}
	reads := e.db.EmailReads

	// Act
	locked := e.do(from(submit("/admin/signin", "email", p.Email, "password", personPW), "203.0.113.5:1000"))
	checked := e.db.EmailReads - reads
	elsewhere := e.do(from(submit("/admin/signin", "email", p.Email, "password", personPW), "198.51.100.7:1000"))
	stillIn := e.do(from(signed(page("/admin/providers"), token), "203.0.113.5:1000"))

	// Assert
	wantText(t, locked, http.StatusTooManyRequests, "Too many tries. Wait 10 minutes, then try again. Even the right password will not work until then.")
	if retry, err := strconv.Atoi(locked.Header().Get("Retry-After")); err != nil || retry <= 0 || checked != 0 {
		t.Fatalf("retry=%q password checks=%d", locked.Header().Get("Retry-After"), checked)
	}
	wantRedirect(t, elsewhere, "/admin/signin/code")
	if stillIn.Code != http.StatusOK {
		t.Fatalf("existing session: %d", stillIn.Code)
	}
}

func TestSignIn_SidesAreCountedApart(t *testing.T) {
	// Arrange: strangers use up the client side's allowance for everyone.
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	c := e.client()
	for i := range loginMaxFailsAll {
		e.h.loginsFor(people.SideClient).reserveLogin("198.18.0." + strconv.Itoa(i+1))
	}

	// Act
	client := c.do(from(submit("/admin/signin", "email", "x@example.com", "password", "wrong"), "192.0.2.9:1000"))
	team := e.do(from(submit("/admin/signin", "email", p.Email, "password", personPW), "192.0.2.9:1000"))
	shared := e.do(from(get(true), "192.0.2.10:1000"))

	// Assert
	if client.Code != http.StatusTooManyRequests || shared.Code != http.StatusOK {
		t.Fatalf("client=%d shared password=%d", client.Code, shared.Code)
	}
	wantRedirect(t, team, "/admin/signin/code")
}

func TestSignIn_Busy(t *testing.T) {
	// Arrange: the request is over before a turn to hash comes.
	e := newSignInEnv(t)
	e.enrolled("team@example.com")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act: a free turn and an ended request are both ready, so either may be
	// taken; ask until more were busy than one address may get wrong.
	busy := 0
	var rec, last *httptest.ResponseRecorder
	for i := 0; i < 200 && busy <= loginMaxFails; i++ {
		rec = e.do(from(submit("/admin/signin", "email", "team@example.com", "password", personPW).WithContext(ctx), "192.0.2.9:1000"))
		switch rec.Code {
		case http.StatusServiceUnavailable:
			busy, last = busy+1, rec
		case http.StatusSeeOther:
		default:
			t.Fatalf("request %d: %d after %d busy", i+1, rec.Code, busy)
		}
	}

	// Assert
	if busy <= loginMaxFails {
		t.Fatalf("only %d busy answers", busy)
	}
	wantText(t, last, http.StatusServiceUnavailable, "Busy right now. Try again in a moment.")
}

func TestSignIn_DatabaseErrorDoesNotCost(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")
	right := func() *http.Request {
		return from(submit("/admin/signin", "email", "team@example.com", "password", personPW), "192.0.2.9:1000")
	}
	e.db.EmailErr = errors.New("database gone")
	for i := range loginMaxFails + 1 {
		if rec := e.do(right()); rec.Code != http.StatusInternalServerError {
			t.Fatalf("try %d: %d", i+1, rec.Code)
		}
	}
	remembered := e.h.knownGood("192.0.2.9")
	e.db.EmailErr = nil

	// Act
	rec := e.do(right())

	// Assert: nothing was counted, and no address became a trusted one.
	wantRedirect(t, rec, "/admin/signin/code")
	if remembered {
		t.Fatal("an unchecked password made the address trusted")
	}
}

func TestSignIn_CodeStep(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	_, secret := e.enrolled("team@example.com")
	first := e.do(submit("/admin/signin", "email", "team@example.com", "password", personPW))
	wantRedirect(t, first, "/admin/signin/code")
	token := cookieOf(first).Value

	// Act
	form := e.do(signed(page("/admin/signin/code"), token))
	backupForm := e.do(signed(page("/admin/signin/code?backup=1"), token))
	wrong := e.do(signed(submit("/admin/signin/code", "code", "wrong"), token))
	right := e.do(signed(submit("/admin/signin/code", "code", peopletest.AppCode(secret, time.Now())), token))

	// Assert
	wantText(t, form, http.StatusOK, "Enter your code", `autocomplete="one-time-code"`, `inputmode="numeric"`, "Use a backup code")
	wantText(t, backupForm, http.StatusOK, `inputmode="text"`)
	wantText(t, wrong, http.StatusUnprocessableEntity, "That code is not right.", `role="alert"`, `aria-describedby="code-hint error"`)
	wantRedirect(t, right, "/admin")
	next := cookieOf(right).Value
	if next == token || e.do(signed(page("/admin/providers"), next)).Code != http.StatusOK {
		t.Fatal("the new token does not sign in")
	}
}

func TestSignIn_TooManyCodes(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, false)
	var rec *httptest.ResponseRecorder

	// Act
	for range 5 {
		rec = e.do(signed(submit("/admin/signin/code", "code", "wrong"), token))
	}
	after := e.do(signed(submit("/admin/signin/code", "code", "wrong"), token))

	// Assert
	wantRedirect(t, rec, "/admin/signin?why=codes")
	if c := cookieOf(rec); c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	wantRedirect(t, after, "/admin/signin")
	wantText(t, e.do(page("/admin/signin?why=codes")), http.StatusOK, "Too many wrong codes. Sign in again.")
}

func TestSignIn_Setup(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.person("new@example.com", people.RoleTeam)
	first := e.do(submit("/admin/signin", "email", p.Email, "password", personPW))
	wantRedirect(t, first, "/admin/signin/setup")
	token := cookieOf(first).Value

	// Act
	form := e.do(signed(page("/admin/signin/setup"), token))
	wrong := e.do(signed(submit("/admin/signin/setup", "code", "wrong"), token))
	body := form.Body.String()
	link := regexp.MustCompile(`href="(otpauth://[^"]+)"`).FindStringSubmatch(body)
	if link == nil {
		t.Fatalf("no authenticator link:\n%s", body)
	}
	address, err := url.Parse(html.UnescapeString(link[1]))
	if err != nil {
		t.Fatal(err)
	}
	text := address.Query().Get("secret")
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	done := e.do(signed(submit("/admin/signin/setup", "code", peopletest.AppCode(secret, time.Now())), token))

	// Assert
	grouped := "<span>" + strings.Join(regexp.MustCompile(`.{1,4}`).FindAllString(text, -1), "</span><span>") + "</span>"
	wantText(t, form, http.StatusOK, grouped, "Open in authenticator app", `autocomplete="one-time-code"`)
	wantText(t, wrong, http.StatusUnprocessableEntity, "That code is not right.", grouped)
	wantText(t, done, http.StatusOK, "Save your backup codes", "Continue")
	codes := regexp.MustCompile(`[a-z2-7]{4}(-[a-z2-7]{4}){3}`).FindAllString(done.Body.String(), -1)
	if len(codes) != 10 || strings.Contains(done.Body.String(), "signin/lang") {
		t.Fatalf("%d backup codes shown", len(codes))
	}
	next := cookieOf(done).Value
	// Never shown again.
	wantRedirect(t, e.do(signed(page("/admin/signin/setup"), next)), "/admin")
	if e.do(signed(page("/admin/providers"), next)).Code != http.StatusOK {
		t.Fatal("not signed in after setup")
	}
}

func TestAdmin_SessionWithoutCodeIsRefused(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, false)
	newP := e.person("new@example.com", people.RoleTeam)
	newToken := e.session(t, newP, false)
	change := signed(post(changedForm()), token)
	change.Header.Del("Authorization")
	before := e.store.Get()

	// Act
	pageRec := e.do(signed(page("/admin/providers"), token))
	newRec := e.do(signed(page("/admin/providers"), newToken))
	postRec := e.do(change)
	setupPage := e.do(signed(page("/admin/signin/setup"), newToken))
	codePage := e.do(signed(page("/admin/signin/code"), token))
	// Setup is not for someone who has a code already.
	otherApp := e.do(signed(page("/admin/signin/setup"), token))
	out := e.do(signed(submit("/admin/signout"), token))

	// Assert
	wantRedirect(t, pageRec, "/admin/signin/code")
	wantRedirect(t, newRec, "/admin/signin/setup")
	wantRedirect(t, postRec, "/admin/signin/code")
	if e.store.Get() != before {
		t.Fatal("a session without its code saved settings")
	}
	if setupPage.Code != http.StatusOK || codePage.Code != http.StatusOK {
		t.Fatalf("setup=%d code=%d", setupPage.Code, codePage.Code)
	}
	wantRedirect(t, otherApp, "/admin/signin/code")
	wantRedirect(t, out, "/admin/signin")
	if len(e.db.Sessions) != 1 {
		t.Fatalf("%d sessions after sign out", len(e.db.Sessions))
	}
}

func TestAdmin_ClientSessionRefused(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	token := e.session(t, e.person("owner@example.com", people.RoleOwner), true)
	change := signed(post(changedForm()), token)
	change.Header.Del("Authorization")
	before := e.store.Get()

	// Act
	rec := e.do(signed(page("/admin/providers"), token))
	changed := e.do(change)
	code := e.do(signed(page("/admin/signin/code"), token))

	// Assert
	wantRedirect(t, rec, "/admin/signin")
	wantRedirect(t, code, "/admin/signin")
	wantRedirect(t, changed, "/admin/signin")
	if e.store.Get() != before {
		t.Fatal("a client session saved settings")
	}
}

// The client listener refuses a team session, pending or not.
func TestRequirePerson(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	owner := e.person("owner@example.com", people.RoleOwner)
	team := e.person("team@example.com", people.RoleTeam)
	var seen []string
	h := e.h.requirePerson(people.SideClient, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		p, ok := personOf(r)
		if ok {
			seen = append(seen, p.Email+" "+actor(r))
		}
	}))
	do := func(token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, signed(page("/admin/inventory"), token))
		return rec
	}

	// Act
	ok := do(e.session(t, owner, true))
	teamRec := do(e.session(t, team, true))
	pending := do(e.session(t, team, false))
	none := do("made-up")

	// Assert
	if ok.Code != http.StatusOK || len(seen) != 1 || seen[0] != "owner@example.com owner@example.com" {
		t.Fatalf("code=%d seen=%q", ok.Code, seen)
	}
	for _, rec := range []*httptest.ResponseRecorder{teamRec, pending, none} {
		wantRedirect(t, rec, "/admin/signin")
	}
}

func TestAdmin_NoSessionGoesToSignIn(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	plain := httptest.NewRequest(http.MethodGet, "/admin/providers", nil)

	// Act
	browser := e.do(page("/admin/providers"))
	other := e.do(plain)
	wrong := e.do(wrongPassword("192.0.2.1:1000"))
	basic := e.do(page("/admin?basic=1"))

	// Assert
	wantRedirect(t, browser, "/admin/signin")
	for name, rec := range map[string]*httptest.ResponseRecorder{"no accept": other, "wrong password": wrong, "basic=1": basic} {
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
}

func TestAdmin_BasicQueryWithASessionShowsThePage(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, true)

	// Act
	rec := e.do(signed(page("/admin?basic=1"), token))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestAdmin_SharedPasswordStillWorks(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)

	// Act
	rec := e.do(get(true))

	// Assert: it names no person, so the menu has no name and no sign out.
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "/admin/signout") {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestAdmin_AccessOwnerStillWorks(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.AdminAccess = fakeID{"jwt-john": "john@example.com"}
	e.h.Owners = []string{"john@example.com"}
	r := page("/admin/providers")
	r.Header.Set(cfaccess.Header, "jwt-john")

	// Act
	rec := e.do(r)

	// Assert
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "/admin/signout") {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestAdmin_AccessNonOwnerNeedsOwnSession(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.AdminAccess = fakeID{"jwt-somchai": "somchai@example.com"}
	e.h.Owners = []string{"john@example.com"}
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, true)
	as := func(r *http.Request, jwt string) *http.Request {
		r.Header.Set(cfaccess.Header, jwt)
		return r
	}
	before := e.store.Get()

	// Act
	shared := e.do(as(post(changedForm()), "jwt-somchai"))
	basic := e.do(as(page("/admin?basic=1"), "jwt-somchai"))
	forged := e.do(as(signed(page("/admin/providers"), token), "jwt-forged"))
	own := e.do(as(signed(page("/admin/providers"), token), "jwt-somchai"))

	// Assert
	wantRedirect(t, shared, "/admin/signin")
	wantRedirect(t, basic, "/admin/signin")
	if forged.Code != http.StatusForbidden || own.Code != http.StatusOK || e.store.Get() != before {
		t.Fatalf("forged=%d own session=%d", forged.Code, own.Code)
	}
}

func TestActor_IsThePersonsEmail(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	ev := &memEvents{}
	e.h.Events = ev
	p, _ := e.enrolled("team@example.com")
	p.Name = "Somsri Example"
	token := e.session(t, p, true)
	change := signed(post(baseForm()), token)
	change.Header.Del("Authorization")

	// Act
	rec := e.do(change)

	// Assert
	wantRedirect(t, rec, "/admin/providers?saved=1")
	if len(ev.events) != 1 || ev.events[0].Actor != "team@example.com" {
		t.Fatalf("events %+v", ev.events)
	}
}

func TestAdmin_MenuNamesThePerson(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	named, _ := e.enrolled("team@example.com")
	named.Name = "Somsri Example"
	unnamed, _ := e.enrolled("other@example.com")

	// Act
	first := e.do(signed(page("/admin/providers"), e.session(t, named, true)))
	second := e.do(signed(page("/admin/providers"), e.session(t, unnamed, true)))

	// Assert: in the sidebar and in the phone menu.
	for rec, who := range map[*httptest.ResponseRecorder]string{first: "Somsri Example", second: "other@example.com"} {
		body := rec.Body.String()
		if strings.Count(body, `action="/admin/signout"`) != 2 || strings.Count(body, ">"+who+"<") != 2 {
			t.Errorf("%s is not named twice with a sign out button", who)
		}
	}
}

func TestSignOut(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, true)

	// Act
	rec := e.do(signed(submit("/admin/signout"), token))
	after := e.do(signed(page("/admin/providers"), token))

	// Assert
	wantRedirect(t, rec, "/admin/signin")
	if c := cookieOf(rec); c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
	wantRedirect(t, after, "/admin/signin")
}

func (e *signInEnv) link(t *testing.T, p *peopletest.Person) string {
	t.Helper()
	token, hash := people.NewToken()
	if err := e.db.NewLink(context.Background(), p.ID, people.LinkInvite, hash, "team@example.com", time.Hour); err != nil {
		t.Fatal(err)
	}
	return token
}

func TestWelcome_GetDoesNotUseLink(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.db.Add("owner@example.com", people.RoleOwner, "")
	token := e.link(t, p)
	c := e.client()
	gone := "This link has been used or has expired."

	// Act: a mail scanner opens it, then the person, who then uses it.
	first := c.do(page("/admin/welcome?t=" + token))
	second := c.do(page("/admin/welcome?t=" + token))
	short := c.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", "short"))
	set := c.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", personPW))
	again := c.do(page("/admin/welcome?t=" + token))
	reused := c.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", "another long password"))
	unknown := c.do(page("/admin/welcome?t=made-up"))

	// Assert
	wantText(t, first, http.StatusOK, "owner@example.com", `autocomplete="new-password"`, `value="`+token+`"`)
	wantText(t, second, http.StatusOK, `autocomplete="new-password"`)
	wantText(t, short, http.StatusUnprocessableEntity, "Use 12 to 128 characters.", `aria-describedby="password-hint error"`)
	wantRedirect(t, set, "/admin/signin?why=password")
	password := p.Password
	for _, rec := range []*httptest.ResponseRecorder{again, reused, unknown} {
		wantText(t, rec, http.StatusGone, gone)
	}
	if ok, err := people.CheckPassword(context.Background(), password, personPW); !ok || err != nil {
		t.Fatalf("password not set: %v", err)
	}
	wantText(t, c.do(page("/admin/signin?why=password")), http.StatusOK, "Password saved. Sign in with your new password.")
}

func TestWelcome_AsksForAName(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	c := e.client()
	p := e.db.Add("owner@example.com", people.RoleOwner, "")
	token := e.link(t, p)

	// Act
	open := c.do(page("/admin/welcome?t=" + token))
	thai := c.do(inThai(page("/admin/welcome?t=" + token)))
	without := c.do(submit("/admin/welcome", "t", token, "password", personPW))
	broken := c.do(submit("/admin/welcome", "t", token, "name", "<b>Mali\x07", "password", personPW))
	short := c.do(submit("/admin/welcome", "t", token, "name", "มะลิ <b>", "password", "short"))
	ours := c.do(submit("/admin/welcome", "t", token, "name", "Pronto Support", "password", personPW))
	unchanged := p.Name == "" && p.Password == "" && !e.db.Links[people.HashToken(token)].Used
	set := c.do(submit("/admin/welcome", "t", token, "name", " มะลิ ", "password", personPW))

	// Assert
	wantText(t, open, http.StatusOK, `name="name" type="text" autocomplete="name" required value=""`, "Customers may see this name.", `aria-describedby="name-hint"`)
	wantText(t, thai, http.StatusOK, "ลูกค้าอาจเห็นชื่อนี้")
	for _, rec := range []*httptest.ResponseRecorder{without, broken} {
		wantText(t, rec, http.StatusUnprocessableEntity, "Enter your name, up to 100 characters.", `aria-invalid="true" aria-describedby="name-hint error"`, `aria-describedby="password-hint"`)
	}
	wantText(t, ours, http.StatusUnprocessableEntity, "Only the Pronto team can use the name Pronto.", `aria-invalid="true" aria-describedby="name-hint error"`, `[aria-invalid="true"] {`)
	wantText(t, short, http.StatusUnprocessableEntity, `value="มะลิ <b>"`, `aria-describedby="name-hint"`, `aria-describedby="password-hint error"`)
	if !unchanged || strings.Contains(short.Body.String(), "<b>") {
		t.Error("a refused form changed something, or the name is not escaped")
	}
	wantRedirect(t, set, "/admin/signin?why=password")
	if p.Name != "มะลิ" {
		t.Errorf("name %q", p.Name)
	}
}

func TestWelcome_ResetShowsTheNameTheyHave(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.db.Add("owner@example.com", people.RoleOwner, personHash())
	p.Name = "Mali"
	token, hash := people.NewToken()
	if err := e.db.NewLink(context.Background(), p.ID, people.LinkReset, hash, p.Email, time.Hour); err != nil {
		t.Fatal(err)
	}

	// Act
	rec := e.client().do(page("/admin/welcome?t=" + token))

	// Assert
	wantText(t, rec, http.StatusOK, `autocomplete="name" required value="Mali"`)
}

// A link made for one address does nothing on the other.
func TestWelcome_OtherSideRefused(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.db.Add("owner@example.com", people.RoleOwner, "")
	token := e.link(t, p)

	// Act
	open := e.do(page("/admin/welcome?t=" + token))
	set := e.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", personPW))

	// Assert
	if open.Code != http.StatusGone || set.Code != http.StatusGone || p.Password != "" || e.db.Links[people.HashToken(token)].Used {
		t.Fatalf("open=%d set=%d password=%q", open.Code, set.Code, p.Password)
	}
}

func TestForgot(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")
	same := "If this email has an account, we sent a link. It works for 1 hour."

	// Act
	form := e.do(page("/admin/forgot"))
	known := e.do(from(submit("/admin/forgot", "email", "team@example.com"), "192.0.2.1:1"))
	unknown := e.do(from(submit("/admin/forgot", "email", "nobody@example.com"), "192.0.2.1:1"))
	if err := e.h.People.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	wantText(t, form, http.StatusOK, `autocomplete="username"`)
	wantText(t, known, http.StatusOK, same)
	wantText(t, unknown, http.StatusOK, same)
	if known.Body.String() != unknown.Body.String() || len(e.mail.Sent) != 1 {
		t.Fatalf("answers differ or %d emails", len(e.mail.Sent))
	}
}

func TestForgot_Limits(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	c := e.client()
	ask := func(mux *env, addr string) int {
		return mux.do(from(submit("/admin/forgot", "email", "nobody@example.com"), addr+":1")).Code
	}

	// Act: six from one address, then others until the overall limit.
	var one []int
	for range 6 {
		one = append(one, ask(e.env, "192.0.2.1"))
	}
	accepted := 0
	for i := range 40 {
		if ask(e.env, "198.18.0."+strconv.Itoa(i+1)) == http.StatusOK {
			accepted++
		}
	}
	otherSide := ask(c, "192.0.2.1")
	_ = e.h.People.Close(context.Background())

	// Assert: 30 a minute overall, and the refused sixth does not count.
	for i, code := range one {
		if want := map[bool]int{true: 200, false: 429}[i < 5]; code != want {
			t.Fatalf("request %d: %d", i+1, code)
		}
	}
	if accepted != 25 || otherSide != http.StatusOK {
		t.Fatalf("accepted=%d other side=%d", accepted, otherSide)
	}
}

func TestSignIn_Language(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.db.Add("owner@example.com", people.RoleOwner, "")
	token := e.link(t, p)
	c := e.client()

	// Act
	switched := c.do(submit("/admin/signin/lang", "lang", "th", "back", "/admin/forgot"))
	welcome := c.do(submit("/admin/signin/lang", "lang", "th", "back", "/admin/welcome", "t", token))
	outside := c.do(submit("/admin/signin/lang", "lang", "th", "back", "https://evil.example.com"))
	stillClosed := e.do(submit("/admin/lang", "lang", "th"))

	// Assert
	wantRedirect(t, switched, "/admin/forgot")
	wantRedirect(t, welcome, "/admin/welcome?t="+token)
	wantRedirect(t, outside, "/admin")
	wantRedirect(t, stillClosed, "/admin/signin")
	if len(switched.Result().Cookies()) != 1 || len(stillClosed.Result().Cookies()) != 0 {
		t.Fatal("the menu's switch worked without a sign-in")
	}
}

// Every page in both languages, to show no template fails.
func TestSignIn_PagesInBothLanguages(t *testing.T) {
	for lang, title := range map[string]string{"en": "Sign in", "th": "เข้าสู่ระบบ"} {
		t.Run(lang, func(t *testing.T) {
			// Arrange
			e := newSignInEnv(t)
			enrolled, _ := e.enrolled("team@example.com")
			fresh := e.person("new@example.com", people.RoleTeam)
			invited := e.db.Add("invited@example.com", people.RoleTeam, "")
			requests := map[string]*http.Request{
				"signin":  page("/admin/signin"),
				"code":    signed(page("/admin/signin/code"), e.session(t, enrolled, false)),
				"setup":   signed(page("/admin/signin/setup"), e.session(t, fresh, false)),
				"welcome": page("/admin/welcome?t=" + e.link(t, invited)),
				"gone":    page("/admin/welcome?t=made-up"),
				"forgot":  page("/admin/forgot"),
				"sent":    submit("/admin/forgot", "email", "nobody@example.com"),
				"failed":  submit("/admin/signin", "email", "nobody@example.com", "password", "x"),
			}

			for name, r := range requests {
				// Act
				r.Header.Set("Accept-Language", lang)
				rec := e.do(r)

				// Assert
				body := rec.Body.String()
				if !strings.Contains(body, `<html lang="`+lang+`"`) || !strings.HasSuffix(strings.TrimSpace(body), "</html>") {
					t.Errorf("%s: %d %s", name, rec.Code, body)
				}
				if name == "signin" && !strings.Contains(body, title) {
					t.Errorf("%s lacks %q", name, title)
				}
			}
			_ = e.h.People.Close(context.Background())
		})
	}
}

// With no People, /admin is as it was.
func TestAdmin_WithoutPeopleNothingChanges(t *testing.T) {
	// Arrange
	e := setup(t, nil)

	// Act
	closed := e.do(page("/admin/providers"))
	signIn := e.do(page("/admin/signin"))

	// Assert
	if closed.Code != http.StatusUnauthorized || signIn.Code != http.StatusNotFound {
		t.Fatalf("page=%d signin=%d", closed.Code, signIn.Code)
	}
}

// changedForm would change the model, so a refused save can be told apart.
func changedForm() url.Values {
	form := baseForm()
	form.Set("primary_model", "changed/model")
	return form
}

// A browser must not be asked for a password by a form post: it would collect
// the person's own and send it to Basic Auth.
func TestAdmin_PostWithoutSessionGoesToSignIn(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	anonymous := func(token string) *http.Request {
		r := post(changedForm())
		r.Header.Del("Authorization")
		if token != "" {
			signed(r, token)
		}
		return r
	}
	wrong := post(changedForm())
	wrong.SetBasicAuth(Username, "nope")
	before := e.store.Get()

	// Act
	none := e.do(anonymous(""))
	stale := e.do(anonymous("made-up"))
	password := e.do(wrong)

	// Assert
	for _, rec := range []*httptest.ResponseRecorder{none, stale} {
		wantRedirect(t, rec, "/admin/signin")
		if rec.Header().Get("WWW-Authenticate") != "" {
			t.Fatal("asked for a password")
		}
	}
	if password.Code != http.StatusUnauthorized || e.store.Get() != before {
		t.Fatalf("wrong password: %d", password.Code)
	}
}

func TestAdmin_SessionReadFailureLetsNobodyIn(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	team, _ := e.enrolled("team@example.com")
	done := e.session(t, team, true)
	waiting := e.session(t, team, false)
	owner := e.session(t, e.person("owner@example.com", people.RoleOwner), true)
	reached := false
	client := e.h.requirePerson(people.SideClient, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	withPassword := signed(get(true), done)
	save := signed(post(changedForm()), done)
	before := e.store.Get()
	e.db.SessionErr = errors.New("database gone")

	// Act
	clientRec := httptest.NewRecorder()
	client.ServeHTTP(clientRec, signed(page("/admin/inventory"), owner))
	answers := map[string]*httptest.ResponseRecorder{
		"admin page":        e.do(signed(page("/admin/providers"), done)),
		"with the password": e.do(withPassword),
		"save":              e.do(save),
		"client page":       clientRec,
		"sign-in page":      e.do(signed(page("/admin/signin"), done)),
		"code page":         e.do(signed(page("/admin/signin/code"), waiting)),
		"code":              e.do(signed(submit("/admin/signin/code", "code", "123456"), waiting)),
		"setup page":        e.do(signed(page("/admin/signin/setup"), waiting)),
	}

	// Assert: the cookie stays, to work again when the database is back.
	for name, rec := range answers {
		if rec.Code != http.StatusInternalServerError || cookieOf(rec) != nil {
			t.Errorf("%s: %d, cookie %v", name, rec.Code, cookieOf(rec))
		}
	}
	if reached || e.store.Get() != before || len(e.db.Sessions) != 3 {
		t.Fatalf("reached=%v sessions=%d", reached, len(e.db.Sessions))
	}
}

func TestSignOut_NotEnded(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, true)
	e.db.EndErr = errors.New("database gone")

	// Act
	failed := e.do(signed(submit("/admin/signout"), token))
	e.db.EndErr = people.ErrNotFound
	gone := e.do(signed(submit("/admin/signout"), token))

	// Assert
	wantText(t, failed, http.StatusInternalServerError, "Something went wrong.", `action="/admin/signout"`)
	if cookieOf(failed) != nil {
		t.Fatal("the cookie was cleared while the session lives on")
	}
	wantRedirect(t, gone, "/admin/signin")
	if c := cookieOf(gone); c == nil || c.MaxAge >= 0 {
		t.Fatalf("cookie not cleared: %+v", c)
	}
}

func TestSignIn_HourlyCodeLimit(t *testing.T) {
	// Arrange: twenty wrong codes, five a session.
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	for range 4 {
		token := e.session(t, p, false)
		for range 5 {
			e.do(signed(submit("/admin/signin/code", "code", "wrong"), token))
		}
	}

	// Act
	rec := e.do(signed(submit("/admin/signin/code", "code", "wrong"), e.session(t, p, false)))
	thai := page("/admin/signin?why=hour")
	thai.Header.Set("Accept-Language", "th")

	// Assert
	wantRedirect(t, rec, "/admin/signin?why=hour")
	wantText(t, e.do(page("/admin/signin?why=hour")), http.StatusOK, "Too many wrong codes. Try again in an hour.")
	wantText(t, e.do(thai), http.StatusOK, "ใส่รหัสผิดหลายครั้งเกินไป กรุณาลองใหม่ในอีกหนึ่งชั่วโมง")
}

func TestSignIn_SharedPasswordLinkHiddenFromOutsider(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.AdminAccess = fakeID{"jwt-john": "john@example.com", "jwt-somchai": "somchai@example.com"}
	e.h.Owners = []string{"john@example.com"}
	with := func(jwt string) string {
		r := page("/admin/signin")
		if jwt != "" {
			r.Header.Set(cfaccess.Header, jwt)
		}
		return e.do(r).Body.String()
	}

	// Act
	outsider, owner, tunnel := with("jwt-somchai"), with("jwt-john"), with("")

	// Assert
	const link = `href="/admin?basic=1"`
	if strings.Contains(outsider, link) || !strings.Contains(owner, link) || !strings.Contains(tunnel, link) {
		t.Fatalf("outsider=%v owner=%v tunnel=%v", strings.Contains(outsider, link), strings.Contains(owner, link), strings.Contains(tunnel, link))
	}
}

// Every touch target is at least 44px, and every label has its control.
func TestSignIn_Accessibility(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	token := e.session(t, e.person("new@example.com", people.RoleTeam), false)

	// Act
	body := e.do(signed(page("/admin/signin/setup"), token)).Body.String()

	// Assert
	if !strings.Contains(body, ".auth form.lang button { width: auto; margin: 0; min-height: 44px; }") {
		t.Error("the language buttons are shorter than 44px")
	}
	if strings.Contains(body, "<label>") {
		t.Error("a label without a control")
	}
}

func TestSignIn_OnlyAPlainFormIsRead(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")
	for name, mux := range map[string]*env{"team": e.env, "client": e.client()} {
		t.Run(name, func(t *testing.T) {
			// Act: more posts than an address has tries.
			for range loginMaxFails + 1 {
				r := submit("/admin/signin", "email", "team@example.com", "password", "not the password")
				r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
				if rec := mux.do(r); rec.Code != http.StatusUnsupportedMediaType {
					t.Fatalf("code %d, want 415", rec.Code)
				}
			}

			// Assert: no password was looked at and no try was spent.
			if e.db.EmailReads != 0 {
				t.Fatalf("%d emails read", e.db.EmailReads)
			}
			rec := mux.do(submit("/admin/signin", "email", "team@example.com", "password", "not the password"))
			e.db.EmailReads = 0
			wantText(t, rec, http.StatusUnprocessableEntity, "Email or password is wrong.")
		})
	}
}

// With mail off no link can reach anyone, so the page must not say one did, and
// must still not tell whether the email has an account.
func TestForgot_NoMail(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.People.Mail = nil
	e.enrolled("team@example.com")
	off := "Email is not switched on here. Ask your Pronto contact for a new invitation."

	// Act
	form := e.do(page("/admin/forgot"))
	known := e.do(from(submit("/admin/forgot", "email", "team@example.com"), "192.0.2.1:1"))
	unknown := e.do(from(submit("/admin/forgot", "email", "nobody@example.com"), "192.0.2.1:1"))
	var last int
	for range 4 {
		last = e.do(from(submit("/admin/forgot", "email", "nobody@example.com"), "192.0.2.1:1")).Code
	}
	if err := e.h.People.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Assert
	wantText(t, form, http.StatusOK, off)
	wantText(t, known, http.StatusOK, off)
	wantText(t, unknown, http.StatusOK, off)
	if known.Body.String() != unknown.Body.String() || last != http.StatusTooManyRequests || len(e.db.Links) != 0 {
		t.Fatalf("same=%v, sixth=%d, links=%d", known.Body.String() == unknown.Body.String(), last, len(e.db.Links))
	}
	for _, rec := range []string{form.Body.String(), known.Body.String()} {
		if strings.Contains(rec, "we sent a link") || strings.Contains(rec, "We email you a link") {
			t.Fatalf("the page promises a link:\n%s", rec)
		}
	}
}

// The script only adds comfort, so the pages may load it, but it has to be
// there for someone who is not signed in yet, on both addresses.
func TestSignIn_ScriptIsServedToAnyone(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	for name, mux := range map[string]*env{"team": e.env, "client": e.client()} {
		t.Run(name, func(t *testing.T) {
			// Act
			signIn := mux.do(page("/admin/signin"))
			script := mux.do(page("/admin/static/admin.js"))

			// Assert
			wantText(t, signIn, http.StatusOK, `<script src="/admin/static/admin.js" defer></script>`)
			if strings.Count(signIn.Body.String(), "<script") != 2 {
				t.Fatal("more than our own two scripts")
			}
			if h := script.Header(); script.Code != http.StatusOK || h.Get("Content-Security-Policy") != csp || !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") {
				t.Fatalf("script %d %v", script.Code, h)
			}
		})
	}
}

// A sign-in form is not a draft: leaving it must not ask "Leave site?".
func TestSignIn_FormsDoNotWarnAboutUnsavedChanges(t *testing.T) {
	// Arrange
	src, err := pageFS.ReadFile("signin.html")
	if err != nil {
		t.Fatal(err)
	}

	// Act
	forms := regexp.MustCompile(`<form method="post" action="/admin/(?:signin|signin/code|signin/setup|welcome|forgot)"[^>]*>`).FindAllString(string(src), -1)

	// Assert
	if len(forms) != 5 {
		t.Fatalf("%d forms", len(forms))
	}
	for _, f := range forms {
		if !strings.Contains(f, "data-no-warn") {
			t.Errorf("%s warns", f)
		}
	}
}

// drawnModules reads a QR code back from qrSVG's path, quiet zone included.
func drawnModules(t *testing.T, svg string) (dark map[[2]int]bool, side int) {
	t.Helper()
	box := regexp.MustCompile(`viewBox="0 0 (\d+) (\d+)"`).FindStringSubmatch(svg)
	path := regexp.MustCompile(`fill="#000" d="([^"]+)"`).FindStringSubmatch(svg)
	if box == nil || box[1] != box[2] || path == nil || !strings.Contains(svg, `fill="#fff" d="M0 0h`+box[1]+`v`+box[1]+`H0z"`) {
		t.Fatalf("not a black on white square:\n%s", svg)
	}
	side, _ = strconv.Atoi(box[1])
	dark = map[[2]int]bool{}
	for _, m := range regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`).FindAllStringSubmatch(path[1], -1) {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		n, _ := strconv.Atoi(m[3])
		for i := range n {
			dark[[2]int{x + i, y}] = true
		}
	}
	return dark, side
}

func TestSignIn_SetupQRCodeIsThisSessionsLink(t *testing.T) {
	// Arrange: two people setting up, so two different links.
	e := newSignInEnv(t)
	appLink := regexp.MustCompile(`href="(otpauth://[^"]+)"`)
	var links []string
	for _, email := range []string{"first@example.com", "second+x@example.com"} {
		token := e.session(t, e.person(email, people.RoleTeam), false)

		// Act
		rec := e.do(signed(page("/admin/signin/setup"), token))

		// Assert: module for module what the encoder makes of this link.
		body := rec.Body.String()
		link := html.UnescapeString(appLink.FindStringSubmatch(body)[1])
		links = append(links, link)
		want, err := qr.Encode(link, qr.M)
		if err != nil {
			t.Fatal(err)
		}
		dark, side := drawnModules(t, body[strings.Index(body, `<div class="qr"`):])
		if side != want.Size+8 {
			t.Fatalf("side %d, want %d with a quiet zone of 4", side, want.Size+8)
		}
		for y := range side {
			for x := range side {
				if dark[[2]int{x, y}] != want.Black(x-4, y-4) {
					t.Fatalf("module %d,%d differs", x, y)
				}
			}
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Location") != "" {
			t.Fatalf("headers %v", rec.Header())
		}
		wantText(t, rec, http.StatusOK, `role="img" aria-label="QR code for your authenticator app.`, `data-copy="setup-key"`)
		// The link is in the button only: no picture address carries it.
		if n := strings.Count(body, "otpauth:"); n != 1 || strings.Contains(body, "<img") {
			t.Fatalf("the link is on the page %d times", n)
		}
	}
	if links[0] == links[1] {
		t.Fatal("two people got one link")
	}
}

func TestSignIn_SetupLeavesNoSecretInTheLog(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	var log bytes.Buffer
	e.h.Logger = slog.New(slog.NewTextHandler(&log, nil))
	e.h.People.Logger = e.h.Logger
	token := e.session(t, e.person("new@example.com", people.RoleTeam), false)

	// Act
	body := e.do(signed(page("/admin/signin/setup"), token)).Body.String()

	// Assert
	secret := regexp.MustCompile(`secret=([A-Z2-7]+)`).FindStringSubmatch(body)
	if secret == nil || strings.Contains(log.String(), secret[1]) || strings.Contains(log.String(), "otpauth") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestSignIn_BackupCodesPage(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.person("new@example.com", people.RoleTeam)
	token := e.session(t, p, false)
	e.do(signed(page("/admin/signin/setup"), token))
	secret, err := e.h.People.Sealer.Open(p.Sealed, p.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	rec := e.do(signed(submit("/admin/signin/setup", "code", peopletest.AppCode(secret, time.Now())), token))

	// Assert: what Copy all copies (the text of the list) is ten lines.
	wantText(t, rec, http.StatusOK, `data-copy="backup-codes"`, "Copy all")
	body := rec.Body.String()
	list := regexp.MustCompile(`(?s)<ul[^>]*id="backup-codes">(.*?)</ul>`).FindStringSubmatch(body)
	if list == nil {
		t.Fatal("no list")
	}
	text := regexp.MustCompile(`<[^>]+>`).ReplaceAllString(list[1], "")
	if !regexp.MustCompile(`^([a-z2-7-]{19}\n){9}[a-z2-7-]{19}$`).MatchString(text) {
		t.Fatalf("copied text %q", text)
	}
	// Continue is a plain form that sends nothing but needs the tick.
	form := regexp.MustCompile(`(?s)<form method="get" action="/admin">.*?</form>`).FindString(body)
	if !strings.Contains(form, `<input id="saved" type="checkbox" required>I saved these codes`) || strings.Contains(form, "name=") {
		t.Fatalf("form %q", form)
	}
}

func TestSignIn_CodePageSaysWhoCanReset(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	token := e.session(t, p, false)

	for _, path := range []string{"/admin/signin/code", "/admin/signin/code?backup=1"} {
		// Act
		rec := e.do(signed(page(path), token))

		// Assert
		wantText(t, rec, http.StatusOK, "Lost your phone and your backup codes? Ask a Pronto teammate to reset your code.")
	}
}

func TestSignIn_ShowPasswordNeedsScript(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	invited := e.db.Add("invited@example.com", people.RoleTeam, "")

	for path, autocomplete := range map[string]string{"/admin/signin": "current-password", "/admin/welcome?t=" + e.link(t, invited): "new-password"} {
		// Act
		rec := e.do(page(path))

		// Assert: a password field for password managers, the button hidden.
		wantText(t, rec, http.StatusOK, `type="password" autocomplete="`+autocomplete+`"`,
			`<button type="button" data-show-password="password" hidden>Show password</button>`)
	}
}

func TestWelcome_SaysWhatTheInvitationIsTo(t *testing.T) {
	for name, c := range map[string]struct {
		role     people.Role
		accounts []int64
		want     string
	}{
		"staff":              {people.RoleStaff, []int64{3}, "You are invited to Real Estate Demo as staff."},
		"owner of two":       {people.RoleOwner, []int64{3, 5}, "You are invited to Real Estate Demo, <Shop> as owner."},
		"no known name":      {people.RoleStaff, []int64{9}, "You are invited as staff."},
		"one of two known":   {people.RoleStaff, []int64{3, 9}, "You are invited to Real Estate Demo as staff."},
		"the Pronto team":    {people.RoleTeam, nil, "You are invited to the Pronto team."},
		"no business at all": {people.RoleStaff, nil, "You are invited as staff."},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newSignInEnv(t)
			e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 3, Name: "Real Estate Demo"}, {ID: 4, Name: "Rival Co"}, {ID: 5, Name: "<Shop>"}}}
			p := e.db.Add("invited@example.com", c.role, "")
			p.Accounts = c.accounts
			mux := e.client()
			if c.role == people.RoleTeam {
				mux = e.env
			}
			token := e.link(t, p)

			// Act
			open := mux.do(page("/admin/welcome?t=" + token))
			short := mux.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", "short"))

			// Assert
			wantText(t, open, http.StatusOK, c.want)
			wantText(t, short, http.StatusUnprocessableEntity, c.want)
			if body := open.Body.String(); strings.Contains(body, "Rival Co") || strings.Contains(body, "<Shop>") || strings.Contains(body, "Business 9") {
				t.Fatal("the page names another business or a number, or a name is not escaped")
			}
		})
	}
}

func TestWelcome_BusinessNamesUnreadable(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.Places = &fakePlaces{err: errors.New("database gone")}
	p := e.db.Add("invited@example.com", people.RoleStaff, "")
	p.Accounts = []int64{3}

	// Act
	rec := e.client().do(page("/admin/welcome?t=" + e.link(t, p)))

	// Assert
	wantText(t, rec, http.StatusOK, "You are invited as staff.", `autocomplete="new-password"`)
}

func TestWelcome_OnlyAWorkingInvitationSaysAnything(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 3, Name: "Real Estate Demo"}}}
	p := e.db.Add("owner@example.com", people.RoleOwner, "")
	p.Accounts = []int64{3}
	c := e.client()
	used, expired := e.link(t, p), e.link(t, p)
	e.db.Links[people.HashToken(used)].Used = true
	e.db.Links[people.HashToken(expired)].Used, e.db.Links[people.HashToken(expired)].Expired = false, true
	reset, hash := people.NewToken()
	if err := e.db.NewLink(context.Background(), p.ID, people.LinkReset, hash, p.Email, time.Hour); err != nil {
		t.Fatal(err)
	}

	// Act
	gone := map[string]*httptest.ResponseRecorder{
		"used":       c.do(page("/admin/welcome?t=" + used)),
		"expired":    c.do(page("/admin/welcome?t=" + expired)),
		"invented":   c.do(page("/admin/welcome?t=made-up")),
		"other side": e.do(page("/admin/welcome?t=" + reset)),
	}
	resetPage := c.do(page("/admin/welcome?t=" + reset))

	// Assert
	wantText(t, resetPage, http.StatusOK, "owner@example.com", `autocomplete="new-password"`)
	if body := resetPage.Body.String(); strings.Contains(body, "invited") || strings.Contains(body, "Real Estate Demo") {
		t.Fatal("a reset link speaks of an invitation")
	}
	for name, rec := range gone {
		wantText(t, rec, http.StatusGone, "This link has been used or has expired.")
		for _, secret := range []string{"Real Estate Demo", "owner@example.com", "invited", "owner"} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("%s: the page shows %q", name, secret)
			}
		}
	}
}

func TestForgot_SentPageReplacesTheForm(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	e.enrolled("team@example.com")

	// Act
	rec := e.do(submit("/admin/forgot", "email", "team@example.com"))
	_ = e.h.People.Close(context.Background())

	// Assert
	wantText(t, rec, http.StatusOK, "<h1>Check your email</h1>", "If this email has an account, we sent a link. It works for 1 hour.",
		"Look in the spam folder too.", `<a href="/admin/forgot">Use another email</a>`, `<a href="/admin/signin">Back to sign in</a>`)
	if body := rec.Body.String(); strings.Contains(body, "team@example.com") || strings.Contains(body, `type="email"`) || rec.Header().Get("Location") != "" {
		t.Fatal("the email is repeated or the form is still there")
	}
}
