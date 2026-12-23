package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/places"
)

// What the sign-in pages, the Team page and the menu say and mark up: waits in
// minutes, invitations in plain words, expired links, errors in the title, Thai
// marked as Thai, and a way past the menu. Issue: DEV-Johnstocker/chatwoot#1

func wantNoText(t *testing.T, rec *httptest.ResponseRecorder, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(text(rec), s) {
			t.Errorf("page has %q", s)
		}
	}
}

func TestSignIn_LimitSaysHowLongToWait(t *testing.T) {
	// Arrange: one address has used up its tries, and so has everyone together.
	const addr = "203.0.113.5:1000"
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	try := func(email string) *http.Request {
		return from(submit("/admin/signin", "email", email, "password", personPW), addr)
	}
	for range loginMaxFails {
		e.do(from(submit("/admin/signin", "email", p.Email, "password", "wrong"), addr))
	}
	c := e.client()
	for i := range loginMaxFailsAll {
		e.h.loginsFor(people.SideClient).reserveLogin("198.18.0." + strconv.Itoa(i+1))
	}

	// Act
	known, unknown := e.do(try(p.Email)), e.do(try("nobody@example.com"))
	thai := e.do(inThai(try(p.Email)))
	everyone := c.do(try("nobody@example.com"))

	// Assert
	want := "Too many tries. Wait 10 minutes, then try again. Even the right password will not work until then."
	wantText(t, known, http.StatusTooManyRequests, want)
	if text(unknown) != strings.ReplaceAll(text(known), p.Email, "nobody@example.com") {
		t.Fatal("the answer tells a known email from an unknown one")
	}
	wantText(t, thai, http.StatusTooManyRequests, "ลองหลายครั้งเกินไป กรุณารอ 10 นาทีแล้วลองใหม่ ระหว่างนี้รหัสที่ถูกต้องก็ยังเข้าไม่ได้")
	wantText(t, everyone, http.StatusTooManyRequests, "Too many tries. Wait 1 minute, then try again. Even the right password will not work until then.")
}

func TestForgot_LimitSaysHowLongToWait(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	ask := func() *http.Request {
		return from(submit("/admin/forgot", "email", "nobody@example.com"), "192.0.2.1:1")
	}
	for range maxForgotFrom {
		e.do(ask())
	}

	// Act
	rec, thai := e.do(ask()), e.do(inThai(ask()))
	_ = e.h.People.Close(context.Background())

	// Assert: no word about a password, none was typed.
	wantText(t, rec, http.StatusTooManyRequests, "Too many tries. Wait 10 minutes, then try again.")
	wantText(t, thai, http.StatusTooManyRequests, "ลองหลายครั้งเกินไป กรุณารอ 10 นาทีแล้วลองใหม่")
	wantNoText(t, rec, "Even the right password")
}

// The wait is what is left for this address, not the whole window again.
func TestLimits_SayTheTimeReallyLeft(t *testing.T) {
	const addr = "203.0.113.5:1000"
	wrong := func() *http.Request {
		return from(submit("/admin/signin", "email", "nobody@example.com", "password", "wrong"), addr)
	}
	forgot := func() *http.Request {
		return from(submit("/admin/forgot", "email", "nobody@example.com"), addr)
	}
	shared := func() *http.Request {
		r := from(get(false), addr)
		r.SetBasicAuth(Username, "wrong")
		return r
	}
	cases := map[string]struct {
		ask   func() *http.Request
		tries int
		words bool // the page says the wait; the shared password has no page
	}{
		"sign-in": {wrong, loginMaxFails, true}, "forgot": {forgot, maxForgotFrom, true}, "shared password": {shared, loginMaxFails, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Arrange
				e := newSignInEnv(t)
				for range c.tries {
					e.do(c.ask())
				}

				// Act
				atOnce := e.do(c.ask())
				time.Sleep(9*time.Minute - 30*time.Second)
				later := e.do(c.ask())
				time.Sleep(30 * time.Second)
				last := e.do(c.ask())
				time.Sleep(59*time.Second + 900*time.Millisecond)
				end := e.do(c.ask())
				time.Sleep(100 * time.Millisecond)
				over := e.do(c.ask())
				_ = e.h.People.Close(context.Background())

				// Assert
				for i, want := range []struct {
					rec   *httptest.ResponseRecorder
					retry string
					says  string
				}{{atOnce, "600", "Wait 10 minutes,"}, {later, "90", "Wait 2 minutes,"}, {last, "60", "Wait 1 minute,"}, {end, "1", "Wait 1 minute,"}} {
					if want.rec.Code != http.StatusTooManyRequests || want.rec.Header().Get("Retry-After") != want.retry {
						t.Errorf("answer %d: code %d, Retry-After %q, want %s", i+1, want.rec.Code, want.rec.Header().Get("Retry-After"), want.retry)
					}
					if c.words && !strings.Contains(text(want.rec), want.says) {
						t.Errorf("answer %d does not say %q", i+1, want.says)
					}
				}
				if over.Code == http.StatusTooManyRequests {
					t.Error("still refused after the time it gave")
				}
			})
		})
	}
}

