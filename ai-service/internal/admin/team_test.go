package admin

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/audit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
)

// The Team page: who can sign in to a business, and inviting and removing them.
// Issue: DEV-Johnstocker/chatwoot#1

type teamEnv struct {
	*signInEnv
	ev *memEvents
	me *peopletest.Person // the team person using the page
}

func newTeamEnv(t *testing.T) *teamEnv {
	t.Helper()
	e := &teamEnv{signInEnv: newSignInEnv(t), ev: &memEvents{}}
	e.h.Events = e.ev
	e.me, _ = e.enrolled("admin@example.com")
	return e
}

// open sends r as the signed-in team person.
func (e *teamEnv) open(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(signed(r, e.session(t, e.me, true)))
}

func (e *teamEnv) member(email string, role people.Role, accounts ...int64) *peopletest.Person {
	p := e.person(email, role)
	p.Accounts = accounts
	return p
}

func teamForm(action string, kv ...string) *http.Request {
	return submit("/admin/team", append([]string{"action", action, "account", "3"}, kv...)...)
}

func rowForm(action string, p *peopletest.Person, kv ...string) *http.Request {
	return teamForm(action, append([]string{"person", strconv.FormatInt(p.ID, 10)}, kv...)...)
}

// recorded wants exactly one admin_events row, naming the person by id and
// role only.
func (e *teamEnv) recorded(t *testing.T, action string, account int64, p *peopletest.Person) {
	t.Helper()
	if len(e.ev.events) != 1 {
		t.Fatalf("events %+v, want one", e.ev.events)
	}
	got := e.ev.events[0]
	want := "person " + strconv.FormatInt(p.ID, 10) + ", " + string(p.Role)
	if got.Action != action || got.Summary != want || got.AccountID != account || got.Actor != "admin@example.com" || got.Before != nil {
		t.Fatalf("event %+v, want %q %q for account %d", got, action, want, account)
	}
}

func (e *teamEnv) byEmail(email string) *peopletest.Person {
	for _, p := range e.db.People {
		if p.Email == email {
			return p
		}
	}
	return nil
}

func TestTeam_List(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	owner := e.member("owner@example.com", people.RoleOwner, 3)
	owner.Name = `<b>Somsri</b>`
	e.member("staff@example.com", people.RoleStaff, 3)
	invited := e.db.Add("invited@example.com", people.RoleStaff, "")
	invited.Accounts = []int64{3}
	e.link(t, invited)
	e.member("rival@example.com", people.RoleStaff, 4)

	// Act
	rec := e.open(t, page("/admin/team?account=3"))

	// Assert
	wantText(t, rec, http.StatusOK, "Who can sign in to this business, and what each person can do.",
		"Person", "Role", "Can do", "Last seen", "Invite someone", "Send invitation",
		"Everything, in every business", "Sees inventory, confirms price changes", "Changes item status, proposes prices",
		"owner@example.com", "staff@example.com", "invited@example.com", "Invited", "Resend", "Never",
		`<option value="client_staff" selected>`, `aria-current="page"`)
	body := rec.Body.String()
	if strings.Contains(body, "rival@example.com") {
		t.Fatal("another business's person is listed")
	}
	if strings.Contains(body, "<b>Somsri</b>") || !strings.Contains(body, "&lt;b&gt;Somsri") {
		t.Fatal("a name is not escaped")
	}
}

func TestTeam_LastSeenIsTheNewestSession(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	p := e.member("staff@example.com", people.RoleStaff, 3)
	for _, day := range []int{2, 9} {
		token := e.session(t, p, true)
		e.db.Sessions[people.HashToken(token)].LastSeen = time.Date(2026, 3, day, 8, 0, 0, 0, time.UTC)
	}

	// Act
	rec := e.open(t, page("/admin/team?account=3"))

	// Assert
	wantText(t, rec, http.StatusOK, "9 Mar 08:00")
}

func TestTeam_RowActionsOffered(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	other, _ := e.enrolled("second@example.com")
	staff := e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	rec := e.open(t, page("/admin/team?account=3"))

	// Assert: each form names its action and person.
	offered := map[string]bool{}
	for _, form := range regexp.MustCompile(`(?s)<form[^>]*action="/admin/team".*?</form>`).FindAllString(rec.Body.String(), -1) {
		who := regexp.MustCompile(`name="person" value="(\d+)"`).FindStringSubmatch(form)
		if who == nil {
			continue
		}
		offered[regexp.MustCompile(`name="action" value="(\w+)"`).FindStringSubmatch(form)[1]+" "+who[1]] = true
	}
	id := func(p *peopletest.Person) string { return strconv.FormatInt(p.ID, 10) }
	want := []string{"disable " + id(other), "reset_code " + id(other), "remove " + id(staff), "disable " + id(staff)}
	for _, w := range want {
		if !offered[w] {
			t.Errorf("no form for %q in %v", w, offered)
		}
	}
	if len(offered) != len(want) { // none for oneself, no Remove for the team, no code to reset for staff
		t.Errorf("forms %v, want only %v", offered, want)
	}
}

