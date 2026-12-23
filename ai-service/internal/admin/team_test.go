package admin

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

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
	e.db.Add("invited@example.com", people.RoleStaff, "").Accounts = []int64{3}
	e.member("rival@example.com", people.RoleStaff, 4)

	// Act
	rec := e.open(t, page("/admin/team?account=3"))

	// Assert
	wantText(t, rec, http.StatusOK, "Who can sign in to this business, and what each person can do.",
		"Person", "Role", "Can do", "Last seen", "Invite someone", "Send invitation",
		"Everything, in every business", "Sees inventory, approves price changes", "Changes item status, proposes prices",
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
	owner := e.member("owner@example.com", people.RoleOwner, 3)

	for _, r := range []*http.Request{page("/admin/team"), teamForm("invite", "email", "new@example.com", "role", "team")} {
		// Act
		rec := e.open(t, owner, r)

		// Assert
		if rec.Code != http.StatusNotFound || strings.Contains(e.open(t, owner, page("/admin/inventory")).Body.String(), "/admin/team") {
			t.Fatalf("code %d", rec.Code)
		}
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
