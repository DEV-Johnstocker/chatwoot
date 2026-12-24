package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// Nobody uses up the Inbox for the others, and who may read a note.
// Issue: DEV-Johnstocker/chatwoot#1

func TestInbox_OnePersonCannotAskWithoutEnd(t *testing.T) {
	// Arrange: somebody goes through the chat numbers.
	e := newInboxEnv(t)
	loop, colleague := e.owner(), e.staff()
	in := e.session(t, loop, true)
	for i := range maxViews {
		if rec := serve(e.app, signed(page(fmt.Sprint("/admin/inbox/", 1000+i)), in)); rec.Code != 404 {
			t.Fatalf("page %d: %d", i, rec.Code)
		}
	}
	asked := len(e.src.accts)

	// Act
	chat := serve(e.app, signed(page("/admin/inbox/41"), in))
	list := serve(e.app, signed(page("/admin/inbox"), in))
	changed := serve(e.app, signed(page("/admin/inbox/changed?v=x"), in))
	file := serve(e.app, signed(page("/admin/inbox/41/files/403/1"), in))
	after := len(e.src.accts)
	other := e.open(t, colleague, page("/admin/inbox/41"))

	// Assert: Chatwoot heard nothing of it, and nothing of a chat is told.
	for name, rec := range map[string]*httptest.ResponseRecorder{"chat": chat, "list": list, "changed": changed, "file": file} {
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || strings.Contains(rec.Body.String(), "คุณธีร์") {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	wantWords(t, chat, "You opened very many pages in a short while. Wait a minute and try again.")
	if after != asked || len(e.files.opened) != 0 || other.Code != 200 {
		t.Fatalf("chatwoot was asked %d times more, %d files, a colleague got %d", after-asked, len(e.files.opened), other.Code)
	}
}

const largeFile, smallPicture = "/admin/inbox/41/files/403/2", "/admin/inbox/41/files/403/1?size=small"

// Two people are loading large files when a third opens a photo from a phone.
func TestInbox_ALargePhotoWaitsForItsTurn(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.h.Inbox.Turns = turns.New(5)
	wait := make(chan struct{})
	e.files.body = func() io.ReadCloser { return &slowBody{size: readAhead + 1, wait: wait} }
	codes := make(chan int, 3)
	load := func(in string) { go func() { codes <- serve(e.app, signed(page(largeFile), in)).Code }() }
	ownerIn, staffIn := e.session(t, e.owner(), true), e.session(t, e.staff(), true)
	thirdIn := e.session(t, e.member("third@example.com", people.RoleOwner, 3), true)
	load(ownerIn)
	load(staffIn)
	time.Sleep(50 * time.Millisecond)

	// Act
	load(thirdIn)
	time.Sleep(50 * time.Millisecond)
	picture := serve(e.app, signed(page(smallPicture), thirdIn))
	opened := e.files.count(store + "doc")
	close(wait)

	// Assert
	for range 3 {
		if code := <-codes; code != 200 {
			t.Errorf("a large file: %d", code)
		}
	}
	if picture.Code != 200 || opened != 1 {
		t.Fatalf("a picture meanwhile %d, %d large files at once", picture.Code, opened)
	}
}

func (f *fakeFiles) count(raw string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, o := range f.opened {
		if o == raw {
			n++
		}
	}
	return n
}

// slowPhone takes nothing before go is closed.
type slowPhone struct {
	*httptest.ResponseRecorder
	begun, goOn chan struct{}
}

func (p *slowPhone) Write(b []byte) (int, error) {
	select {
	case <-p.begun:
	default:
		close(p.begun)
	}
	<-p.goOn
	return p.ResponseRecorder.Write(b)
}

// Chatwoot is done with a file before the phone gets the first of it.
func TestInbox_ASlowPhoneHoldsNoThread(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.h.Inbox.Turns = turns.New(3)
	whole := strings.Repeat("0123456789abcdef", (readAhead+4096)/16)
	e.files.body = func() io.ReadCloser { return io.NopCloser(strings.NewReader(whole)) }
	phone := &slowPhone{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	in, done := e.session(t, e.owner(), true), make(chan struct{})

	// Act
	go func() { defer close(done); e.app.ServeHTTP(phone, signed(page(largeFile), in)) }()
	<-phone.begun
	_, leave, err := e.h.Inbox.Turns.Enter(context.Background(), turns.Slow, time.Second)
	leave()
	close(phone.goOn)
	<-done

	// Assert
	if err != nil || phone.Code != 200 || phone.Body.String() != whole {
		t.Fatalf("a place while the phone is slow: %v; then %d, %d bytes of %d", err, phone.Code, phone.Body.Len(), len(whole))
	}
}

func TestInbox_NotesOnlyFromPeopleOfPronto(t *testing.T) {
	const ours, old = "note written in Pronto", "note written in Chatwoot"
	see := func(t *testing.T, rec *httptest.ResponseRecorder, wantOurs, wantOld bool) {
		t.Helper()
		body := text(rec)
		if rec.Code != 200 || strings.Contains(body, ours) != wantOurs || strings.Contains(body, old) != wantOld || strings.Contains(body, "Old Hand") != wantOld {
			t.Errorf("%d: ours %v, the old one %v", rec.Code, strings.Contains(body, ours), strings.Contains(body, old))
		}
	}
	for name, broken := range map[string]bool{"known": false, "the database is down": true} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newInboxEnv(t)
			users := fakeChatUsers{12345: 80}
			if broken {
				users[0] = 0
			}
			e.h.Inbox.Users = users
			doc := []inbox.File{{ID: 6, Kind: "file", Name: "x.pdf", URL: store + "doc"}}
			e.src.messages[41] = append(e.src.messages[41],
				inbox.Message{ID: 405, From: inbox.Note, By: 80, Who: "Mali", Text: ours, At: time.Now(), Files: doc},
				inbox.Message{ID: 406, From: inbox.Note, By: 70, Who: "Old Hand", Text: old, At: time.Now(), Files: doc})

			for _, in := range []string{e.session(t, e.owner(), true), e.session(t, e.staff(), true)} {
				// Act
				chat := serve(e.app, signed(page("/admin/inbox/41"), in))
				before := len(e.files.opened)
				hidden := serve(e.app, signed(page("/admin/inbox/41/files/406/6"), in))
				reached := len(e.files.opened) - before
				shown := serve(e.app, signed(page("/admin/inbox/41/files/405/6"), in))

				// Assert
				see(t, chat, !broken, false)
				if hidden.Code != 404 || reached != 0 || (shown.Code == 200) != !broken {
					t.Errorf("file of the old note %d, opened %d; of ours %d", hidden.Code, reached, shown.Code)
				}
			}
			// A role that is added later is no team; the shared sign-in is.
			later := withPerson(page("/admin/inbox/41"), people.Person{ID: 5, Role: "client_viewer"})
			if n, want := len(e.h.shownTo(later.Context(), later, inboxAsk{acct: 3, chat: 41}, e.src.messages[41])), len(e.src.messages[41]); (n == want-1) != !broken || n == want {
				t.Errorf("a later role sees %d of %d", n, want)
			}
			if r := page("/admin/inbox/41"); len(e.h.shownTo(r.Context(), r, inboxAsk{}, e.src.messages[41])) != len(e.src.messages[41]) {
				t.Error("the shared sign-in misses notes")
			}
			see(t, e.team(t, page("/admin/inbox/41?account=3")), true, true)
			if strings.Contains(e.logs.String(), "database down") != broken {
				t.Errorf("log %s", e.logs.String())
			}
		})
	}
}

