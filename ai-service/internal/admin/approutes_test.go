package admin

import (
	"bytes"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/cfaccess"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/places"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/spend"
)

// The address clients use: only their pages, only their business.
// Issue: DEV-Johnstocker/chatwoot#1

type appEnv struct {
	*signInEnv
	app *http.ServeMux
	inv *fakeInventory
}

// newAppEnv serves both addresses over sampleInventory: business 3 is the
// client's, business 4 is somebody else's. Neither is 1, the pages' default.
func newAppEnv(t *testing.T) *appEnv {
	t.Helper()
	e := &appEnv{signInEnv: newSignInEnv(t), app: http.NewServeMux(), inv: sampleInventory()}
	e.inv.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1000000,
		ProposedBy: "proposer@example.com", Status: inventory.ProposalPending}}
	e.h.Inventory = e.inv
	e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 1, Name: "Default Co"}, {ID: 3, Name: "Sample Land Co"}, {ID: 4, Name: "Rival Land Co"}, {ID: 5, Name: "Second Shop Co"}}}
	e.h.Spend = &fakeSpend{warnings: []spend.Status{{AccountID: 4, Period: "day", Cap: 10, Spent: 12, Percent: 120, Level: 100}}}
	e.h.AppRoutes(e.app)
	return e
}

func (e *appEnv) member(email string, role people.Role, accounts ...int64) *peopletest.Person {
	p := e.person(email, role)
	p.Accounts = accounts
	return p
}

// open sends r to the client address as p.
func (e *appEnv) open(t *testing.T, p *peopletest.Person, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	return serve(e.app, signed(r, e.session(t, p, true)))
}

// untouched proves a refused request reached the inventory in no way.
func (e *appEnv) untouched(t *testing.T) {
	t.Helper()
	if e.inv.calls != 0 || len(e.inv.writes) != 0 {
		t.Fatalf("a refused request reached the inventory: %d calls, writes %v", e.inv.calls, e.inv.writes)
	}
}

// inventoryForm is a valid form for every action of the page.
func inventoryForm(action string) []string {
	return []string{"action", action, "account", "3", "collection", "1", "item", "10", "status", "sold", "price", "1100000", "proposal", "1",
		"name", "New Hill", "kind", "land", "unit", "sq_wah", "csv", "code,size,price\nZ-1,50,100\n", "filename", "z.csv"}
}

// appPaths are the pages of the client address.
var appPaths = []string{"/", "/admin", "/admin/inventory", "/admin/static/admin.js", "/admin/theme", "/admin/lang",
	"/admin/inbox", "/admin/inbox/changed", "/admin/inbox/{chat}", "/admin/inbox/{chat}/customer", "/admin/inbox/{chat}/files/{message}/{file}",
	"/admin/inbox/{chat}/take", "/admin/inbox/{chat}/give", "/admin/inbox/{chat}/close", "/admin/inbox/{chat}/name", "/admin/inbox/{chat}/send",
	"/admin/signin", "/admin/signin/code", "/admin/signin/setup", "/admin/signin/lang", "/admin/welcome", "/admin/forgot", "/admin/signout"}

// registeredPaths reads every path this package registers from its own code,
// so a page added later is covered without touching the test.
func registeredPaths(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`"(?:GET|POST|PUT|PATCH|DELETE) (/[^"]*)"|Handle(?:Func)?\("(/[^"]*)"`)
	var out []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "approutes.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(src), -1) {
			out = append(out, m[1]+m[2])
		}
	}
	slices.Sort(out)
	if out = slices.Compact(out); len(out) < 25 {
		t.Fatalf("found only %d paths; the pattern no longer matches the code", len(out))
	}
	return out
}

func TestApp_OnlyClientRoutes(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	paths := append(registeredPaths(t), "/mcp", "/webhooks/chatwoot", "/oauth/authorize", "/healthz", "/admin/", "/admin/inventory/", "/admin/nothing", "/nothing")

	for _, path := range paths {
		if slices.Contains(appPaths, path) {
			continue
		}
		for _, r := range []func() *http.Request{func() *http.Request { return page(path) }, func() *http.Request { return submit(path, "account", "3") }} {
			// Act
			in, out := e.open(t, owner, r()), serve(e.app, r())

			// Assert
			if in.Code != http.StatusNotFound || out.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d signed in, %d signed out, want 404", r().Method, path, in.Code, out.Code)
			}
		}
	}
	e.untouched(t)
}