func TestTeam_Invite(t *testing.T) {
	t.Run("without a mailer", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		e.h.People.Mail = nil

		// Act
		rec := e.open(t, teamForm("invite", "email", " New@Example.com ", "role", "client_owner"))

		// Assert
		wantText(t, rec, http.StatusOK, "Copy this link and send it to them. It works once, for 7 days.", "Copy")
		p := e.byEmail("new@example.com")
		if p == nil || p.Role != people.RoleOwner || len(p.Accounts) != 1 || p.Accounts[0] != 3 {
			t.Fatalf("invited %+v", p)
		}
		link := regexp.MustCompile(`<input id="invite-link"[^>]*readonly value="(https://app\.example\.com/admin/welcome\?t=[^"]+)"`).FindStringSubmatch(rec.Body.String())
		if link == nil {
			t.Fatalf("no link field:\n%s", rec.Body.String())
		}
		token := link[1][strings.Index(link[1], "=")+1:]
		if _, ok := e.db.Links[people.HashToken(token)]; !ok {
			t.Fatal("the link shown is not the one stored")
		}
		if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Location") != "" || len(rec.Result().Cookies()) != 0 ||
			strings.Count(rec.Body.String(), token) != 1 {
			t.Fatalf("the link leaks: %v", rec.Header())
		}
		for _, ev := range e.ev.events {
			if strings.Contains(ev.Summary+ev.Action+ev.Actor, token) {
				t.Fatal("the link is in the history")
			}
		}
		e.recorded(t, "person invited", 3, p)
	})
	t.Run("with a mailer", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)

		// Act
		rec := e.open(t, teamForm("invite", "email", "new@example.com", "role", "client_staff"))
		shown := e.open(t, page(rec.Header().Get("Location")))

		// Assert
		wantRedirect(t, rec, "/admin/team?account=3&done=sent")
		wantText(t, shown, http.StatusOK, "Invitation sent")
		if len(e.mail.Sent) != 1 || e.mail.Sent[0].To != "new@example.com" {
			t.Fatalf("mail %+v", e.mail.Sent)
		}
		e.recorded(t, "person invited", 3, e.byEmail("new@example.com"))
	})
	t.Run("the email cannot be sent", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		e.mail.Fail = errors.New("smtp is down")

		// Act
		rec := e.open(t, teamForm("invite", "email", "new@example.com", "role", "client_staff"))

		// Assert
		wantText(t, rec, http.StatusOK, "The email could not be sent.", "/admin/welcome?t=")
	})
	t.Run("someone who signs in already", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		p := e.member("staff@example.com", people.RoleStaff, 4)

		// Act
		rec := e.open(t, teamForm("invite", "email", "staff@example.com", "role", "client_staff"))
		shown := e.open(t, page(rec.Header().Get("Location")))

		// Assert
		wantRedirect(t, rec, "/admin/team?account=3&done=added")
		wantText(t, shown, http.StatusOK, "They already have an account. This business was added.")
		if len(p.Accounts) != 2 || len(e.mail.Sent) != 0 {
			t.Fatalf("accounts %v, mail %v", p.Accounts, e.mail.Sent)
		}
		e.recorded(t, "person invited", 3, p)
	})
}

// refused proves an invitation that was turned down changed nothing.
func (e *teamEnv) refused(t *testing.T, people int) {
	t.Helper()
	if len(e.db.People) != people || len(e.db.Links) != 0 || len(e.mail.Sent) != 0 || len(e.ev.events) != 0 {
		t.Fatalf("a refused request left a trace: %d people, %d links, %d mails, events %+v",
			len(e.db.People), len(e.db.Links), len(e.mail.Sent), e.ev.events)
	}
}