const chooseAgain = "The file is not kept here. Choose it again before you send."

func TestSend_SaysThatTheFileIsGone(t *testing.T) {
	pdf := &formFile{"plan.pdf", "application/pdf", "%PDF-1.7"}
	for name, c := range map[string]struct {
		file *formFile
		do   func(*actEnv)
		says bool
	}{
		"refused with a file":    {pdf, func(e *actEnv) { e.answer = 422 }, true},
		"refused without one":    {nil, func(e *actEnv) { e.answer = 422 }, false},
		"nobody knows":           {pdf, func(e *actEnv) { e.answer = -1 }, true},
		"a colleague has it":     {pdf, func(e *actEnv) { e.set(41, func(c *inbox.Chat) { c.AssigneeID, c.Assignee = 70, "Nok" }) }, true},
		"other files on the way": {pdf, func(e *actEnv) { e.h.Inbox.uploads.taken = map[string]int{"all": maxUploads} }, true},
		"an empty file":          {&formFile{"plan.pdf", "application/pdf", ""}, func(*actEnv) {}, false},
		"a kind it does not take": {pdf, func(e *actEnv) {
			e.answer, e.said = 422, `{"error":"Validation failed: Attachments file type not supported"}`
		}, false},
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)
		c.do(e)
		p := e.writer(people.RoleOwner)

		// Act
		rec := e.open(t, p, sendForm(41, c.file, message("reply", "with words")...))

		// Assert
		if rec.Code < 400 || strings.Contains(words(text(rec)), chooseAgain) != c.says {
			t.Errorf("%s: %d, says %v", name, rec.Code, !c.says)
		}
	}
}

func TestInbox_ANoteStopsTheBotsAnswerAndSaysSo(t *testing.T) {
	const line = "After a note the bot does not send the reply it is still writing. It answers the customer's next message."
	// Arrange
	e := newActEnv(t)
	p := e.writer(people.RoleOwner)

	// Act
	bots := e.open(t, p, page("/admin/inbox/42?account=3"))
	nobodys := e.open(t, p, page("/admin/inbox/41?account=3"))

	// Assert
	note := section(t, text(bots), `class="inbox-panel note"`, "</form>")
	if !strings.Contains(words(note), line) || !strings.Contains(note, `aria-describedby="note-bot"`) || strings.Contains(words(text(nobodys)), line) {
		t.Fatalf("note box: %s", words(note))
	}
}

