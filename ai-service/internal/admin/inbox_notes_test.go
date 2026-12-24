package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
)

// A note a client's people do not see must not be noticeable to them.
// Issue: DEV-Johnstocker/chatwoot#1

const hiddenNote = "haggles hard"

// addNote writes a note directly in Chatwoot, as the newest thing in the chat.
func (e *inboxEnv) addNote(chat int64, id int64) {
	e.src.mu.Lock()
	defer e.src.mu.Unlock()
	now := time.Now()
	e.src.messages[chat] = append(e.src.messages[chat], inbox.Message{ID: id, From: inbox.Note, By: 99, Who: "Old Hand", Text: hiddenNote, At: now,
		Files: []inbox.File{{ID: 6, Kind: "file", Name: "x.pdf", URL: store + "doc"}}})
	for i := range e.src.chats {
		if c := &e.src.chats[i]; c.AccountID == 3 && c.ID == chat {
			c.NoteID, c.NotedAt, c.LastActivity, c.LastText, c.LastFile, c.LastIncoming, c.LastSender = id, now, now, "", "", false, inbox.Event
		}
	}
	e.h.Inbox.Chats = inbox.NewService(e.src) // nothing is kept from before
}

// longChat makes chat 43 one of n messages.
func (e *inboxEnv) longChat(n int) {
	var all []inbox.Message
	for i := range n {
		all = append(all, inbox.Message{ID: int64(4300 + i), From: inbox.Staff, Who: "Nok", Text: fmt.Sprintf("line %d.", i), At: time.Now().Add(time.Duration(i-n-20) * time.Minute)})
	}
	e.src.messages[43] = all
	e.src.chats[2].LastFile, e.src.chats[2].LastText = "", all[n-1].Text
	e.src.chats[2].LastActivity, e.src.chats[2].LastSender = all[n-1].At, inbox.Staff
}

func TestInbox_AHiddenNoteIsNotFoundBySearch(t *testing.T) {
	const what = "Only names, phone numbers and chat numbers are searched, not messages."
	// Arrange
	e := newInboxEnv(t)
	e.addNote(43, 4390)
	q := page("/admin/inbox?q=haggles")

	for _, p := range []*peopletest.Person{e.owner(), e.staff()} {
		// Act
		note, name := e.open(t, p, page("/admin/inbox?q=haggles")), e.open(t, p, page("/admin/inbox?q=Jane"))
		public := e.open(t, p, page("/admin/inbox?q=A-05"))

		// Assert
		wantText(t, note, 200, "No chat matches", what)
		wantText(t, name, 200, "/admin/inbox/43", what, `placeholder="Name, phone"`)
		wantText(t, public, 200, "No chat matches", what)
		if body := region(t, note, "rows"); strings.Contains(body, "/admin/inbox/43") || strings.Contains(body, "There may be more") {
			t.Errorf("%s: %s", p.Role, words(body))
		}
	}
	team := e.team(t, page("/admin/inbox?account=3&q=haggles"))
	wantText(t, team, 200, "/admin/inbox/43", `placeholder="Search chats"`)
	if strings.Contains(text(team), what) {
		t.Error("the team's search looks in messages")
	}
	if a, _ := e.h.readAsk(withPerson(q, people.Person{ID: 5, Role: "client_viewer"})); !a.filter.NamesOnly {
		t.Error("a later role searches messages")
	}
	if a, _ := e.h.readAsk(q); a.filter.NamesOnly {
		t.Error("the shared sign-in sees all notes and may search them")
	}
}

func TestInbox_AHiddenNoteChangesNothing(t *testing.T) {
	for _, n := range []int{3, 19, 20, 21, 45} {
		for _, address := range []string{"/admin/inbox?view=mine", "/admin/inbox?view=waiting", "/admin/inbox/43?view=waiting", "/admin/inbox/43/customer?view=mine"} {
			// Arrange
			e := newInboxEnv(t)
			e.longChat(n)
			p := e.owner()
			e.h.Inbox.Users = fakeChatUsers{p.ID: 70}
			first := e.open(t, p, page(address))
			poll := strings.TrimPrefix(section(t, text(first), `data-changed="`, `"`), `data-changed="`)

			// Act
			for id := range int64(3) {
				e.addNote(43, 4390+id)
			}
			e.src.messages[43] = append(e.src.messages[43], inbox.Message{ID: 4393, From: inbox.Note, Answers: 4392, Text: "✅ proposal 7", At: time.Now()})
			changed := e.open(t, p, page(poll))
			after := e.open(t, p, page(address))

			// Assert
			if strings.TrimSpace(changed.Body.String()) != `{"changed":false}` {
				t.Errorf("%d messages, %s: %s", n, address, changed.Body.String())
			}
			for _, part := range []string{"rows", "chips", "chat"} {
				if strings.Contains(text(first), `data-part="`+part+`"`) && words(region(t, first, part)) != words(region(t, after, part)) {
					t.Errorf("%d messages, %s: %s was\n%s\nis\n%s", n, address, part, words(region(t, first, part)), words(region(t, after, part)))
				}
			}
			// The team is told of it.
			if team := e.team(t, page("/admin/inbox/43?account=3")); !strings.Contains(text(team), hiddenNote) {
				t.Error("the team misses the note")
			}
		}
	}
}