func TestApp_ClientRoutesWork(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)

	// Act
	root := e.open(t, owner, page("/"))
	admin := e.open(t, owner, page("/admin"))
	script := e.open(t, owner, page("/admin/static/admin.js"))
	theme := e.open(t, owner, submit("/admin/theme", "theme", "dark", "back", "/admin/inventory", "account", "3"))
	lang := e.open(t, owner, submit("/admin/lang", "lang", "th", "back", "/admin/inventory", "account", "3"))
	inv := e.open(t, owner, page("/admin/inventory"))
	signIn := serve(e.app, page("/admin/signin"))

	// Assert
	wantRedirect(t, root, "/admin/inventory")
	wantRedirect(t, admin, "/admin/inventory")
	wantRedirect(t, theme, "/admin/inventory?account=3")
	wantRedirect(t, lang, "/admin/inventory?account=3")
	if script.Code != http.StatusOK || signIn.Code != http.StatusOK || inv.Code != http.StatusOK {
		t.Fatalf("script %d, sign in %d, inventory %d", script.Code, signIn.Code, inv.Code)
	}
	if h := inv.Header(); h.Get("Content-Security-Policy") != partsCSP || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", h)
	}
}

func TestApp_NoOtherWayIn(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	e.h.AdminAccess = fakeID{"jwt-john": "john@example.com"}
	e.h.Owners = []string{"john@example.com"}
	team, _ := e.enrolled("team@example.com")
	basic := func(r *http.Request) *http.Request { r.SetBasicAuth(Username, pw); return r }
	access := func(r *http.Request) *http.Request { r.Header.Set(cfaccess.Header, "jwt-john"); return r }
	teamSession := func(r *http.Request) *http.Request { return signed(r, e.session(t, team, true)) }
	nobody := func(r *http.Request) *http.Request { return r }

	for name, as := range map[string]func(*http.Request) *http.Request{"shared password": basic, "access owner": access, "team session": teamSession, "nobody": nobody} {
		for _, path := range []string{"/", "/admin", "/admin?basic=1", "/admin/inventory", "/admin/inventory?account=3"} {
			t.Run(name+" "+path, func(t *testing.T) {
				// Act and Assert
				wantRedirect(t, serve(e.app, as(page(path))), "/admin/signin")
			})
		}
		t.Run(name+" posts", func(t *testing.T) {
			for _, path := range []string{"/admin/inventory", "/admin/theme", "/admin/lang"} {
				wantRedirect(t, serve(e.app, as(submit(path, inventoryForm("status")...))), "/admin/signin")
			}
		})
	}
	e.untouched(t)
}

func TestApp_TeamPasswordRefused(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	e.enrolled("team@example.com")

	// Act
	rec := serve(e.app, submit("/admin/signin", "email", "team@example.com", "password", personPW))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || cookieOf(rec) != nil || len(e.db.Sessions) != 0 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestApp_OwnTryCounter(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	wrong := func() *http.Request {
		return submit("/admin/signin", "email", "nobody@example.com", "password", "not the password")
	}

	// Act: use up the client side's tries from one address.
	for range loginMaxFails {
		serve(e.app, wrong())
	}

	// Assert: the team address still answers.
	if client, team := serve(e.app, wrong()), e.do(wrong()); client.Code != http.StatusTooManyRequests || team.Code != http.StatusUnprocessableEntity {
		t.Fatalf("client %d, team %d", client.Code, team.Code)
	}
}

func TestApp_OtherBusinessRefused(t *testing.T) {
	status := func(extra string) string { return "action=status&collection=1&item=10&status=sold" + extra }
	for name, c := range map[string]struct{ query, form string }{
		"address":                    {query: "?account=4"},
		"address, then own":          {query: "?account=4&account=3"},
		"address, after own":         {query: "?account=3&account=4"},
		"address, empty":             {query: "?account="},
		"address, not a number":      {query: "?account=3x"},
		"address, negative":          {query: "?account=-3"},
		"address, zero":              {query: "?account=0"},
		"address, too big":           {query: "?account=99999999999999999999"},
		"form":                       {form: status("&account=4")},
		"form, then own":             {form: status("&account=4&account=3")},
		"form, after own":            {form: status("&account=3&account=4")},
		"form, empty":                {form: status("&account=")},
		"form, not a number":         {form: status("&account=three")},
		"own address, other form":    {query: "?account=3", form: status("&account=4")},
		"other address, own form":    {query: "?account=4", form: status("&account=3")},
		"other address, no form one": {query: "?account=4", form: status("")},
	} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/admin/inventory", "/admin/theme", "/admin/lang"} {
				if c.form == "" && path != "/admin/inventory" {
					continue
				}
				// Arrange
				e := newAppEnv(t)
				staff := e.member("staff@example.com", people.RoleStaff, 3)
				r := page(path + c.query)
				if c.form != "" {
					r = httptest.NewRequest(http.MethodPost, path+c.query, strings.NewReader(c.form))
					r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					r.Header.Set("Sec-Fetch-Site", "same-origin")
				}

				// Act
				rec := e.open(t, staff, r)

				// Assert
				if rec.Code != http.StatusNotFound || len(rec.Result().Cookies()) != 0 {
					t.Fatalf("%s: code %d, cookies %v", path, rec.Code, rec.Result().Cookies())
				}
				e.untouched(t)
			}
		})
	}
}