func TestTeam_BadEmail(t *testing.T) {
	for _, email := range []string{"a b@x", "", "a@x.example\r\nBcc: b@x.example", "a\n@x.example", "Somsri <a@x.example>", "nobody", "@x.example", "a@",
		strings.Repeat("a", 320) + "@x.example"} {
		t.Run(email, func(t *testing.T) {
			// Arrange
			e := newTeamEnv(t)

			// Act
			rec := e.open(t, teamForm("invite", "email", email, "role", "client_owner"))

			// Assert
			wantText(t, rec, http.StatusUnprocessableEntity, "Check the email address.", `<option value="client_owner" selected>`)
			if !strings.Contains(html.UnescapeString(rec.Body.String()), `value="`+email+`"`) {
				t.Fatal("the typed value is gone")
			}
			e.refused(t, 1)
		})
	}
}

func TestTeam_InviteRefused(t *testing.T) {
	t.Run("another role", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		p := e.member("staff@example.com", people.RoleStaff, 4)

		// Act
		rec := e.open(t, teamForm("invite", "email", "staff@example.com", "role", "client_owner"))

		// Assert
		wantText(t, rec, http.StatusUnprocessableEntity,
			"This person already has another role. Each email has one role.", `value="staff@example.com"`)
		if len(p.Accounts) != 1 || p.Role != people.RoleStaff {
			t.Fatalf("changed %+v", p)
		}
		e.refused(t, 2)
	})
	t.Run("an unknown role", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)

		// Act
		rec := e.open(t, teamForm("invite", "email", "new@example.com", "role", "owner"))

		// Assert
		wantText(t, rec, http.StatusUnprocessableEntity, "Choose a role.")
		e.refused(t, 1)
	})
	t.Run("a cross-origin post", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		r := teamForm("invite", "email", "new@example.com", "role", "team")
		r.Header.Set("Sec-Fetch-Site", "cross-site")

		// Act
		rec := e.open(t, r)

		// Assert
		if rec.Code != http.StatusForbidden {
			t.Fatalf("code %d", rec.Code)
		}
		e.refused(t, 1)
	})
}

func TestTeam_InviteTeamRole(t *testing.T) {
	// Arrange: nobody exists yet; the shared password makes the first person.
	e := newSignInEnv(t)
	ev := &memEvents{}
	e.h.Events = ev
	r := teamForm("invite", "email", "first@example.com", "role", "team")
	r.SetBasicAuth(Username, pw)

	// Act
	rec := e.do(r)

	// Assert
	wantRedirect(t, rec, "/admin/team?account=3&done=sent")
	if len(e.db.People) != 1 || e.db.People[1].Role != people.RoleTeam || len(e.db.People[1].Accounts) != 0 {
		t.Fatalf("people %+v", e.db.People[1])
	}
	if !strings.HasPrefix(regexp.MustCompile(`https://\S+`).FindString(e.mail.Sent[0].Body), "https://team.example.com/admin/welcome") {
		t.Fatal("the team link does not lead to the team address")
	}
	if len(ev.events) != 1 || ev.events[0].Actor != sharedActor || ev.events[0].AccountID != 0 || ev.events[0].Summary != "person 1, team" {
		t.Fatalf("events %+v", ev.events)
	}
}

func TestTeam_Resend(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	p := e.db.Add("invited@example.com", people.RoleStaff, "")
	p.Accounts = []int64{3}

	// Act
	rec := e.open(t, rowForm("resend", p))

	// Assert
	wantRedirect(t, rec, "/admin/team?account=3&done=sent")
	if len(e.mail.Sent) != 1 || e.mail.Sent[0].To != "invited@example.com" || len(p.Accounts) != 1 {
		t.Fatalf("mail %+v", e.mail.Sent)
	}
	e.recorded(t, "invitation resent", 3, p)
}

func TestTeam_RemoveIsRecorded(t *testing.T) {
	t.Run("remove", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		p := e.member("staff@example.com", people.RoleStaff, 3, 4)
		token := e.session(t, p, true)

		// Act
		rec := e.open(t, rowForm("remove", p))

		// Assert: out of this business only.
		wantRedirect(t, rec, "/admin/team?account=3&done=removed")
		if len(p.Accounts) != 1 || p.Accounts[0] != 4 || p.Disabled || e.db.Sessions[people.HashToken(token)] == nil {
			t.Fatalf("person %+v", p)
		}
		e.recorded(t, "person removed", 3, p)
	})
	t.Run("disable", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		p := e.member("staff@example.com", people.RoleStaff, 3, 4)
		token := e.session(t, p, true)

		// Act
		rec := e.open(t, rowForm("disable", p, "confirm", "yes"))

		// Assert
		wantRedirect(t, rec, "/admin/team?account=3&done=disabled")
		if !p.Disabled || e.db.Sessions[people.HashToken(token)] != nil {
			t.Fatalf("still signed in %+v", p)
		}
		e.recorded(t, "person disabled", 3, p)
	})
}

