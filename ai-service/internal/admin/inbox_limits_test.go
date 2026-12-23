package admin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// The Inbox when Chatwoot is slow, refuses or answers only in part, and when
// one person asks for a lot. Issue: DEV-Johnstocker/chatwoot#1

func byScript(r *http.Request) *http.Request { r.Header.Set(refreshHeader, "1"); return r }

func TestInbox_ARefusedCountFailsNoPage(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.src.errCount = errors.New("chatwoot /conversations/meta: status 429")

	// Act
	rec := e.open(t, e.owner(), page("/admin/inbox/41"))
	poll := e.open(t, e.owner(), page("/admin/inbox/changed?chat=41"))

	// Assert
	wantWords(t, rec, "คุณธีร์", "มีแปลงไม่เกิน 60 ตารางวาไหม", "Bot is answering 1", "All open 3")
	if views := words(region(t, rec, "views")); rec.Code != 200 || poll.Code != 200 || strings.Contains(views, "-1") || !strings.Contains(views, "Messenger LINE") {
		t.Fatalf("page %d, poll %d, views %q", rec.Code, poll.Code, views)
	}
}

func TestInbox_OneChatFailsAloneAndTheListStays(t *testing.T) {
	for name, c := range map[string]struct {
		chat, thread error
		poll         int
	}{
		"its answer is too long":  {thread: inbox.ErrTooLong, poll: http.StatusOK},
		"Chatwoot fails just now": {chat: errors.New("status 500"), poll: http.StatusServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newInboxEnv(t)
			e.src.errChat, e.src.errThread = c.chat, c.thread

			// Act
			rec := e.open(t, e.owner(), page("/admin/inbox/41"))
			poll := e.open(t, e.owner(), page("/admin/inbox/changed?chat=41"))

			// Assert: a passing failure keeps the open page as it is.
			wantText(t, rec, 200, "This chat cannot be shown right now.", "Try again")
			if !strings.Contains(words(region(t, rec, "rows")), "ขอนัดดูแปลง A-05") || poll.Code != c.poll {
				t.Fatalf("the list is gone, or poll %d", poll.Code)
			}
			if !strings.Contains(e.logs.String(), `"conversation_id":41`) {
				t.Error("nothing in the log")
			}
		})
	}
}