func TestApp_OtherBusinessIDsRefused(t *testing.T) {
	// Item 20, collection 2 and proposal 2 are business 4's.
	for name, c := range map[string]struct {
		role people.Role
		form []string
	}{
		"item status":   {people.RoleStaff, []string{"action", "status", "collection", "1", "item", "20", "status", "sold"}},
		"item price":    {people.RoleStaff, []string{"action", "propose", "collection", "2", "item", "20", "price", "1"}},
		"proposal":      {people.RoleOwner, []string{"action", "confirm", "collection", "2", "proposal", "2"}},
		"proposal, no":  {people.RoleOwner, []string{"action", "reject", "collection", "2", "proposal", "2"}},
		"no such thing": {people.RoleOwner, []string{"action", "confirm", "collection", "99", "proposal", "99"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			e.inv.proposals = append(e.inv.proposals, inventory.Proposal{ID: 2, AccountID: 4, ItemID: 20, ItemCode: "X-1", OldPrice: 500000, NewPrice: 1,
				ProposedBy: "rival@example.com", Status: inventory.ProposalPending})
			p := e.member("person@example.com", c.role, 3)

			// Act
			rec := e.open(t, p, submit("/admin/inventory", c.form...))

			// Assert
			if rec.Code != http.StatusUnprocessableEntity || len(e.inv.writes) != 0 {
				t.Fatalf("code %d, writes %v", rec.Code, e.inv.writes)
			}
			wantNothingOfRival(t, rec.Body.String())
		})
	}
}

// wantNothingOfRival fails when the page tells anything about business 4.
func wantNothingOfRival(t *testing.T, body string) {
	t.Helper()
	for _, secret := range []string{"Rival Land Co", "Other Hill", "X-1", "rival@example.com", "account=4", "(#4)", `value="4"`, `value="20"`, "collection=2", "Account 4", "Default Co"} {
		if strings.Contains(body, secret) {
			t.Errorf("the page shows %q of another business", secret)
		}
	}
}

func TestApp_BusinessFilledIn(t *testing.T) {
	cookie := func(r *http.Request) *http.Request {
		r.AddCookie(&http.Cookie{Name: "admin_account", Value: "4"})
		return r
	}
	t.Run("page", func(t *testing.T) {
		// Arrange
		e := newAppEnv(t)
		owner := e.member("owner@example.com", people.RoleOwner, 3)

		// Act
		rec := e.open(t, owner, cookie(page("/admin/inventory")))

		// Assert
		wantText(t, rec, http.StatusOK, "Sample Hill", `name="account" value="3"`)
		wantNothingOfRival(t, rec.Body.String())
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("cookies %v", rec.Result().Cookies())
		}
	})
	t.Run("asked for by number", func(t *testing.T) {
		// Arrange
		e := newAppEnv(t)
		owner := e.member("owner@example.com", people.RoleOwner, 3)

		// Act
		rec := e.open(t, owner, cookie(page("/admin/inventory?account=3")))

		// Assert: the choice is not kept in the cookie either.
		if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("code %d, cookies %v", rec.Code, rec.Result().Cookies())
		}
	})
	t.Run("form", func(t *testing.T) {
		// Arrange
		e := newAppEnv(t)
		staff := e.member("staff@example.com", people.RoleStaff, 3)

		// Act
		rec := e.open(t, staff, cookie(submit("/admin/inventory", "action", "status", "collection", "1", "item", "10", "status", "sold")))

		// Assert
		if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "account=3") || e.inv.items[0].Status != inventory.StatusSold {
			t.Fatalf("code %d to %q", rec.Code, rec.Header().Get("Location"))
		}
	})
}