// removedUsers notes whom internal/identity was told about.
type removedUsers []int64

func (*removedUsers) Drop(int64, int64) {}
func (*removedUsers) Agent(context.Context, people.Person, int64) (identity.Agent, error) {
	return identity.Agent{}, identity.ErrRefused
}

func (r *removedUsers) Removed(person int64) { *r = append(*r, person) }

func TestTeam_RemovalReachesChatwoot(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		kv           []string
		told         bool
	}{
		{"remove", "remove", nil, true},
		{"disable", "disable", []string{"confirm", "yes"}, true},
		{"disable without confirming", "disable", nil, false},
		{"another business's person", "remove", []string{"account", "4"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			e := newTeamEnv(t)
			var told removedUsers
			e.h.ChatUsers = &told
			account := int64(3)
			if len(tc.kv) == 2 && tc.kv[0] == "account" {
				account, tc.kv = 4, nil // the form is for business 3
			}
			p := e.member("staff@example.com", people.RoleStaff, account)

			// Act
			e.open(t, rowForm(tc.action, p, tc.kv...))

			// Assert
			if tc.told != slices.Equal(told, removedUsers{p.ID}) || !tc.told && len(told) != 0 {
				t.Fatalf("told %v", told)
			}
		})
	}
}

func TestTeam_ResetCode(t *testing.T) {
	t.Run("another person", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)
		p, _ := e.enrolled("second@example.com")
		token := e.session(t, p, true)

		// Act
		rec := e.open(t, rowForm("reset_code", p))
		shown := e.open(t, page(rec.Header().Get("Location")))

		// Assert
		wantRedirect(t, rec, "/admin/team?account=3&done=code")
		wantText(t, shown, http.StatusOK, "Code reset. They set up a new code at the next sign-in.")
		if p.HasCode || p.Sealed != nil || e.db.Sessions[people.HashToken(token)] != nil {
			t.Fatalf("code or session left: %+v", p)
		}
		e.recorded(t, "sign-in code reset", 0, p)
	})
	t.Run("oneself", func(t *testing.T) {
		// Arrange
		e := newTeamEnv(t)

		// Act
		rec := e.open(t, rowForm("reset_code", e.me))

		// Assert
		wantText(t, rec, http.StatusUnprocessableEntity, "You cannot do this to your own sign-in.")
		if !e.me.HasCode || len(e.db.Sessions) != 1 || len(e.ev.events) != 0 {
			t.Fatal("own code was reset")
		}
	})
}

func TestTeam_ActionRefused(t *testing.T) {
	for name, c := range map[string]struct {
		action string
		kv     []string
		target string
		status int
		text   string
	}{
		"disable oneself":           {"disable", []string{"confirm", "yes"}, "admin@example.com", 422, "You cannot do this to your own sign-in."},
		"disable unconfirmed":       {"disable", nil, "staff@example.com", 422, "Confirm that you want to disable this person."},
		"remove a team person":      {"remove", nil, "second@example.com", 422, "A Pronto team person can only be disabled."},
		"resend to a signed-up one": {"resend", nil, "staff@example.com", 422, "This person already has a password."},
		"reset with no code":        {"reset_code", nil, "staff@example.com", 422, "This person has no code to reset."},
		"another business, remove":  {"remove", nil, "rival@example.com", 404, ""},
		"another business, disable": {"disable", []string{"confirm", "yes"}, "rival@example.com", 404, ""},
		"another business, reset":   {"reset_code", nil, "rival@example.com", 404, ""},
		"another business, resend":  {"resend", nil, "rival@example.com", 404, ""},
		"an unknown action":         {"delete", nil, "staff@example.com", 400, ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newTeamEnv(t)
			e.enrolled("second@example.com")
			e.member("staff@example.com", people.RoleStaff, 3)
			e.member("rival@example.com", people.RoleStaff, 4)
			p := e.byEmail(c.target)
			before, hadCode := len(p.Accounts), p.HasCode

			// Act
			rec := e.open(t, rowForm(c.action, p, c.kv...))

			// Assert
			if rec.Code != c.status || !strings.Contains(html.UnescapeString(rec.Body.String()), c.text) {
				t.Fatalf("code %d, want %d %q:\n%s", rec.Code, c.status, c.text, rec.Body.String())
			}
			if p.Disabled || len(p.Accounts) != before || p.HasCode != hadCode || len(e.db.Links) != 0 || len(e.mail.Sent) != 0 || len(e.ev.events) != 0 {
				t.Fatalf("a refused request changed something: %+v", p)
			}
		})
	}
}