func TestAct_NoTurnIsNotNow(t *testing.T) {
	// Act
	why := refusalOf(fmt.Errorf("visit: %w", turns.ErrBusy))

	// Assert
	if got := why.words("en", true); why.status != http.StatusServiceUnavailable || got != "Your message was not sent. Try again in a moment." {
		t.Fatalf("%d %q", why.status, got)
	}
}

// Files of up to 1 MB wait in memory for phones that take nothing. ai-service has
// 256 MB on STAGING, and the bot runs in it.
func TestInbox_SlowPhonesDoNotFillTheMemory(t *testing.T) {
	// Arrange: 6 people of two businesses, 12 files each.
	e := newInboxEnv(t)
	whole := strings.Repeat("x", readAhead-1)
	e.files.files[store+"doc"] = whole
	file := []inbox.File{{ID: 5, Kind: "file", Name: "x.pdf", Size: readAhead - 1, URL: store + "doc"}}
	e.src.messages[41] = []inbox.Message{{ID: 410, From: inbox.Customer, Files: file}}
	e.src.messages[51] = []inbox.Message{{ID: 510, From: inbox.Customer, Files: file}}
	const each = 12
	goOn, left := make(chan struct{}), make(chan struct{}, 6*each)
	var phones []*slowPhone
	load := func(address, in string) {
		p := &slowPhone{httptest.NewRecorder(), make(chan struct{}), goOn}
		phones = append(phones, p)
		go func() { e.app.ServeHTTP(p, signed(page(address), in)); left <- struct{}{} }()
	}
	begun := func(some []*slowPhone) (n int) {
		for _, p := range some {
			select {
			case <-p.begun:
				n++
			default:
			}
		}
		return n
	}
	var signedIn []string
	for i := range 6 {
		signedIn = append(signedIn, e.session(t, e.member(fmt.Sprintf("p%d@example.com", i), people.RoleOwner, 3+int64(i/4)), true))
	}
	before := heapInUse()

	// Act
	for _, in := range signedIn[:4] {
		for range each {
			load("/admin/inbox/41/files/410/5", in)
		}
	}
	time.Sleep(300 * time.Millisecond)
	first, business := begun(phones[:each]), begun(phones)
	for _, in := range signedIn[4:] {
		for range each {
			load("/admin/inbox/51/files/510/5", in)
		}
	}
	time.Sleep(300 * time.Millisecond)
	all, used := begun(phones), heapInUse()-before
	close(goOn)
	for range phones {
		<-left
	}

	// Assert: the others waited a little, and everybody got the whole file.
	t.Logf("%d phones: %d files in memory, %d MB", len(phones), all, used>>20)
	if first > maxOwnHeld || business != maxBusinessHeld || all != maxHeld || used > (maxHeld+4)<<20 {
		t.Errorf("one person %d, one business %d, all %d files; %d MB", first, business, all, used>>20)
	}
	for i, p := range phones {
		if p.Code != 200 || p.Body.Len() != len(whole) {
			t.Fatalf("phone %d: %d, %d bytes", i, p.Code, p.Body.Len())
		}
	}
}

// A place in memory that does not come free ends it: the original would only
// wait a second time. A small picture that Chatwoot is slow with is different.
func TestInbox_NoPlaceForASmallPicture(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(*inboxEnv)
		code    int
		waits   time.Duration
		opened  []string
	}{
		"no place": {func(e *inboxEnv) { e.h.Inbox.held.taken = map[string]int{"all": maxHeld} },
			http.StatusServiceUnavailable, fileWait, nil},
		"slow in Chatwoot": {func(e *inboxEnv) { e.files.slow = store + "map-small" },
			http.StatusOK, 0, []string{store + "map-small", store + "map"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Arrange
				e := newInboxEnv(t)
				in := e.session(t, e.owner(), true)
				c.prepare(e)
				begun := time.Now()

				// Act
				rec := serve(e.app, signed(page(smallPicture), in))

				// Assert
				if took := time.Since(begun); rec.Code != c.code || took != c.waits || !slices.Equal(e.files.opened, c.opened) {
					t.Fatalf("%d after %v, opened %q", rec.Code, took, e.files.opened)
				}
			})
		})
	}
}

func heapInUse() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestFileSlots(t *testing.T) {
	// Arrange
	var s slots
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var leave []func()
	for range maxOwnKept {
		done, err := s.enter(ctx, keptLimits("1", 3)...)
		if err != nil {
			t.Fatal(err)
		}
		leave = append(leave, done)
	}

	// Act
	_, errThird := s.enter(ctx, keptLimits("1", 3)...)
	other, errOther := s.enter(context.Background(), keptLimits("2", 3)...)
	leave[0]()
	again, errAgain := s.enter(context.Background(), keptLimits("1", 3)...)

	// Assert
	if errThird == nil || errOther != nil || errAgain != nil {
		t.Fatalf("third %v, somebody else %v, after one ended %v", errThird, errOther, errAgain)
	}
	for _, l := range slices.Concat(leave, []func(){other, again}) {
		l()
	}
	if len(s.taken) != 0 {
		t.Fatalf("%v still counted", s.taken)
	}
}