func TestApp_InventoryActions(t *testing.T) {
	const yes, no = true, false
	table := map[string]map[people.Role]bool{
		"status":          {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: yes},
		"propose":         {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: yes},
		"confirm":         {people.RoleTeam: yes, people.RoleOwner: yes, people.RoleStaff: no},
		"reject":          {people.RoleTeam: yes, people.RoleOwner: yes, people.RoleStaff: no},
		"withdraw":        {people.RoleTeam: yes, people.RoleOwner: yes, people.RoleStaff: yes},
		"add_collection":  {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: no},
		"edit_collection": {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: no},
		"preview":         {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: no},
		"import":          {people.RoleTeam: yes, people.RoleOwner: no, people.RoleStaff: no},
		"delete_all":      {people.RoleTeam: no, people.RoleOwner: no, people.RoleStaff: no},
		"":                {people.RoleTeam: no, people.RoleOwner: no, people.RoleStaff: no},
	}
	for action, roles := range table {
		for role, allowed := range roles {
			t.Run(action+" by "+string(role), func(t *testing.T) {
				// Arrange: the team works on its own address.
				e := newAppEnv(t)
				p, mux := e.member("person@example.com", role, 3), e.app
				if role == people.RoleTeam {
					p.Accounts, mux = nil, e.mux
				}
				form := inventoryForm(action)
				if action == "propose" {
					e.inv.proposals = nil
				}
				if action == "withdraw" {
					e.inv.proposals[0].ProposedBy = p.Email
				}

				// Act
				rec := serve(mux, signed(submit("/admin/inventory", form...), e.session(t, p, true)))

				// Assert
				if !allowed {
					if rec.Code != http.StatusForbidden {
						t.Fatalf("code %d, want 403", rec.Code)
					}
					e.untouched(t)
					return
				}
				if want := map[bool]int{true: http.StatusOK, false: http.StatusSeeOther}[action == "preview"]; rec.Code != want {
					t.Fatalf("code %d, want %d: %s", rec.Code, want, rec.Body)
				}
				if action != "preview" && len(e.inv.writes) != 1 {
					t.Fatalf("writes %v", e.inv.writes)
				}
			})
		}
	}
	for _, role := range []people.Role{people.RoleTeam, people.RoleOwner, people.RoleStaff} {
		if !mayInventory(role, "view") {
			t.Errorf("%s may not view", role)
		}
	}
	for _, action := range []string{"view", "status", "propose", "confirm", "reject", "withdraw", "import"} {
		if mayInventory("auditor", action) || mayInventory("", action) {
			t.Errorf("an unknown role may %s", action)
		}
	}
}

func TestApp_OwnProposalRefused(t *testing.T) {
	// Arrange: proposed with the same email, written another way, on /admin.
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	e.inv.proposals[0].ProposedBy = "Owner@Example.com"

	// Act
	rec := e.open(t, owner, submit("/admin/inventory", inventoryForm("confirm")...))

	// Assert
	wantText(t, rec, http.StatusUnprocessableEntity, "You proposed this price change, so someone else must confirm it.")
	if len(e.inv.writes) != 0 || e.inv.items[0].PriceBaht != 990000 || e.inv.proposals[0].Status != inventory.ProposalPending {
		t.Fatal("a refused confirmation changed something")
	}
}