func TestWaitMinutes_RoundsUp(t *testing.T) {
	for seconds, want := range map[int]int{0: 1, 1: 1, 60: 1, 61: 2, 600: 10, 599: 10} {
		// Act
		got := waitMinutes(seconds)

		// Assert
		if got != want {
			t.Errorf("waitMinutes(%d) = %d, want %d", seconds, got, want)
		}
	}
}

func TestWelcome_InvitationInPlainWords(t *testing.T) {
	cases := map[string]struct {
		role     people.Role
		accounts []int64
		en, th   string
	}{
		"staff":          {people.RoleStaff, []int64{3}, "You are invited to Real Estate Demo as staff.", "คุณได้รับเชิญให้เข้าใช้ Real Estate Demo ในฐานะพนักงาน"},
		"owner":          {people.RoleOwner, []int64{3}, "You are invited to Real Estate Demo as owner.", "คุณได้รับเชิญให้เข้าใช้ Real Estate Demo ในฐานะเจ้าของธุรกิจ"},
		"staff, no name": {people.RoleStaff, nil, "You are invited as staff.", "คุณได้รับเชิญในฐานะพนักงาน"},
		"owner, no name": {people.RoleOwner, nil, "You are invited as owner.", "คุณได้รับเชิญในฐานะเจ้าของธุรกิจ"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newSignInEnv(t)
			e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 3, Name: "Real Estate Demo"}}}
			p := e.db.Add("invited@example.com", c.role, "")
			p.Accounts = c.accounts
			path := "/admin/welcome?t=" + e.link(t, p)

			// Act
			en, th := e.client().do(page(path)), e.client().do(inThai(page(path)))

			// Assert
			wantText(t, en, http.StatusOK, c.en)
			wantText(t, th, http.StatusOK, c.th)
		})
	}
}

// Each address answers the other's invitation as it answers a made-up link.
func TestWelcome_InvitationOnTheOtherAddress(t *testing.T) {
	for name, role := range map[string]people.Role{
		"client staff on the team address":  people.RoleStaff,
		"client owner on the team address":  people.RoleOwner,
		"Pronto team on the client address": people.RoleTeam,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newSignInEnv(t)
			e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 3, Name: "Real Estate Demo"}}}
			p := e.db.Add("invited@example.com", role, "")
			right, wrong := e.client(), e.env
			if role == people.RoleTeam {
				right, wrong = e.env, e.client()
			} else {
				p.Accounts = []int64{3}
			}
			token := e.link(t, p)

			// Act
			open := wrong.do(page("/admin/welcome?t=" + token))
			set := wrong.do(submit("/admin/welcome", "t", token, "name", "Mali", "password", personPW))
			invented := wrong.do(page("/admin/welcome?t=made-up"))
			unchanged := p.Password == "" && !e.db.Links[people.HashToken(token)].Used
			works := right.do(page("/admin/welcome?t=" + token))

			// Assert
			for _, rec := range []*httptest.ResponseRecorder{open, set} {
				if rec.Code != http.StatusGone || strings.ReplaceAll(text(rec), token, "made-up") != text(invented) {
					t.Errorf("code %d, or not the answer to a made-up link", rec.Code)
				}
				wantNoText(t, rec, "Real Estate Demo", "invited", "staff", "owner", "Pronto team")
			}
			if !unchanged {
				t.Error("the refused link was used")
			}
			wantText(t, works, http.StatusOK, "invited@example.com")
		})
	}
}

func TestWelcome_LinkNoLongerWorks(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	c := e.client()

	// Act
	en, th := c.do(page("/admin/welcome?t=made-up")), c.do(inThai(page("/admin/welcome?t=made-up")))
	back := c.do(submit("/admin/signin/lang", "lang", "th", "back", "/admin/welcome", "t", "made-up"))
	e.h.People.Mail = nil
	noMail := c.do(page("/admin/welcome?t=made-up"))

	// Assert
	wantText(t, en, http.StatusGone, "<h1>This link no longer works</h1>", "<title>This link no longer works · Pronto</title>",
		"Forgot your password?", `action="/admin/signin/lang"`, `name="back" value="/admin/welcome"`)
	wantText(t, th, http.StatusGone, "<h1>ลิงก์นี้ใช้ไม่ได้แล้ว</h1>")
	wantRedirect(t, back, "/admin/welcome?t=made-up")
	wantText(t, noMail, http.StatusGone, "Back to sign in")
	wantNoText(t, noMail, "Forgot your password?")
}