func TestTeam_LastTeamPersonStays(t *testing.T) {
	// Arrange: the shared password, so the refusal is not the one about oneself.
	e := newTeamEnv(t)
	r := rowForm("disable", e.me, "confirm", "yes")
	r.SetBasicAuth(Username, pw)

	// Act
	rec := e.do(r)

	// Assert
	wantText(t, rec, http.StatusUnprocessableEntity, "This is the last active Pronto team person, so they cannot be disabled.")
	if e.me.Disabled || len(e.ev.events) != 0 {
		t.Fatal("the last team person was disabled")
	}
}

func TestTeam_ListUnread(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.db.ListErr = context.DeadlineExceeded

	// Act
	rec := e.open(t, page("/admin/team?account=3"))

	// Assert
	wantText(t, rec, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
}

func TestTeam_OnlyWithPeople(t *testing.T) {
	// Arrange
	without := setup(t, nil)
	with := newTeamEnv(t)
	r := page("/admin/team")
	r.SetBasicAuth(Username, pw)
	home := get(true)

	// Act
	gone := without.do(r)
	menuWithout := without.do(home).Body.String()
	menuWith := with.open(t, page("/admin")).Body.String()

	// Assert
	if gone.Code != http.StatusNotFound || strings.Contains(menuWithout, "/admin/team") || !strings.Contains(menuWith, `href="/admin/team?account=1"`) {
		t.Fatalf("code %d; menu without %v, with %v", gone.Code, strings.Contains(menuWithout, "/admin/team"), strings.Contains(menuWith, "/admin/team"))
	}
}

func TestTeam_NotOnClientAddress(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	ev := &memEvents{}
	e.h.Events = ev
	owner := e.member("owner@example.com", people.RoleOwner, 3)

	for _, r := range []*http.Request{page("/admin/team"), teamForm("invite", "email", "new@example.com", "role", "team")} {
		// Act
		rec := e.open(t, owner, r)

		// Assert
		if rec.Code != http.StatusNotFound || strings.Contains(e.open(t, owner, page("/admin/inventory")).Body.String(), "/admin/team") {
			t.Fatalf("code %d", rec.Code)
		}
	}
	if len(e.db.People) != 1 || len(e.db.Links) != 0 || len(e.mail.Sent) != 0 || len(ev.events) != 0 {
		t.Fatalf("a refused request left a trace: %d people, %d links, %d mails, events %+v",
			len(e.db.People), len(e.db.Links), len(e.mail.Sent), ev.events)
	}
}

func TestTeam_PostNeedsASignIn(t *testing.T) {
	for name, c := range map[string]struct {
		password string // of the shared sign-in; "" sends none
		status   int
	}{
		"no credentials": {"", http.StatusSeeOther},
		"wrong password": {"nope", http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newTeamEnv(t)
			p := e.member("staff@example.com", people.RoleStaff, 3)
			for _, r := range []*http.Request{
				teamForm("invite", "email", "new@example.com", "role", "team"),
				rowForm("disable", p, "confirm", "yes"),
			} {
				if c.password != "" {
					r.SetBasicAuth(Username, c.password)
				}

				// Act
				rec := e.do(r)

				// Assert
				if rec.Code != c.status {
					t.Fatalf("code %d, want %d", rec.Code, c.status)
				}
			}
			if p.Disabled {
				t.Fatal("a person was disabled")
			}
			e.refused(t, 2)
		})
	}
}

// shared sends r with the shared admin password.
func (e *teamEnv) shared(r *http.Request) *httptest.ResponseRecorder {
	r.SetBasicAuth(Username, pw)
	return e.do(r)
}

// sharedEnv has a client person still to sign up, and no team person: the
// state in which the shared password makes the first one.
func sharedEnv(t *testing.T) (*teamEnv, *peopletest.Person) {
	t.Helper()
	e := &teamEnv{signInEnv: newSignInEnv(t), ev: &memEvents{}}
	e.h.Events = e.ev
	staff := e.db.Add("invited@example.com", people.RoleStaff, "")
	staff.Accounts = []int64{3}
	return e, staff
}

func inviteAs(role people.Role, email string) *http.Request {
	return teamForm("invite", "email", email, "role", string(role))
}

func TestTeam_SharedPasswordMakesTheFirstTeamPerson(t *testing.T) {
	// Arrange
	e, _ := sharedEnv(t)

	// Act
	rec := e.shared(inviteAs(people.RoleTeam, "first@example.com"))

	// Assert
	wantRedirect(t, rec, "/admin/team?account=3&done=sent")
	if p := e.byEmail("first@example.com"); p == nil || p.Role != people.RoleTeam || len(e.mail.Sent) != 1 || len(e.ev.events) != 1 {
		t.Fatalf("person %+v, mails %d, events %+v", p, len(e.mail.Sent), e.ev.events)
	}
}