func TestInbox_TheReadersTokenIsAnOutage(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.src.err = inbox.ErrReaderRefused

	for _, path := range inboxURLs {
		// Act
		rec := e.open(t, e.owner(), page(path))

		// Assert
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "not connected") {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if logs := e.logs.String(); !strings.Contains(logs, `"level":"ERROR"`) || !strings.Contains(logs, "reader's token") {
		t.Errorf("log: %s", logs)
	}
}

func TestInbox_NotesOfStaff(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.src.messages[41] = append(e.src.messages[41], inbox.Message{ID: 405, From: inbox.Note, Who: "คุณนก", Text: "ลูกค้าเก่า <b>ใจดี</b>", At: time.Now(),
		Files: []inbox.File{{ID: 6, Kind: "file", Name: "x.pdf", URL: store + "doc"}}},
		inbox.Message{ID: 406, From: inbox.Customer, Text: "ยาวมาก", Cut: true, At: time.Now()})

	// Act
	rec := e.open(t, e.staff(), page("/admin/inbox/41"))
	th := e.open(t, e.staff(), inThai(page("/admin/inbox/41")))

	// Assert
	line := section(t, text(rec), `data-key="405"`, "</li>")
	if !strings.Contains(line, `class="note"`) || !strings.Contains(words(line), "คุณนก · Only your team sees this") || !strings.Contains(rec.Body.String(), "&lt;b&gt;") ||
		!strings.Contains(line, "/admin/inbox/41/files/405/6") {
		t.Errorf("note: %s", line)
	}
	wantText(t, rec, 200, "This is only the beginning of a very long message.")
	wantText(t, th, 200, "เฉพาะทีมของคุณเห็นข้อความนี้")
}

func TestInbox_SeeMyChatsOnlyWithChats(t *testing.T) {
	// Arrange: nobody waits, and the colleague has a chat.
	e := newInboxEnv(t)
	e.src.chats = e.src.chats[1:3]
	nok := e.staff()
	e.h.Inbox.Users = fakeChatUsers{nok.ID: 70}

	// Act
	has := e.open(t, nok, page("/admin/inbox?view=needs"))
	hasNot := e.open(t, e.member("new@example.com", people.RoleStaff, 3), page("/admin/inbox?view=needs"))

	// Assert
	wantText(t, has, 200, "No customer is waiting", "See my chats")
	wantText(t, hasNot, 200, "No customer is waiting")
	if strings.Contains(hasNot.Body.String(), "See my chats") {
		t.Error("a way to chats this person does not have")
	}
}

func TestInbox_ANewRoleSeesLess(t *testing.T) {
	// Arrange
	h := &Handler{}
	for role, limited := range map[people.Role]bool{people.RoleTeam: false, people.RoleOwner: false, people.RoleStaff: true, "client_guest": true, "": true} {
		// Act
		a, ok := h.readAsk(withPerson(page("/admin/inbox?account=3&view=bot"), people.Person{ID: 1, Role: role}))

		// Assert
		if !ok || a.limited != limited || a.filter.Limited != limited || (a.filter.View == inbox.Bot) == limited {
			t.Errorf("%q: limited %v, view %q", role, a.limited, a.filter.View)
		}
	}
	// Act: the shared sign-in names no person.
	a, _ := h.readAsk(page("/admin/inbox?account=3"))

	// Assert
	if a.limited {
		t.Error("the sign-in without a person is the team's")
	}
}

func TestInbox_SearchSaysWhatIsMissing(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.src.more, e.src.missed = true, errors.New("chatwoot /conversations/search: status 500")

	// Act
	some := e.open(t, e.owner(), page("/admin/inbox?q=Jane"))
	none := e.open(t, e.owner(), page("/admin/inbox?q=zzz"))

	// Assert
	wantText(t, some, 200, "There may be more. Add a word to find others.", "The messages could not be searched, so chats may be missing here.")
	wantText(t, none, 200, "No chat matches", "The messages could not be searched, so chats may be missing here.")
	logs := e.logs.String()
	if !strings.Contains(logs, "status 500") || !strings.Contains(logs, `"account_id":3`) || strings.Contains(logs, "Jane") || strings.Contains(logs, "zzz") {
		t.Fatalf("log: %s", logs)
	}
}

func TestInbox_ARefreshNeverSearches(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	owner := e.owner()
	first := e.open(t, owner, page("/admin/inbox/41?q=Jane"))
	address := section(t, text(first), `data-changed="`, `"`)
	address = strings.TrimPrefix(address, `data-changed="`)
	e.h.Inbox.Chats = inbox.NewService(e.src) // what was found is no longer kept

	// Act
	poll := e.open(t, owner, page(address))
	redraw := e.open(t, owner, byScript(page("/admin/inbox/41?q=Jane")))

	// Assert
	if len(e.src.marks) != 1 {
		t.Fatalf("searched %d times", len(e.src.marks))
	}
	if !strings.Contains(poll.Body.String(), "false") || !strings.Contains(redraw.Body.String(), `data-part="rows" data-held`) || !strings.Contains(text(first), `data-part="rows">`) {
		t.Fatalf("poll %s; the redraw must leave the found chats in place", poll.Body)
	}
}

func TestInbox_SearchesOfOnePersonAreLimited(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	owner, staff := e.owner(), e.staff()
	for i := range maxSearches {
		if rec := e.open(t, owner, page(fmt.Sprint("/admin/inbox?q=word", i))); rec.Code != 200 {
			t.Fatalf("search %d: %d", i, rec.Code)
		}
	}

	// Act
	over := e.open(t, owner, page("/admin/inbox?q=one+more"))
	plain := e.open(t, owner, page("/admin/inbox"))
	other := e.open(t, staff, page("/admin/inbox?q=one+more"))

	// Assert
	wantText(t, over, http.StatusTooManyRequests, "You searched many times in a short while.")
	if plain.Code != 200 || other.Code != 200 || len(e.src.marks) != maxSearches+1 {
		t.Fatalf("plain %d, a colleague %d, %d searches", plain.Code, other.Code, len(e.src.marks))
	}
}

// slowBody gives size bytes in pieces with a pause before each.
type slowBody struct {
	size  int
	pause time.Duration
	wait  chan struct{} // when set, the end waits for it
}

func (s *slowBody) Read(p []byte) (int, error) {
	if s.size <= 0 {
		if s.wait != nil {
			<-s.wait
		}
		return 0, io.EOF
	}
	time.Sleep(s.pause)
	n := min(len(p), s.size, 200<<10)
	s.size -= n
	return n, nil
}
func (*slowBody) Close() error { return nil }

func TestInbox_ALargeFileOutlivesTheServersLimits(t *testing.T) {
	// Arrange: the server gives a page 300 ms; the file takes about a second.
	e := newInboxEnv(t)
	const size = 3 << 20
	e.files.body = func() io.ReadCloser { return &slowBody{size: size, pause: 30 * time.Millisecond} }
	srv := httptest.NewUnstartedServer(e.app)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	srv.Start()
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/admin/inbox/41/files/403/2", nil)
	client := &http.Client{}

	// Act
	res, err := client.Do(signed(req, e.session(t, e.owner(), true)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	n, err := io.Copy(io.Discard, res.Body)

	// Assert
	if err != nil || n != size || res.StatusCode != 200 {
		t.Fatalf("%d, %d of %d bytes, %v", res.StatusCode, n, size, err)
	}
}

func TestInbox_LargeFilesLeaveRoomForPictures(t *testing.T) {
	// Arrange: one person is loading a large file that does not end.
	e := newInboxEnv(t)
	wait := make(chan struct{})
	e.files.body = func() io.ReadCloser { return &slowBody{size: readAhead + 1, wait: wait} }
	owner, staff := e.owner(), e.staff()
	ownerIn, staffIn := e.session(t, owner, true), e.session(t, staff, true)
	const large, picture = "/admin/inbox/41/files/403/2", "/admin/inbox/41/files/403/1"
	first := make(chan int, 2)
	go func() { first <- serve(e.app, signed(page(large), ownerIn)).Code }()
	for e.h.Inbox.files.loading() == 0 {
		time.Sleep(time.Millisecond)
	}

	// Act
	again := serve(e.app, signed(page(large), ownerIn))
	small := serve(e.app, signed(page(picture), ownerIn))
	go func() { first <- serve(e.app, signed(page(large), staffIn)).Code }()
	for e.h.Inbox.files.loading() < maxLarge {
		time.Sleep(time.Millisecond)
	}
	close(wait)

	// Assert
	if again.Code != http.StatusServiceUnavailable || again.Header().Get("Retry-After") == "" || small.Code != 200 {
		t.Fatalf("a second large file %d, a picture meanwhile %d", again.Code, small.Code)
	}
	if a, b := <-first, <-first; a != 200 || b != 200 || e.h.Inbox.files.loading() != 0 {
		t.Fatalf("%d %d, %d still counted", a, b, e.h.Inbox.files.loading())
	}
}

func TestInbox_AnOpenPageIsNoUseOfTheSession(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	owner, team := e.session(t, e.owner(), true), ""
	p, _ := e.enrolled("team@example.com")
	team = e.session(t, p, true)
	uses := func(token string) int { return e.db.Sessions[people.HashToken(token)].Uses }

	// Act: what admin.js asks, and one page a person opened.
	for _, r := range []func() *http.Request{func() *http.Request { return page("/admin/inbox/changed?account=3&chat=41") }, func() *http.Request { return byScript(page("/admin/inbox/41?account=3")) }} {
		if rec := serve(e.app, signed(r(), owner)); rec.Code != 200 {
			t.Fatalf("client: %d", rec.Code)
		}
		if rec := e.do(signed(r(), team)); rec.Code != 200 {
			t.Fatalf("team: %d", rec.Code)
		}
	}
	idleOwner, idleTeam := uses(owner), uses(team)
	serve(e.app, signed(page("/admin/inbox"), owner))
	serve(e.app, signed(byScript(page("/admin/inventory")), owner))

	// Assert
	if idleOwner != 0 || idleTeam != 0 || uses(owner) != 2 {
		t.Fatalf("the script counted as use %d and %d times; two pages %d", idleOwner, idleTeam, uses(owner))
	}
}

// Straight at the sign-in check: there is no POST route on the Inbox yet, and
// the rule must hold for the first one.
func TestInbox_WhatAPersonDoesIsUseOfTheSession(t *testing.T) {
	for name, r := range map[string]*http.Request{
		"a click":                 page("/admin/inbox/41?account=3"),
		"a picture":               page("/admin/inbox/41/files/403/1?account=3&size=small"),
		"a marked POST":           byScript(httptest.NewRequest(http.MethodPost, "/admin/inbox/41?account=3", nil)),
		"a marked POST to news":   byScript(httptest.NewRequest(http.MethodPost, "/admin/inbox/changed?account=3", nil)),
		"a marked page elsewhere": byScript(page("/admin/inventory?account=3")),
		"a page named alike":      byScript(page("/admin/inboxes")),
	} {
		// Arrange
		e := newInboxEnv(t)
		p, _ := e.enrolled("team@example.com")
		team, owner := e.session(t, p, true), e.session(t, e.owner(), true)
		let := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})

		// Act
		e.h.requireAuth(let).ServeHTTP(httptest.NewRecorder(), signed(r.Clone(r.Context()), team))
		e.h.requirePerson(people.SideClient, let).ServeHTTP(httptest.NewRecorder(), signed(r.Clone(r.Context()), owner))

		// Assert
		for _, token := range []string{team, owner} {
			if n := e.db.Sessions[people.HashToken(token)].Uses; n != 1 {
				t.Errorf("%s counted as use %d times", name, n)
			}
		}
	}
}