// The bot answers a "#fix" note with a note. Who may read the one may read the
// other, and nobody else learns that there was one.
func TestInbox_TheAnswerToANote(t *testing.T) {
	const mine, theirs = "✅ proposal 7", "✅ proposal 8"
	for name, c := range map[string]struct {
		public int  // messages of the chat after the notes
		here   bool // the address shows the answer
	}{"new": {0, true}, "the note is on the page before": {18, true}, "both are": {20, false}} {
		// Arrange: the two answers come after both notes.
		e := newInboxEnv(t)
		owner := e.owner()
		e.h.Inbox.Users = fakeChatUsers{owner.ID: 70}
		e.longChat(30)
		at := time.Now()
		e.src.messages[43] = append(e.src.messages[43],
			inbox.Message{ID: 4390, From: inbox.Note, By: 99, Who: "Old Hand", Text: hiddenNote, At: at},
			inbox.Message{ID: 4391, From: inbox.Note, By: 70, Who: "Mali", Text: "#fix 100 baht", At: at},
			inbox.Message{ID: 4392, From: inbox.Note, Answers: 4390, Text: theirs, At: at},
			inbox.Message{ID: 4393, From: inbox.Note, Answers: 4391, Text: mine, At: at})
		for i := range c.public {
			e.src.messages[43] = append(e.src.messages[43], inbox.Message{ID: int64(4400 + i), From: inbox.Customer, Text: "more", At: at})
		}
		e.h.Inbox.Chats = inbox.NewService(e.src)

		// Act
		client, team := e.open(t, owner, page("/admin/inbox/43")), e.team(t, page("/admin/inbox/43?account=3"))

		// Assert
		if body := text(client); strings.Contains(body, mine) != c.here || strings.Contains(body, theirs) || strings.Contains(body, hiddenNote) {
			t.Errorf("%s: a client's page: mine %v, theirs %v", name, strings.Contains(body, mine), strings.Contains(body, theirs))
		}
		if c.here && !strings.Contains(text(team), theirs) {
			t.Errorf("%s: the team misses an answer", name)
		}
	}
}

// A file of a hidden note is answered word for word like one that is not there.
func TestInbox_AHiddenNotesFileIsLikeNone(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.addNote(43, 4390)

	// Act
	hidden, none := e.open(t, e.owner(), page("/admin/inbox/43/files/4390/6")), e.open(t, e.owner(), page("/admin/inbox/43/files/4391/6"))

	// Assert
	if hidden.Code != 404 || hidden.Code != none.Code || hidden.Body.String() != none.Body.String() || fmt.Sprint(hidden.Header()) != fmt.Sprint(none.Header()) || len(e.files.opened) != 0 {
		t.Fatalf("%d %q, and for none %d %q", hidden.Code, hidden.Body, none.Code, none.Body)
	}
}

// Three people of one business load large files to phones that take nothing.
func TestInbox_OneBusinessLeavesPlacesForFiles(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	whole := strings.Repeat("x", readAhead+4096)
	e.files.files[store+"doc"] = whole
	e.src.messages[51] = []inbox.Message{{ID: 501, From: inbox.Customer, Files: []inbox.File{{ID: 5, Kind: "file", Name: "x.pdf", URL: store + "doc"}}}}
	goOn, left := make(chan struct{}), make(chan struct{}, 6)
	phones := make([]*slowPhone, 6)
	for i := range phones {
		phones[i] = &slowPhone{httptest.NewRecorder(), make(chan struct{}), goOn}
	}
	other := e.session(t, e.member("rival@example.com", people.RoleOwner, 4), true)
	var signedIn []string
	for _, p := range []*peopletest.Person{e.owner(), e.staff(), e.member("third@example.com", people.RoleOwner, 3)} {
		signedIn = append(signedIn, e.session(t, p, true))
	}
	for i, in := range signedIn {
		for _, phone := range phones[2*i : 2*i+2] {
			go func() { e.app.ServeHTTP(phone, signed(page(largeFile), in)); left <- struct{}{} }()
		}
	}
	time.Sleep(100 * time.Millisecond)

	// Act
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() { got <- serve(e.app, signed(page("/admin/inbox/51/files/501/5"), other)) }()

	// Assert
	select {
	case rec := <-got:
		if rec.Code != 200 || rec.Body.Len() != len(whole) {
			t.Errorf("the other business got %d, %d bytes", rec.Code, rec.Body.Len())
		}
	case <-time.After(2 * time.Second):
		t.Error("the other business waits for the first one's phones")
	}
	close(goOn)
	for range phones {
		<-left
	}
}

// The phone takes a little all the time, so no single piece is late.
func TestSendSlowly_HasAnEnd(t *testing.T) {
	// Arrange
	const size = 64 << 20
	sent := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent <- sendSlowly(w, &slowBody{size: size}, time.Now().Add(300*time.Millisecond))
	}))
	defer srv.Close()
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	go func() {
		for b := make([]byte, 64<<10); ; time.Sleep(5 * time.Millisecond) {
			if _, err := res.Body.Read(b); err != nil {
				return
			}
		}
	}()

	// Act
	select {
	case err = <-sent:
	case <-time.After(3 * time.Second):
		t.Fatal("still sending long after the end")
	}

	// Assert
	if err == nil {
		t.Fatal("the whole file, at that speed")
	}
}