func TestApp_ProposalAcrossBothAddresses(t *testing.T) {
	// Arrange: the team proposes on its address.
	e := newAppEnv(t)
	e.inv.proposals = nil
	ev := &memEvents{}
	e.h.Events = ev
	team, _ := e.enrolled("team@example.com")
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	proposed := e.do(signed(submit("/admin/inventory", inventoryForm("propose")...), e.session(t, team, true)))

	// Act: the owner confirms on theirs.
	rec := e.open(t, owner, submit("/admin/inventory", inventoryForm("confirm")...))

	// Assert
	if proposed.Code != http.StatusSeeOther || rec.Code != http.StatusSeeOther || e.inv.items[0].PriceBaht != 1100000 {
		t.Fatalf("proposed %d, confirmed %d, price %d", proposed.Code, rec.Code, e.inv.items[0].PriceBaht)
	}
	if !slices.Equal(e.inv.actors, []string{"team@example.com", "owner@example.com"}) {
		t.Fatalf("recorded as %v", e.inv.actors)
	}
}

func TestApp_FormRefused(t *testing.T) {
	for name, c := range map[string]struct {
		kind, body, site string
		want             int
	}{
		"plain text":   {"text/plain", "action=status&item=10&status=sold", "same-origin", http.StatusUnsupportedMediaType},
		"json":         {"application/json", "{}", "same-origin", http.StatusUnsupportedMediaType},
		"no type":      {"", "action=status&item=10&status=sold", "same-origin", http.StatusUnsupportedMediaType},
		"too large":    {"application/x-www-form-urlencoded", "action=status&item=10&status=sold&note=" + strings.Repeat("x", 1<<20), "same-origin", http.StatusRequestEntityTooLarge},
		"broken":       {"application/x-www-form-urlencoded", "action=status&item=10&status=sold&note=%zz", "same-origin", http.StatusBadRequest},
		"another site": {"application/x-www-form-urlencoded", "action=status&item=10&status=sold", "cross-site", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/admin/inventory", "/admin/theme", "/admin/lang"} {
				// Arrange
				e := newAppEnv(t)
				staff := e.member("staff@example.com", people.RoleStaff, 3)
				r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(c.body))
				r.Header.Set("Sec-Fetch-Site", c.site)
				if c.kind != "" {
					r.Header.Set("Content-Type", c.kind)
				}

				// Act
				rec := e.open(t, staff, r)

				// Assert
				if rec.Code != c.want {
					t.Fatalf("%s: code %d, want %d", path, rec.Code, c.want)
				}
				e.untouched(t)
			}
		})
	}
}

func TestApp_UploadRefused(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	r := invUploadPost(t, map[string]string{"action": "status", "account": "3", "collection": "1", "item": "10", "status": "sold"}, "code,price\nA,1\n")

	// Act
	rec := e.open(t, staff, r)

	// Assert
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("code %d, want 415", rec.Code)
	}
	e.untouched(t)
}

func TestApp_PageShowsOnlyOwnBusiness(t *testing.T) {
	styles := regexp.MustCompile(`(?s)<style>.*?</style>`)
	links := regexp.MustCompile(`(?:href|action|src)="(/[^"?]*)`)
	for role, show := range map[people.Role]struct{ yes, no []string }{
		people.RoleOwner: {
			yes: []string{`value="confirm"`, `value="reject"`, "Confirm or reject price changes."},
			no:  []string{"Change status", "Change price", `type="checkbox"`, `value="propose"`, `value="status"`},
		},
		people.RoleStaff: {
			yes: []string{"Change status", "Change price", `type="checkbox"`, "An owner confirms each price change."},
			no:  []string{`value="confirm"`, `value="reject"`},
		},
	} {
		t.Run(string(role), func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			p := e.member("person@example.com", role, 3)
			p.Name = "Somsri Example"

			// Act
			rec := e.open(t, p, page("/admin/inventory"))

			// Assert
			wantText(t, rec, http.StatusOK, append(show.yes, "Sample Land Co", "Sample Hill", "Somsri Example", "Sign out", "Theme", "ไทย")...)
			body := html.UnescapeString(styles.ReplaceAllString(rec.Body.String(), ""))
			wantNothingOfRival(t, body)
			for _, no := range append(show.no, "AI spend", "Second Shop Co", "of a cap used", "add_collection", "edit_collection", "CSV", `type="file"`,
				`<select id="acct-sel`, "nav-group", "Business profile", "AI admin", "shared admin password", "Cloudflare") {
				if strings.Contains(body, no) {
					t.Errorf("the page shows %q", no)
				}
			}
			for _, m := range links.FindAllStringSubmatch(body, -1) {
				if !slices.Contains(appPaths, m[1]) && m[1] != uiPath("script") && m[1] != uiPath("styles") && m[1] != uiPath("motion") {
					t.Errorf("a link to %s, which this address does not serve", m[1])
				}
			}
		})
	}
}