func TestSignIn_FootAndPasswordSaved(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	c := e.client()

	// Act
	team, client := e.do(page("/admin/signin")), c.do(page("/admin/signin"))
	clientTH := c.do(inThai(page("/admin/signin?why=password")))
	saved := c.do(page("/admin/signin?why=password"))

	// Assert
	wantText(t, team, http.StatusOK, "The Pronto team also enters a one-time code.")
	wantText(t, client, http.StatusOK, "No account yet? Ask your Pronto contact for an invitation.")
	wantNoText(t, client, "one-time code")
	wantText(t, saved, http.StatusOK, "Password saved. Sign in with your new password.")
	wantText(t, clientTH, http.StatusOK, "ตั้งรหัสผ่านเรียบร้อยแล้ว เข้าสู่ระบบด้วยรหัสผ่านใหม่ได้เลย", "ยังไม่มีบัญชี? ขอคำเชิญจากผู้ติดต่อ Pronto ของคุณ")
}

func TestSignIn_WrongAppCodeSaysWaitForTheNext(t *testing.T) {
	// Arrange
	const wait = "Wait for the next code and try again."
	e := newSignInEnv(t)
	p, _ := e.enrolled("team@example.com")
	fresh := e.person("new@example.com", people.RoleTeam)
	token, setup := e.session(t, p, false), e.session(t, fresh, false)
	e.do(signed(page("/admin/signin/setup"), setup))

	// Act
	app := e.do(signed(submit("/admin/signin/code", "code", "abc"), token))
	thai := e.do(inThai(signed(submit("/admin/signin/code", "code", "abc"), token)))
	first := e.do(signed(submit("/admin/signin/setup", "code", "abc"), setup))
	backup := e.do(signed(submit("/admin/signin/code", "code", "abc", "backup", "1"), token))

	// Assert
	wantText(t, app, http.StatusUnprocessableEntity, "That code is not right. "+wait)
	wantText(t, thai, http.StatusUnprocessableEntity, "รอรหัสชุดถัดไปแล้วลองอีกครั้ง")
	wantText(t, first, http.StatusUnprocessableEntity, wait)
	wantText(t, backup, http.StatusUnprocessableEntity, "That code is not right.")
	wantNoText(t, backup, wait)
}

// Error pages say so first, in the tab and to a screen reader, and mark the box
// the script moves the focus to.
func TestErrors_AreInTheTitle(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	bad := func() *http.Request {
		return submit("/admin/signin", "email", "nobody@example.com", "password", "wrong")
	}
	app := newAppEnv(t)
	staff := app.member("staff@example.com", people.RoleStaff, 3)
	noStatus := func() *http.Request {
		return submit("/admin/inventory", "action", "status", "account", "3", "collection", "1", "item", "10", "status", "")
	}

	// Act
	en, th, codes := e.do(bad()), e.do(inThai(bad())), e.do(page("/admin/signin?why=codes"))
	fine := e.do(page("/admin/signin"))
	inv, invTH := app.open(t, staff, noStatus()), app.open(t, staff, inThai(noStatus()))
	invFine := app.open(t, staff, page("/admin/inventory"))

	// Assert
	wantText(t, en, http.StatusUnprocessableEntity, "<title>Error: Sign in · Pronto</title>")
	wantText(t, th, http.StatusUnprocessableEntity, "<title>ข้อผิดพลาด: ")
	wantText(t, codes, http.StatusOK, "<title>Error: Sign in · Pronto</title>")
	wantText(t, inv, inv.Code, "<title>Error: Inventory & prices · Pronto</title>")
	wantText(t, invTH, invTH.Code, "<title>ข้อผิดพลาด: ")
	for _, rec := range []*httptest.ResponseRecorder{en, codes, inv} {
		if !regexp.MustCompile(`<(div|p) class="alert err" role="alert"[^>]* data-focus`).MatchString(rec.Body.String()) {
			t.Error("no error box for the focus to go to")
		}
	}
	wantNoText(t, fine, "<title>Error: ", "data-focus")
	wantNoText(t, invFine, "<title>Error: ", "data-focus")
}