func TestTeam_SharedPasswordResendsOnlyThePendingTeamPerson(t *testing.T) {
	// Arrange
	e, _ := sharedEnv(t)
	first := e.db.Add("first@example.com", people.RoleTeam, "")

	// Act
	rec := e.shared(rowForm("resend", first))

	// Assert
	wantRedirect(t, rec, "/admin/team?account=3&done=sent")
	if len(e.mail.Sent) != 1 || e.mail.Sent[0].To != first.Email || len(e.db.Links) != 1 {
		t.Fatalf("mails %+v, links %d", e.mail.Sent, len(e.db.Links))
	}
}

func TestTeam_SharedPasswordRefused(t *testing.T) {
	type state struct{ staff, team *peopletest.Person }
	cases := map[string]struct {
		team    string // the team person there already: "", "pending" or "active"
		request func(state) *http.Request
	}{
		"a client owner, before any team person": {"", func(state) *http.Request { return inviteAs(people.RoleOwner, "new@example.com") }},
		"client staff, before any team person":   {"", func(state) *http.Request { return inviteAs(people.RoleStaff, "new@example.com") }},
		"a client resend":                        {"", func(s state) *http.Request { return rowForm("resend", s.staff) }},
		"a second team person, first pending":    {"pending", func(state) *http.Request { return inviteAs(people.RoleTeam, "new@example.com") }},
		"a second team person, first active":     {"active", func(state) *http.Request { return inviteAs(people.RoleTeam, "new@example.com") }},
		"the active one again":                   {"active", func(state) *http.Request { return inviteAs(people.RoleTeam, "admin@example.com") }},
		"a client resend beside a pending team":  {"pending", func(s state) *http.Request { return rowForm("resend", s.staff) }},
		"a client resend after sign-up":          {"active", func(s state) *http.Request { return rowForm("resend", s.staff) }},
		"a client invite after sign-up":          {"active", func(state) *http.Request { return inviteAs(people.RoleOwner, "new@example.com") }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e, staff := sharedEnv(t)
			s := state{staff: staff}
			switch c.team {
			case "pending":
				s.team = e.db.Add("admin@example.com", people.RoleTeam, "")
			case "active":
				s.team, _ = e.enrolled("admin@example.com")
			}
			e.h.People.Mail = nil // a link would be on the page
			before := len(e.db.People)

			// Act
			rec := e.shared(c.request(s))

			// Assert
			wantText(t, rec, http.StatusForbidden, "Sign in as yourself to invite people.")
			if strings.Contains(rec.Body.String(), "/admin/welcome") {
				t.Fatal("an invitation link is shown")
			}
			e.refused(t, before)
		})
	}
}

func TestTeam_SharedPasswordOffersOnlyWhatItMayDo(t *testing.T) {
	// offered lists the roles of the invitation form and the people with a
	// Resend button.
	offered := func(body string) (roles []string, resend []string) {
		for _, m := range regexp.MustCompile(`<option value="(team|client_owner|client_staff)"`).FindAllStringSubmatch(body, -1) {
			roles = append(roles, m[1])
		}
		for _, m := range regexp.MustCompile(`name="action" value="resend">.*?name="person" value="(\d+)"`).FindAllStringSubmatch(body, -1) {
			resend = append(resend, m[1])
		}
		return roles, resend
	}
	id := func(p *peopletest.Person) string { return strconv.FormatInt(p.ID, 10) }

	t.Run("no team person", func(t *testing.T) {
		// Arrange
		e, _ := sharedEnv(t)

		// Act
		body := e.shared(page("/admin/team?account=3")).Body.String()

		// Assert
		roles, resend := offered(body)
		if !slices.Equal(roles, []string{"team"}) || len(resend) != 0 || strings.Contains(body, "Sign in as yourself") {
			t.Fatalf("roles %v, resend %v", roles, resend)
		}
	})
	t.Run("a pending team person", func(t *testing.T) {
		// Arrange
		e, _ := sharedEnv(t)
		first := e.db.Add("first@example.com", people.RoleTeam, "")

		// Act
		rec := e.shared(page("/admin/team?account=3"))

		// Assert
		roles, resend := offered(rec.Body.String())
		if len(roles) != 0 || !slices.Equal(resend, []string{id(first)}) {
			t.Fatalf("roles %v, resend %v", roles, resend)
		}
		wantText(t, rec, http.StatusOK, "Sign in as yourself to invite people.", `value="disable"`, `value="remove"`)
	})
	t.Run("a named person", func(t *testing.T) {
		// Arrange
		e, staff := sharedEnv(t)
		e.me, _ = e.enrolled("admin@example.com")

		// Act
		body := e.open(t, page("/admin/team?account=3")).Body.String()

		// Assert
		roles, resend := offered(body)
		if len(roles) != 3 || !slices.Equal(resend, []string{id(staff)}) {
			t.Fatalf("roles %v, resend %v", roles, resend)
		}
	})
}