func TestApp_BusinessPicker(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3, 5)

	// Act
	first := e.open(t, owner, page("/admin/inventory"))
	second := e.open(t, owner, page("/admin/inventory?account=5"))

	// Assert
	wantText(t, first, http.StatusOK, `<option value="3" selected>Sample Land Co`, `<option value="5">Second Shop Co`, "Sample Hill")
	wantText(t, second, http.StatusOK, `<option value="5" selected>Second Shop Co`)
	for _, rec := range []*httptest.ResponseRecorder{first, second} {
		wantNothingOfRival(t, rec.Body.String())
	}
	if strings.Contains(second.Body.String(), "Sample Hill") {
		t.Fatal("business 5 shows business 3's list")
	}
}

func TestApp_EmptyBusinessOffersNoSetup(t *testing.T) {
	// Arrange: nothing is set up yet.
	e := newAppEnv(t)
	*e.inv = fakeInventory{}
	staff := e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	none := e.open(t, staff, page("/admin/inventory"))
	e.inv.collections = []inventory.Collection{{ID: 1, AccountID: 3, Name: "Sample Hill", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah}}
	empty := e.open(t, staff, page("/admin/inventory"))

	// Assert
	wantText(t, none, http.StatusOK, "Nothing here yet. The Pronto team adds what you sell.")
	wantText(t, empty, http.StatusOK, "No plots here yet. The Pronto team adds them.")
	if strings.Contains(none.Body.String()+empty.Body.String(), "CSV") {
		t.Fatal("the page offers an import")
	}
}

func TestApp_NoBusinessLeft(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner)

	// Act
	shown := e.open(t, owner, page("/admin/inventory"))
	asked := e.open(t, owner, page("/admin/inventory?account=4"))
	posted := e.open(t, owner, submit("/admin/inventory", inventoryForm("confirm")...))

	// Assert
	for _, rec := range []*httptest.ResponseRecorder{shown, asked, posted} {
		wantText(t, rec, http.StatusForbidden, "Your account has no business yet.", "Contact the Pronto team", "Signed in as owner@example.com", `action="/admin/signout"`)
		wantNothingOfRival(t, rec.Body.String())
	}
	e.untouched(t)
}

func TestAdmin_InventoryWithoutAPersonUnchanged(t *testing.T) {
	// Arrange: the shared password on the team address.
	e := newAppEnv(t)

	// Act
	unknown := e.do(invPost(url.Values{"action": {"delete_all"}, "account": {"3"}}))
	rejected := e.do(invPost(url.Values{"action": {"reject"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}))
	shown := e.do(gapGet("/admin/inventory?account=3"))

	// Assert
	if unknown.Code != http.StatusBadRequest || rejected.Code != http.StatusSeeOther {
		t.Fatalf("unknown action %d, reject %d", unknown.Code, rejected.Code)
	}
	wantText(t, shown, http.StatusOK, "Change status", "add_collection", `type="file"`, "AI admin", "AI spend", "Rival Land Co")
}

func TestApp_InventoryOffNamesNoSetting(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	e.h.Inventory = nil
	owner := e.member("owner@example.com", people.RoleOwner, 3)

	for _, r := range []*http.Request{page("/admin/inventory"), submit("/admin/inventory", inventoryForm("confirm")...)} {
		// Act
		rec := e.open(t, owner, r)

		// Assert
		body := html.UnescapeString(rec.Body.String())
		if strings.Contains(body, "DATABASE_URL") || !strings.Contains(body, "Something went wrong. Try again in a moment.") {
			t.Errorf("%s: %d %s", r.Method, rec.Code, body)
		}
	}
}

// The number is how the Pronto team tells businesses apart; a client only
// knows the name.
func TestApp_BusinessShownByNameOnly(t *testing.T) {
	// Arrange: business 9 is not known by name.
	e := newAppEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3, 9)
	one := e.member("one@example.com", people.RoleOwner, 3)

	// Act
	picker := e.open(t, owner, page("/admin/inventory?account=3"))
	header := e.open(t, one, page("/admin/inventory"))

	// Assert
	wantText(t, picker, http.StatusOK, `<option value="3" selected>Sample Land Co</option>`, `<option value="9">Business 9</option>`)
	wantText(t, header, http.StatusOK, `<strong>Sample Land Co</strong>`)
}