func TestSignIn_SetupWordsPerDevice(t *testing.T) {
	// Arrange
	e := newSignInEnv(t)
	p := e.person("team@example.com", people.RoleTeam)

	// Act
	rec := e.do(signed(page("/admin/signin/setup"), e.session(t, p, false)))

	// Assert: both versions are in the page; the style sheet hides one from everybody.
	wantText(t, rec, http.StatusOK,
		`<p class="no-touch">Scan this with an authenticator app, or type the key into the app.`,
		`<p class="touch">Scan this with an authenticator app. On this phone, use the button below, or type the key into the app.`,
		`<a class="btn touch" href="otpauth://`, "@media (hover: none) and (pointer: coarse)")
}

func TestTeam_WordsForPricesAndBusiness(t *testing.T) {
	// Arrange
	e := newTeamEnv(t)
	e.member("owner@example.com", people.RoleOwner, 3)

	// Act
	en, th := e.open(t, page("/admin/team?account=3")), e.open(t, inThai(page("/admin/team?account=3")))

	// Assert
	wantText(t, en, http.StatusOK, "Sees inventory, confirms price changes")
	wantText(t, th, http.StatusOK, "ดูสินค้า และยืนยันการเปลี่ยนราคา", "รูปที่บอตส่งได้")
	wantNoText(t, th, "รูปที่บอทส่งได้", "อนุมัติการเปลี่ยนราคา")
}

func TestThai_IsMarkedInEnglishPages(t *testing.T) {
	cases := map[string]struct{ lang, in, want string }{
		"no Thai":          {langEN, "Plot A-01 <b>", "Plot A-01 &lt;b&gt;"},
		"only Thai":        {langEN, "โซนเหนือ", `<span lang="th">โซนเหนือ</span>`},
		"a Thai phrase":    {langEN, "Zone: ทิศ เหนือ, 2", `Zone: <span lang="th">ทิศ เหนือ</span>, 2`},
		"escaped":          {langEN, "ก<script>ข", `<span lang="th">ก</span>&lt;script&gt;<span lang="th">ข</span>`},
		"Thai page":        {langTH, "โซน <A>", "โซน &lt;A&gt;"},
		"nothing":          {langEN, "", ""},
		"currency is fine": {langEN, "฿90,000", "฿90,000"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			got := string(markThai(c.lang, c.in))

			// Assert
			if got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestThai_BusinessDataIsMarked(t *testing.T) {
	// Arrange
	e := newAppEnv(t)
	e.h.Places = &fakePlaces{accounts: []places.Place{{ID: 3, Name: "Sample Land Co"}, {ID: 5, Name: "ร้านตัวอย่าง"}}}
	staff := e.member("staff@example.com", people.RoleStaff, 3, 5)
	e.inv.collections[0].Name = "สวนตัวอย่าง"
	e.inv.items[0].Group = "โซนเหนือ"

	// Act
	en := e.open(t, staff, page("/admin/inventory?account=3")).Body.String()
	th := e.open(t, staff, inThai(page("/admin/inventory?account=3"))).Body.String()

	// Assert
	for _, want := range []string{`<span lang="th">สวนตัวอย่าง</span>`, `<span lang="th">โซนเหนือ</span>`, `<option value="5" lang="th">ร้านตัวอย่าง</option>`, `<span lang="th">ภาษา</span> / <span lang="en">Language</span>`} {
		if !strings.Contains(en, want) {
			t.Errorf("English page lacks %s", want)
		}
	}
	if strings.Contains(th, `<span lang="th">สวน`) {
		t.Error("a Thai page marks its own language")
	}
	if strings.Contains(en, `aria-label="ภาษา`) {
		t.Error("a label mixes two languages that cannot be marked")
	}
}

// The link is the first thing on every page with the menu.
func TestSkipLink_OnEveryPageWithAMenu(t *testing.T) {
	// Arrange
	files, err := pageFS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	e := newTeamEnv(t)

	// Act
	en, th := e.open(t, page("/admin/team")).Body.String(), e.open(t, inThai(page("/admin/team"))).Body.String()

	// Assert
	link := regexp.MustCompile(`(?s)<body[^>]*>\s*<div class="shell[^>]*>\s*<a class="skip" href="#main">([^<]+)</a>`)
	for body, want := range map[string]string{en: "Skip to content", th: "ข้ามไปที่เนื้อหา"} {
		if m := link.FindStringSubmatch(body); m == nil || m[1] != want {
			t.Errorf("first link = %q, want %q", m, want)
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `{{template "nav" "`) && !strings.Contains(string(b), `<main id="main"`) {
			t.Errorf("%s: the link leads nowhere", f.Name())
		}
	}
}