// slowList holds every listing for a moment, so two requests overlap between
// the check and the invitation.
type slowList struct{ *peopletest.Store }

func (s slowList) List(ctx context.Context, account int64) ([]people.Person, error) {
	list, err := s.Store.List(ctx, account)
	time.Sleep(100 * time.Millisecond)
	return list, err
}

func TestTeam_SharedPasswordCannotMakeTwoAtOnce(t *testing.T) {
	// Arrange
	e, _ := sharedEnv(t)
	e.h.People.Store = slowList{e.db}

	// Act
	var wg sync.WaitGroup
	for _, email := range []string{"one@example.com", "two@example.com"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.shared(inviteAs(people.RoleTeam, email))
		}()
	}
	wg.Wait()

	// Assert
	if len(e.db.People) != 2 || len(e.db.Links) != 1 {
		t.Fatalf("people %d, links %d: want one team person beside the staff one", len(e.db.People), len(e.db.Links))
	}
}

// Without a client address a client's link would lead nowhere.
func TestTeam_NoClientAddressNoClientInvitations(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.h.People.AppURL = ""
	staff := e.db.Add("invited@example.com", people.RoleStaff, "")
	staff.Accounts = []int64{3}

	// Act
	shown := e.open(t, page("/admin/team?account=3"))
	invited := e.open(t, inviteAs(people.RoleOwner, "new@example.com"))
	resent := e.open(t, rowForm("resend", staff))

	// Assert
	if body := shown.Body.String(); strings.Contains(body, `<option value="client_`) || strings.Contains(body, `value="resend"`) {
		t.Fatalf("a client invitation is offered:\n%s", body)
	}
	const why = "The client address is not set up yet."
	wantText(t, invited, http.StatusUnprocessableEntity, why)
	wantText(t, resent, http.StatusUnprocessableEntity, why)
	e.refused(t, 2)
}