// Without tick boxes the cards must not keep the column for them.
func TestApp_NoTickColumnWithoutStatusRight(t *testing.T) {
	for role, ticks := range map[people.Role]bool{people.RoleOwner: false, people.RoleStaff: true} {
		t.Run(string(role), func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			p := e.member("person@example.com", role, 3)

			// Act
			rec := e.open(t, p, page("/admin/inventory"))

			// Assert
			want := `<table class="items no-pick">`
			if ticks {
				want = `<table class="items">`
			}
			wantText(t, rec, http.StatusOK, want)
		})
	}
}

func TestApp_StaffWithdrawTheirOwnProposal(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	log := &memHistory{}
	e.h.Events = log
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	e.inv.proposals[0].ProposedBy = "Staff@Example.com"

	// Act
	list := e.open(t, staff, page("/admin/inventory")).Body.String()
	rec := e.open(t, staff, submit("/admin/inventory", inventoryForm("withdraw")...))
	done := e.open(t, staff, page(rec.Header().Get("Location")))

	// Assert: they are offered this and neither of the owner's two answers.
	if !strings.Contains(list, `name="action" value="withdraw"`) || strings.Contains(list, `value="reject"`) || strings.Contains(list, `value="confirm"`) {
		t.Fatal("wrong buttons for the proposer")
	}
	if rec.Code != http.StatusSeeOther || e.inv.proposals[0].Status != inventory.ProposalRejected || e.inv.items[0].PriceBaht != 990000 {
		t.Fatalf("code %d, %+v, price %d", rec.Code, e.inv.proposals[0], e.inv.items[0].PriceBaht)
	}
	wantText(t, done, http.StatusOK, "Price change withdrawn. The price stays as it was.")
	if got := log.actions(); !slices.Equal(got, []string{"inventory price withdrawn"}) {
		t.Fatalf("history %v", got)
	}
}

func TestApp_WithdrawRefused(t *testing.T) {
	for name, c := range map[string]struct {
		action   string
		proposer string
		status   inventory.ProposalStatus
		account  int64 // of the person asking
		formAcct string
		code     int
		want     string
	}{
		"another staff member's": {"withdraw", "other@example.com", inventory.ProposalPending, 3, "3", http.StatusUnprocessableEntity, "Only the person who proposed this price change can withdraw it."},
		"already decided":        {"withdraw", "staff@example.com", inventory.ProposalConfirmed, 3, "3", http.StatusUnprocessableEntity, "Someone already decided this price change."},
		"from another business":  {"withdraw", "staff@example.com", inventory.ProposalPending, 4, "4", http.StatusUnprocessableEntity, "That no longer exists."},
		"reject their own":       {"reject", "staff@example.com", inventory.ProposalPending, 3, "3", http.StatusForbidden, "Your role cannot do this."},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newAppEnv(t)
			log := &memHistory{}
			e.h.Events = log
			staff := e.member("staff@example.com", people.RoleStaff, c.account)
			e.inv.proposals[0].ProposedBy, e.inv.proposals[0].Status = c.proposer, c.status
			before := e.inv.proposals[0]
			form := inventoryForm(c.action)
			form[slices.Index(form, "account")+1] = c.formAcct

			// Act
			rec := e.open(t, staff, submit("/admin/inventory", form...))

			// Assert
			wantText(t, rec, c.code, c.want)
			if len(e.inv.writes) != 0 || e.inv.proposals[0].Status != before.Status || e.inv.items[0].PriceBaht != 990000 || len(log.entries) != 0 {
				t.Fatalf("a refused request changed something: %v %+v", e.inv.writes, e.inv.proposals[0])
			}
		})
	}
}

func TestApp_StaffAreNotOfferedToWithdrawAnothers(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	body := e.open(t, staff, page("/admin/inventory")).Body.String()

	// Assert
	if !strings.Contains(body, "Price changes waiting") || strings.Contains(body, `value="withdraw"`) {
		t.Fatal("the button is offered for another person's proposal")
	}
}

// teamNames are the ways a change that was not a client's can be stored.
var teamNames = []string{"team@example.com", "Access.Owner@example.com", "admin password", "left@example.com", "import"}