func TestTeam_UnreadListShowsOnlyTheError(t *testing.T) {
	// Arrange
	e, _ := sharedEnv(t)
	e.h.People.Store = unlisted{e.db}

	// Act
	rec := e.shared(page("/admin/team?account=3"))

	// Assert
	wantText(t, rec, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
	if body := rec.Body.String(); strings.Contains(body, "Sign in as yourself") || strings.Contains(body, `value="invite"`) {
		t.Fatalf("more than the error:\n%s", body)
	}
}

type unlisted struct{ *peopletest.Store }

func (unlisted) List(context.Context, int64) ([]people.Person, error) {
	return nil, errors.New("database is down")
}

func TestTeam_InviteWithoutALinkIsStillRecorded(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.db.LinkErr = errors.New("database is down")

	// Act
	rec := e.open(t, teamForm("invite", "email", "new@example.com", "role", "client_staff"))

	// Assert: the person was added, so the history says so.
	wantText(t, rec, http.StatusInternalServerError, "Something went wrong. Try again in a moment.")
	e.recorded(t, "person invited", 3, e.byEmail("new@example.com"))
	if len(e.mail.Sent) != 0 {
		t.Fatal("mail sent without a link")
	}
}

// disabledAfterList disables one person right after the page has listed them.
type disabledAfterList struct {
	*peopletest.Store
	id int64
}

func (s disabledAfterList) List(ctx context.Context, account int64) ([]people.Person, error) {
	list, err := s.Store.List(ctx, account)
	if err == nil {
		err = s.Disable(ctx, s.id)
	}
	return list, err
}

func TestTeam_ResendDoesNotBringBackADisabledPerson(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	p := e.db.Add("invited@example.com", people.RoleStaff, "")
	p.Accounts = []int64{3}
	e.h.People.Store = disabledAfterList{e.db, p.ID}

	// Act
	rec := e.open(t, rowForm("resend", p))

	// Assert
	if rec.Code != http.StatusNotFound || !p.Disabled {
		t.Fatalf("code %d, disabled %v", rec.Code, p.Disabled)
	}
	e.refused(t, 2)
}

// teamRowOf is the list row that shows email.
func teamRowOf(t *testing.T, body, email string) string {
	t.Helper()
	for _, row := range regexp.MustCompile(`(?s)<tr>.*?</tr>`).FindAllString(body, -1) {
		if strings.Contains(row, "<strong>"+email+"</strong>") {
			return row
		}
	}
	t.Fatalf("no row for %s", email)
	return ""
}

func TestTeam_InvitationExpired(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	for _, email := range []string{"fresh@example.com", "late@example.com"} {
		p := e.db.Add(email, people.RoleStaff, "")
		p.Accounts = []int64{3}
		e.db.Links[people.HashToken(e.link(t, p))].Expired = email == "late@example.com"
	}
	e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	before := e.open(t, page("/admin/team?account=3")).Body.String()
	resent := e.open(t, rowForm("resend", e.byEmail("late@example.com")))
	after := e.open(t, page("/admin/team?account=3")).Body.String()

	// Assert
	const invited, expired = ">Invited</span>", ">Invitation expired</span>"
	late := teamRowOf(t, before, "late@example.com")
	if !strings.Contains(late, expired) || strings.Contains(late, invited) || !strings.Contains(late, `value="resend"`) {
		t.Fatalf("expired row: %s", late)
	}
	if row := teamRowOf(t, before, "fresh@example.com"); !strings.Contains(row, invited) || strings.Contains(row, expired) {
		t.Fatalf("invited row: %s", row)
	}
	if row := teamRowOf(t, before, "staff@example.com"); strings.Contains(row, invited) || strings.Contains(row, expired) {
		t.Fatalf("active row: %s", row)
	}
	wantRedirect(t, resent, "/admin/team?account=3&done=sent")
	if row := teamRowOf(t, after, "late@example.com"); !strings.Contains(row, invited) || strings.Contains(row, expired) {
		t.Fatalf("row after resend: %s", row)
	}
}

func TestTeam_MarksOwnRow(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.member("staff@example.com", people.RoleStaff, 3)

	// Act
	own := e.open(t, page("/admin/team?account=3")).Body.String()
	shared := e.shared(page("/admin/team?account=3")).Body.String()

	// Assert: the shared password is nobody's row.
	const you = `<span class="badge">You</span>`
	if !strings.Contains(teamRowOf(t, own, e.me.Email), you) || strings.Count(own, you) != 1 || strings.Contains(shared, you) {
		t.Fatalf("marked %d and %d rows", strings.Count(own, you), strings.Count(shared, you))
	}
	if strings.Contains(own, "Person "+strconv.FormatInt(e.me.ID, 10)) {
		t.Fatal("a row still shows the number")
	}
}

// The stored row has only the number, which the Team page no longer shows, so
// the history looks the email up, also of someone who was disabled since.
func TestTeam_HistoryShowsTheEmail(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	log := &memHistory{}
	e.h.Events = log
	p := e.member("staff@example.com", people.RoleStaff, 3)
	e.open(t, rowForm("disable", p, "confirm", "yes"))
	if err := log.Record(context.Background(), audit.Event{AccountID: 3, Actor: "x", Action: "something else", Summary: "person 1, team"}); err != nil {
		t.Fatal(err)
	}

	// Act
	history := e.open(t, page("/admin/history?account=3"))
	e.h.Events = &memEvents{events: []audit.Event{{AccountID: 3, Action: "person disabled", Summary: "person " + strconv.FormatInt(p.ID, 10) + ", client_staff"}}}
	home := e.open(t, page("/admin?account=3"))
	e.h.Events = log
	e.db.EmailsErr = errors.New("database gone")
	unread := e.open(t, page("/admin/history?account=3"))

	// Assert
	stored := "person " + strconv.FormatInt(p.ID, 10) + ", client_staff"
	wantText(t, history, http.StatusOK, "staff@example.com, Client staff", "person 1, team")
	wantText(t, home, http.StatusOK, "staff@example.com, Client staff")
	wantText(t, unread, http.StatusOK, stored)
	if strings.Contains(history.Body.String(), stored) {
		t.Fatal("the number is still shown")
	}
}

func TestTeam_Thai(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	r := page("/admin/team?account=3")
	r.AddCookie(&http.Cookie{Name: "admin_lang", Value: "th"})

	// Act
	rec := e.open(t, r)

	// Assert
	wantText(t, rec, http.StatusOK, "เชิญคนเข้าใช้งาน", "ทำได้ทุกอย่าง ในทุกธุรกิจ")
}