// namesEnv has one item and one pending proposal for each of teamNames.
func namesEnv(t *testing.T) (*appEnv, *peopletest.Person) {
	t.Helper()
	e := newAppEnv(t)
	team, _ := e.enrolled("team@example.com")
	base := e.inv.items[0]
	e.inv.items, e.inv.proposals = nil, nil
	for i, name := range append([]string{"Mate@example.com", "gone@example.com"}, teamNames...) {
		it := base
		it.ID, it.Code, it.UpdatedBy = int64(100+i), "N-"+strconv.Itoa(i), name
		e.inv.items = append(e.inv.items, it)
		e.inv.proposals = append(e.inv.proposals, inventory.Proposal{ID: int64(i + 1), AccountID: 3, ItemID: it.ID, ItemCode: it.Code,
			OldPrice: 990000, NewPrice: 1000000, ProposedBy: name, Status: inventory.ProposalPending})
	}
	e.member("mate@example.com", people.RoleOwner, 3)
	e.member("gone@example.com", people.RoleStaff, 3).Disabled = true
	return e, team
}

func TestApp_ClientNeverSeesATeamEmail(t *testing.T) {
	// Arrange
	e, _ := namesEnv(t)
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	thai := page("/admin/inventory")
	thai.AddCookie(&http.Cookie{Name: "admin_lang", Value: "th"})

	// Act: the page, the page after a refusal, and the page in Thai.
	open := e.open(t, staff, page("/admin/inventory"))
	refused := e.open(t, staff, submit("/admin/inventory", inventoryForm("withdraw")...))
	inThai := e.open(t, staff, thai)

	// Assert
	for name, rec := range map[string]*httptest.ResponseRecorder{"page": open, "refused": refused, "thai": inThai} {
		body := strings.ToLower(rec.Body.String())
		for _, secret := range []string{"team@example.com", "access.owner@", "admin password", "left@example.com"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s: a client sees %q", name, secret)
			}
		}
		if !strings.Contains(body, "mate@example.com") || !strings.Contains(body, "gone@example.com") {
			t.Errorf("%s: a client person's email is missing", name)
		}
	}
	// Four of teamNames as "Last change"; "import" is no person.
	if n := strings.Count(open.Body.String(), `<span class="who">Pronto team</span>`); n != 4 {
		t.Errorf("%d rows say Pronto team, want 4", n)
	}
	if n := strings.Count(open.Body.String(), "Proposed by Pronto team, "); n != 4 {
		t.Errorf("%d proposals say Pronto team, want 4", n)
	}
	wantText(t, open, http.StatusOK, `<span class="who">Imported from file</span>`)
	wantText(t, inThai, http.StatusOK, `<span class="who">ทีม Pronto</span>`)
}

func TestApp_NamesLeftOutWhenPeopleCannotBeRead(t *testing.T) {
	// Arrange
	e, _ := namesEnv(t)
	var log bytes.Buffer
	e.h.Logger = slog.New(slog.NewTextHandler(&log, nil))
	staff := e.member("staff@example.com", people.RoleStaff, 3)
	e.db.EmailsErr = errors.New("database gone")

	// Act
	rec := e.open(t, staff, page("/admin/inventory"))

	// Assert
	wantText(t, rec, http.StatusOK, "N-0", `<span class="who"></span>`)
	for _, name := range append([]string{"mate@example.com", "gone@example.com", "Pronto team, "}, teamNames[:4]...) {
		if strings.Contains(rec.Body.String(), name) {
			t.Errorf("the page shows %q", name)
		}
	}
	if !strings.Contains(log.String(), "account_id=3") || strings.Contains(log.String(), "@") {
		t.Fatalf("log: %s", log.String())
	}
}

func TestAdmin_InventoryStillShowsEveryName(t *testing.T) {
	// Arrange
	e, p := namesEnv(t)

	// Act
	rec := e.do(signed(page("/admin/inventory?account=3"), e.session(t, p, true)))

	// Assert
	for _, name := range append([]string{"Mate@example.com"}, teamNames...) {
		if name == importActor {
			name = "Imported from file"
		}
		wantText(t, rec, http.StatusOK, `<span class="who">`+name+`</span>`, "Proposed by "+name+", ")
	}
}
