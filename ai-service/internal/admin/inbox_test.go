package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/leads"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/media"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/referral"
)

// Reading chats on the Inbox page, at both addresses.
// Issue: DEV-Johnstocker/chatwoot#1

// fakeChats is a Chatwoot whose reader sees several businesses.
type fakeChats struct {
	mu       sync.Mutex // the service asks side by side
	chats    []inbox.Chat
	messages map[int64][]inbox.Message // by chat of business 3
	err      error
	accts    []int64 // every business that was asked about
	threads  int
	marks    []string
	// What fails alone: the counts of the channels, one chat, its messages.
	errCount, errChat, errThread error
	more                         bool
	missed                       error
}

func (f *fakeChats) List(_ context.Context, acct int64, q inbox.Query) (inbox.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accts = append(f.accts, acct)
	var out []inbox.Chat
	for _, c := range f.chats {
		if c.AccountID == acct && (len(q.Statuses) == 0 || slices.Contains(q.Statuses, c.Status)) && (q.Assignee == 0 || q.Assignee == c.AssigneeID) &&
			(len(q.Inboxes) == 0 || slices.Contains(q.Inboxes, c.InboxID)) && (len(q.IDs) == 0 || slices.Contains(q.IDs, c.ID)) {
			out = append(out, c)
		}
	}
	from := min((max(q.Page, 1)-1)*inbox.PageSize, len(out))
	return inbox.Page{Chats: out[from:min(from+inbox.PageSize, len(out))], Total: len(out)}, f.err
}

func (f *fakeChats) Count(ctx context.Context, acct int64, status string, inboxes []int64) (int, error) {
	p, err := f.List(ctx, acct, inbox.Query{Statuses: []string{status}, Inboxes: inboxes})
	return p.Total, errors.Join(err, f.errCount)
}

func (f *fakeChats) Chat(_ context.Context, acct, id int64) (inbox.Chat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accts = append(f.accts, acct)
	for _, c := range f.chats {
		if c.AccountID == acct && c.ID == id {
			return c, errors.Join(f.err, f.errChat)
		}
	}
	return inbox.Chat{}, inbox.ErrNotFound
}

func (f *fakeChats) Messages(_ context.Context, acct, chat, before int64) (inbox.Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accts, f.threads = append(f.accts, acct), f.threads+1
	var th inbox.Thread
	for _, m := range f.messages[chat] {
		if before == 0 || m.ID < before {
			th.Messages = append(th.Messages, m)
			if m.From != inbox.Note {
				th.Last = m.At
			}
		}
	}
	if n := len(th.Messages); n >= 20 {
		th.Messages = th.Messages[n-20:]
		th.Earlier = th.Messages[0].ID
	}
	return th, errors.Join(f.err, f.errThread)
}

func (f *fakeChats) Message(_ context.Context, acct, chat, id int64) (inbox.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accts = append(f.accts, acct)
	for _, m := range f.messages[chat] {
		if m.ID == id && slices.ContainsFunc(f.chats, func(c inbox.Chat) bool { return c.AccountID == acct && c.ID == chat }) {
			return m, f.err
		}
	}
	return inbox.Message{}, inbox.ErrNotFound
}

func (f *fakeChats) Find(_ context.Context, acct int64, text string, words bool) (inbox.Found, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accts, f.marks = append(f.accts, acct), append(f.marks, text)
	var ids []int64
	for _, c := range f.chats {
		if c.AccountID == acct && (strings.Contains(c.Name, text) || words && f.says(c.ID, text)) {
			ids = append(ids, c.ID)
		}
	}
	return inbox.Found{IDs: ids, More: f.more, Missed: f.missed}, f.err
}

// says reports text in any message, notes too, as Chatwoot does.
func (f *fakeChats) says(chat int64, text string) bool {
	return slices.ContainsFunc(f.messages[chat], func(m inbox.Message) bool { return strings.Contains(m.Text, text) })
}

func (f *fakeChats) Inboxes(context.Context, int64) ([]inbox.Inbox, error) {
	return []inbox.Inbox{{ID: 31, Channel: inbox.Messenger}, {ID: 32, Channel: inbox.LINE}}, f.err
}

type fakeChatUsers map[int64]int64

func (f fakeChatUsers) ChatUser(_ context.Context, person int64) (int64, error) {
	return f[person], nil
}

func (f fakeChatUsers) Ours(_ context.Context, users []int64) (ours []int64, err error) {
	if _, broken := f[0]; broken {
		return nil, errors.New("database down")
	}
	for _, id := range f {
		if slices.Contains(users, id) {
			ours = append(ours, id)
		}
	}
	return ours, nil
}

// fakeFiles is a file store: address → bytes.
type fakeFiles struct {
	files  map[string]string
	body   func() io.ReadCloser // instead of the bytes
	mu     sync.Mutex
	opened []string
	err    error
	slow   string // this one does not come in time
}

func (f *fakeFiles) Stored(raw string) bool { _, ok := f.files[raw]; return ok }

func (f *fakeFiles) Open(_ context.Context, raw string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, raw)
	if f.body != nil && raw == store+"doc" {
		return f.body(), nil
	}
	if f.err != nil {
		return nil, f.err
	}
	if raw == f.slow {
		return nil, context.DeadlineExceeded
	}
	return io.NopCloser(strings.NewReader(f.files[raw])), nil
}

type fakeQuotes []inventory.Quote

func (f fakeQuotes) Quotes(_ context.Context, acct, chat int64) ([]inventory.Quote, error) {
	if acct != 3 || chat != 41 {
		return nil, nil
	}
	return f, nil
}

type fakeStages struct{}

func (fakeStages) StageOf(_ context.Context, acct, chat int64) (leads.Stage, error) {
	if acct == 3 && chat == 41 {
		return leads.StageQuoted, nil
	}
	return "", nil
}

type inboxAds struct{ AdSources }

func (inboxAds) ForChats(_ context.Context, acct int64, chats []int64, _ int) (map[int64][]referral.Referral, error) {
	if acct != 3 || !slices.Contains(chats, 41) {
		return nil, nil
	}
	return map[int64][]referral.Referral{41: {{Source: "ADS", AdID: "9", AdTitle: "แปลงใหม่ เฟส A"}}}, nil
}

const (
	pngBytes = "\x89PNG\r\n\x1a\nrest of the picture"
	store    = "https://chat.example.com/rails/active_storage/"
)

type inboxEnv struct {
	*appEnv
	src   *fakeChats
	files *fakeFiles
	logs  *bytes.Buffer
}

// newInboxEnv: business 3 has a chat that needs a person (41), one the bot has
// (42), one a colleague has (43) and one that is closed (44); business 4 has
// chat 51. The rival's customer must never show.
func newInboxEnv(t *testing.T) *inboxEnv {
	t.Helper()
	now := time.Now()
	e := &inboxEnv{appEnv: newAppEnv(t), logs: &bytes.Buffer{}}
	e.src = &fakeChats{chats: []inbox.Chat{
		{AccountID: 3, ID: 41, InboxID: 31, Channel: inbox.Messenger, Status: inbox.Open, Name: "คุณธีร์", WaitingSince: now.Add(-2 * time.Minute), LastActivity: now.Add(-2 * time.Minute), Created: now.Add(-time.Hour), LastText: "ขอนัดดูแปลง A-05", LastIncoming: true},
		{AccountID: 3, ID: 42, InboxID: 32, Channel: inbox.LINE, Status: inbox.Pending, Name: "คุณอาร์ม", LastActivity: now.Add(-3 * time.Hour), Created: now.Add(-72 * time.Hour), LastText: "ราคาเริ่มต้นเท่าไหร่", LastIncoming: true},
		{AccountID: 3, ID: 43, InboxID: 31, Channel: inbox.Messenger, Status: inbox.Open, Name: "Jane", AssigneeID: 70, Assignee: "คุณนก", LastActivity: now.Add(-20 * time.Minute), LastFile: "image"},
		{AccountID: 3, ID: 44, InboxID: 31, Channel: inbox.Messenger, Status: inbox.Resolved, Name: "Old Customer", LastActivity: now.Add(-48 * time.Hour)},
		{AccountID: 4, ID: 51, InboxID: 41, Channel: inbox.Messenger, Status: inbox.Open, Name: "Rival Customer", WaitingSince: now, LastActivity: now, LastText: "rival secret"},
	}, messages: map[int64][]inbox.Message{
		41: {
			{ID: 401, From: inbox.Customer, Who: "คุณธีร์", Text: "มีแปลงไม่เกิน 60 ตารางวาไหม", At: now.Add(-10 * time.Minute)},
			{ID: 402, From: inbox.BotSender, Text: "มีครับ\nA-05 ขนาด 52 ตร.ว.", At: now.Add(-9 * time.Minute)},
			{ID: 403, From: inbox.Customer, Who: "คุณธีร์", At: now.Add(-3 * time.Minute), Files: []inbox.File{
				{ID: 1, Kind: "image", Name: "map.png", URL: store + "map", Small: store + "map-small"},
				{ID: 2, Kind: "file", Name: "สัญญา.pdf", Size: 1_300_000, URL: store + "doc"},
				{ID: 3, Kind: "image", URL: "https://cdn.instagram.example/x.jpg"},
				{ID: 4, Kind: "location"}}},
			{ID: 404, From: inbox.Event, Event: inbox.Handoff, Reason: "customer-request", Because: "ลูกค้าขอนัดดูแปลง", At: now.Add(-2 * time.Minute)},
		},
		42: {{ID: 420, From: inbox.Customer, Who: "คุณอาร์ม", Text: "bot chat words", At: now, Files: []inbox.File{{ID: 9, Kind: "image", URL: store + "map"}}}},
	}}
	e.files = &fakeFiles{files: map[string]string{store + "map": pngBytes, store + "map-small": pngBytes + "small", store + "doc": "%PDF-1.7 <script>alert(1)</script>"}}
	e.h.Logger = slog.New(slog.NewJSONHandler(e.logs, nil))
	e.h.Inbox = &InboxPage{Chats: inbox.NewService(e.src), Files: e.files, Users: fakeChatUsers{}, Stages: fakeStages{},
		Quotes: fakeQuotes{{ItemID: 1, Code: "A-05", Group: "Phase A", PriceBaht: 1040000, Size: 52, Status: inventory.StatusAvailable,
			Collection: inventory.Collection{ID: 1, Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah}}}}
	e.h.Ads = inboxAds{}
	return e
}

func (e *inboxEnv) team(t *testing.T, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	p, _ := e.enrolled("team@example.com")
	return e.do(signed(r, e.session(t, p, true)))
}

func (e *inboxEnv) staff() *peopletest.Person {
	return e.member("staff@example.com", people.RoleStaff, 3)
}
func (e *inboxEnv) owner() *peopletest.Person {
	return e.member("owner@example.com", people.RoleOwner, 3)
}

// words is what a page says, without the marks around it.
func words(html string) string {
	return strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(html, "")), " ")
}

func wantWords(t *testing.T, rec *httptest.ResponseRecorder, texts ...string) {
	t.Helper()
	got := words(text(rec))
	for _, want := range texts {
		if !strings.Contains(got, want) {
			t.Errorf("page does not say %q", want)
		}
	}
}

// region is one part of the page that is refreshed on its own.
func region(t *testing.T, rec *httptest.ResponseRecorder, name string) string {
	t.Helper()
	part := section(t, text(rec), `data-part="`+name+`"`, "</main>")
	part, _, _ = strings.Cut(part, "data-part=")
	return part
}

var inboxURLs = []string{"/admin/inbox", "/admin/inbox/41", "/admin/inbox/41/customer", "/admin/inbox/41/files/403/1", "/admin/inbox/changed"}

func TestInbox_AnotherBusinessIsNotFound(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	for _, p := range []*peopletest.Person{e.owner(), e.staff()} {
		for _, path := range inboxURLs {
			for _, account := range []string{"?account=4", "?account=x", "?account=3&account=4"} {
				// Act
				rec := e.open(t, p, page(path+account))

				// Assert
				if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "Rival") {
					t.Errorf("%s: %s%s: %d", p.Role, path, account, rec.Code)
				}
			}
		}
	}
	if len(e.src.accts) != 0 || len(e.files.opened) != 0 {
		t.Fatalf("a refused request reached Chatwoot: %v %v", e.src.accts, e.files.opened)
	}
}

func TestInbox_AChatOfAnotherBusinessIsNotFound(t *testing.T) {
	// Arrange: 51 is business 4's; 87654 is nobody's. Both must read the same.
	e := newInboxEnv(t)
	who := map[string]func(*http.Request) *httptest.ResponseRecorder{
		"team":  func(r *http.Request) *httptest.ResponseRecorder { return e.team(t, r) },
		"owner": func(r *http.Request) *httptest.ResponseRecorder { return e.open(t, e.owner(), r) },
		"staff": func(r *http.Request) *httptest.ResponseRecorder { return e.open(t, e.staff(), r) },
	}
	for name, open := range who {
		for _, rest := range []string{"", "/customer", "/files/403/1"} {
			// Act
			theirs := open(page("/admin/inbox/51" + rest + "?account=3"))
			nobodys := open(page("/admin/inbox/87654" + rest + "?account=3"))
			broken := open(page("/admin/inbox/41x" + rest + "?account=3"))

			// Assert
			if theirs.Code != http.StatusNotFound || nobodys.Code != http.StatusNotFound || broken.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d %d %d", name, rest, theirs.Code, nobodys.Code, broken.Code)
			}
			if a, b := theirs.Body.String(), strings.ReplaceAll(nobodys.Body.String(), "87654", "51"); withoutVersion(a) != withoutVersion(b) || strings.Contains(a, "Rival Customer") {
				t.Errorf("%s %s: another business's chat reads differently from none", name, rest)
			}
		}
	}
	if slices.Contains(e.src.accts, 4) || e.src.threads != 0 || len(e.files.opened) != 0 {
		t.Fatalf("asked %v, %d threads, files %v", e.src.accts, e.src.threads, e.files.opened)
	}
}

// The version and the person looking differ between any two pages here.
var versionRE = regexp.MustCompile(`v=[0-9a-f]{16}|name="pronto-person" content="\d+"`)

func withoutVersion(s string) string { return versionRE.ReplaceAllString(s, "") }

func TestInbox_NobodyElseGetsIn(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	team, _ := e.enrolled("team@example.com")
	owner := e.owner()

	for _, path := range inboxURLs {
		// Act
		none := serve(e.app, page(path+"?account=3"))
		teamOnApp := serve(e.app, signed(page(path+"?account=3"), e.session(t, team, true)))
		clientOnAdmin := e.do(signed(page(path+"?account=3"), e.session(t, owner, true)))
		noCode := serve(e.app, signed(page(path+"?account=3"), e.session(t, owner, false)))

		// Assert
		for name, rec := range map[string]*httptest.ResponseRecorder{"nobody": none, "team on the client address": teamOnApp, "client on /admin": clientOnAdmin, "without the code": noCode} {
			if rec.Code != http.StatusSeeOther || strings.Contains(rec.Body.String(), "คุณธีร์") {
				t.Errorf("%s: %s: %d", path, name, rec.Code)
			}
		}
	}
	if len(e.src.accts) != 0 {
		t.Fatalf("Chatwoot was asked: %v", e.src.accts)
	}
}

func TestInbox_StaffSeeWhatIsWithPeople(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	staff := e.staff()

	// Act
	list := e.open(t, staff, page("/admin/inbox"))
	forced := e.open(t, staff, page("/admin/inbox?view=bot"))
	byChannel := e.open(t, staff, page("/admin/inbox?channel=line"))
	botChat := e.open(t, staff, page("/admin/inbox/42"))
	botFile := e.open(t, staff, page("/admin/inbox/42/files/420/9"))
	closed := e.open(t, staff, page("/admin/inbox/44"))
	open := e.open(t, staff, page("/admin/inbox/41"))
	search := e.open(t, staff, page("/admin/inbox?q=คุณ"))

	// Assert
	views := region(t, list, "views")
	for _, want := range []string{"Needs a person", "Mine", "Waiting for customer"} {
		if !strings.Contains(views, want) {
			t.Errorf("no view %q", want)
		}
	}
	for _, rec := range []*httptest.ResponseRecorder{list, forced, byChannel, botChat, search} {
		for _, no := range []string{"Bot is answering", "All open", "Channels", "คุณอาร์ม", "bot chat words"} {
			if strings.Contains(text(rec), no) {
				t.Errorf("staff see %q", no)
			}
		}
	}
	if botChat.Code != 404 || botFile.Code != 404 || closed.Code != 404 || open.Code != 200 || len(e.files.opened) != 0 {
		t.Fatalf("bot's %d, its file %d, closed %d, open %d, opened %v", botChat.Code, botFile.Code, closed.Code, open.Code, e.files.opened)
	}
	if !strings.Contains(region(t, search, "rows"), "คุณธีร์") {
		t.Error("search finds the open chat")
	}
}

func TestInbox_ViewsAndCounts(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	// Act
	rec := e.team(t, page("/admin/inbox?account=3"))

	// Assert: the drawing's names, order and numbers.
	want := []string{"Mine 0", "Needs a person 1", "Bot is answering 1", "Waiting for customer 1", "All open 3", "Channels", "Messenger 2", "LINE 1"}
	got := strings.Join(strings.Fields(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(region(t, rec, "views"), " ")), " ")
	at := 0
	for _, w := range want {
		i := strings.Index(got[at:], w)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in %q", w, got)
		}
		at += i + len(w)
	}
	rows := region(t, rec, "rows")
	for _, w := range []string{"คุณธีร์", "2 min", "Needs a person", "คุณอาร์ม", "3 h", "Bot", "Jane", "คุณนก", "Picture"} {
		if !strings.Contains(rows, w) {
			t.Errorf("rows lack %q", w)
		}
	}
	if strings.Contains(rows, "Old Customer") || e.src.threads != 0 {
		t.Errorf("closed chat listed, or %d chats read for a list", e.src.threads)
	}
}

func TestInbox_MineIsThePersonsOwnChatwootUser(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	nok, new := e.member("nok@example.com", people.RoleStaff, 3), e.staff()
	e.h.Inbox.Users = fakeChatUsers{nok.ID: 70}

	// Act
	hers, theirs := e.open(t, nok, page("/admin/inbox?view=mine")), e.open(t, new, page("/admin/inbox?view=mine"))
	chat := e.open(t, nok, page("/admin/inbox/43"))

	// Assert
	if !strings.Contains(region(t, hers, "rows"), "Jane") || strings.Contains(region(t, theirs, "rows"), "Jane") {
		t.Fatal("mine is not told apart by the Chatwoot user")
	}
	wantText(t, chat, 200, "You have this chat")
}

func TestInbox_ChatShowsWhoSaidWhat(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	// Act
	rec := e.open(t, e.owner(), page("/admin/inbox/41"))
	th := e.open(t, e.owner(), inThai(page("/admin/inbox/41")))
	e.longChat(21)
	long := e.open(t, e.owner(), page("/admin/inbox/43"))

	// Assert
	wantWords(t, rec, "Nobody has this chat yet", "มีแปลงไม่เกิน 60 ตารางวาไหม", "The bot passed this chat to your team:", "สัญญา.pdf")
	wantText(t, rec, 200,
		`src="/admin/inbox/41/files/403/1?account=3&size=small"`, `href="/admin/inbox/41/files/403/2?account=3"`, "1.2 MB", "only be seen in Messenger")
	wantText(t, long, 200, "Show earlier messages")
	wantText(t, th, 200, "กล่องข้อความ", "ลูกค้าขอนัดดูแปลง", "ต้องการคนตอบ")
	thread := region(t, rec, "thread")
	for _, no := range []string{"chat.example.com", "instagram.example", "<form", "<textarea", "Resolve", "Take over"} {
		if strings.Contains(thread, no) {
			t.Errorf("the chat has %q", no)
		}
	}
	if len(e.files.opened) != 0 {
		t.Error("files are read only when they are shown")
	}
}

func TestInbox_CustomerPanel(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	// Act
	owner := e.open(t, e.owner(), page("/admin/inbox/41/customer"))
	staff := e.open(t, e.staff(), page("/admin/inbox/41/customer"))
	other := e.open(t, e.owner(), page("/admin/inbox/42/customer"))

	// Assert
	wantWords(t, owner, "Facebook ad “แปลงใหม่ เฟส A”")
	wantText(t, owner, 200, "Not given yet", "Got price or link", "Plots quoted", "A-05", "52 sq. wah", "฿1,040,000", "Available")
	wantText(t, staff, 200, "Reserve a plot", "/admin/inventory?account=3&collection=1")
	if strings.Contains(text(owner), "Reserve a plot") {
		t.Error("an owner may not change a status, so there is no way to it")
	}
	panel := region(t, other, "customer")
	for _, no := range []string{"Stage", "Facebook ad", "quoted", "Budget", "Notes"} {
		if strings.Contains(panel, no) {
			t.Errorf("a field without data: %q", no)
		}
	}
}

func TestInbox_HostileText(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	const evil = `<script>alert(1)</script>"><img src=x onerror=alert(2)> javascript:alert(3) https://evil.example/`
	e.src.chats[0].Name, e.src.chats[0].LastText, e.src.chats[0].Phone = evil, evil+"\x00\n\n", evil
	e.src.chats[2].Assignee = evil
	e.src.messages[41] = []inbox.Message{
		{ID: 1, From: inbox.Customer, Who: evil, Text: evil, Files: []inbox.File{{ID: 5, Kind: evil, Name: evil, URL: store + "doc"}}},
		{ID: 2, From: inbox.Staff, Who: evil}, {ID: 3, From: inbox.Event, Event: inbox.Handoff, Because: evil}}

	for _, path := range []string{"/admin/inbox/41", "/admin/inbox/41/customer", "/admin/inbox?q=%22%3E%3Cscript%3Ealert(9)%3C/script%3E"} {
		// Act
		body := e.open(t, e.owner(), page(path)).Body.String()

		// Assert
		if n := strings.Count(body, "<script"); n != 3 {
			t.Errorf("%s: %d script tags, want our two", path, n)
		}
		if strings.Contains(body, "<img src=x") || strings.Contains(body, `href="javascript`) || strings.Contains(body, `href="https://evil`) {
			t.Errorf("%s: customer text became part of the page", path)
		}
	}
}

func TestInbox_Files(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.files.files[store+"doc"] = "<html><script>alert(1)</script></html>"
	owner := e.owner()
	get := func(path string) *httptest.ResponseRecorder { return e.open(t, owner, page(path)) }

	// Act
	picture, small, file := get("/admin/inbox/41/files/403/1"), get("/admin/inbox/41/files/403/1?size=small"), get("/admin/inbox/41/files/403/2")
	outside, place := get("/admin/inbox/41/files/403/3"), get("/admin/inbox/41/files/403/4")
	otherChat, missing := get("/admin/inbox/43/files/403/1"), get("/admin/inbox/41/files/403/77")

	// Assert
	if picture.Code != 200 || picture.Body.String() != pngBytes || picture.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(picture.Header().Get("Content-Disposition"), "inline") {
		t.Fatalf("picture: %d %v", picture.Code, picture.Header())
	}
	if small.Body.String() != pngBytes+"small" {
		t.Error("the small picture is not the small one")
	}
	if file.Code != 200 || file.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(file.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("file: %d %v", file.Code, file.Header())
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{"picture": picture, "file": file} {
		h := rec.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox; frame-ancestors 'none'" ||
			h.Get("Cache-Control") != "no-store" || h.Get("Cross-Origin-Resource-Policy") != "same-origin" {
			t.Errorf("%s: headers %v", name, h)
		}
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{"outside": outside, "place": place, "another chat": otherChat, "missing": missing} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if len(e.files.opened) != 3 {
		t.Errorf("opened %v", e.files.opened)
	}
}

func TestInbox_PicturesAreKnownByTheirBytes(t *testing.T) {
	// Arrange: every one is called a picture.
	e := newInboxEnv(t)
	for name, c := range map[string]struct{ bytes, kind string }{
		"jpeg": {"\xff\xd8\xff\xe0rest", "image/jpeg"}, "gif": {"GIF89a rest", "image/gif"}, "webp": {"RIFF\x00\x00\x00\x00WEBPVP8 ", "image/webp"},
		"svg": {`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`, "application/octet-stream"}, "html": {"<!doctype html><script>", "application/octet-stream"},
		"bmp": {"BM rest", "application/octet-stream"}, "nothing": {"", "application/octet-stream"},
	} {
		t.Run(name, func(t *testing.T) {
			e.files.files[store+"map"] = c.bytes

			// Act
			rec := e.open(t, e.owner(), page("/admin/inbox/41/files/403/1"))

			// Assert
			download := strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment")
			if rec.Header().Get("Content-Type") != c.kind || download != (c.kind == "application/octet-stream") || rec.Body.String() != c.bytes {
				t.Fatalf("%v", rec.Header())
			}
		})
	}
}

func TestInbox_FileTooBigOrGone(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	for err, want := range map[error]int{media.ErrTooBig: http.StatusRequestEntityTooLarge, errors.New("no"): http.StatusBadGateway} {
		e.files.err = err

		// Act
		rec := e.open(t, e.owner(), page("/admin/inbox/41/files/403/2"))

		// Assert
		if rec.Code != want || rec.Header().Get("Content-Disposition") != "" {
			t.Errorf("%v: %d %v", err, rec.Code, rec.Header())
		}
	}
}

func TestInbox_ChangedTellsOnlyThat(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	owner := e.owner()
	first := text(e.open(t, owner, page("/admin/inbox/41?view=all")))
	address := regexp.MustCompile(`data-changed="([^"]+)"`).FindStringSubmatch(first)
	if address == nil {
		t.Fatal("the page does not say where to ask")
	}
	ask := func() string {
		e.h.Inbox.Chats = inbox.NewService(e.src) // what was kept has run out
		rec := e.open(t, owner, page(address[1]))
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%d %v", rec.Code, rec.Header())
		}
		return strings.TrimSpace(rec.Body.String())
	}

	// Act
	same := ask()
	e.src.messages[41] = append(e.src.messages[41], inbox.Message{ID: 500, From: inbox.Customer, Text: "ยังอยู่ไหมคะ", At: time.Now()})
	message := ask()
	e.src.messages[41] = e.src.messages[41][:4]
	again := ask()
	e.src.chats[1].Status = inbox.Open
	other := ask()

	// Assert
	if same != `{"changed":false}` || message != `{"changed":true}` || again != `{"changed":false}` || other != `{"changed":true}` {
		t.Fatalf("same %s, a message %s, back %s, another chat %s", same, message, again, other)
	}
}

func TestInbox_ChatwootDown(t *testing.T) {
	// Arrange
	for name, c := range map[string]struct {
		err  error
		code int
		want string
	}{
		"down":          {errors.New("connection refused"), http.StatusServiceUnavailable, "The chats cannot be reached right now."},
		"not connected": {inbox.ErrNotConnected, http.StatusOK, "This business is not connected to the Inbox yet."},
	} {
		t.Run(name, func(t *testing.T) {
			e := newInboxEnv(t)
			e.src.err = c.err

			// Act
			rec := e.open(t, e.owner(), page("/admin/inbox/41"))
			poll := e.open(t, e.owner(), page("/admin/inbox/changed?chat=41"))
			file := e.open(t, e.owner(), page("/admin/inbox/41/files/403/1"))

			// Assert
			wantText(t, rec, c.code, c.want)
			if poll.Code != http.StatusServiceUnavailable || file.Code == 200 {
				t.Fatalf("poll %d file %d", poll.Code, file.Code)
			}
			if strings.Contains(e.logs.String(), "คุณ") || strings.Contains(e.logs.String(), "example.com") {
				t.Fatalf("personal data in the log: %s", e.logs)
			}
		})
	}
}

func TestInbox_Off(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	e.h.Inbox = nil

	// Act
	rec := e.open(t, e.owner(), page("/admin/inbox"))
	poll, file := e.open(t, e.owner(), page("/admin/inbox/changed")), e.open(t, e.owner(), page("/admin/inbox/41/files/403/1"))
	menu := e.open(t, e.owner(), page("/admin/inventory"))

	// Assert
	wantText(t, rec, 200, "This business is not connected to the Inbox yet.")
	if poll.Code != 404 || file.Code != 404 || strings.Contains(menu.Body.String(), "/admin/inbox") {
		t.Fatalf("poll %d file %d, or a menu link to nothing", poll.Code, file.Code)
	}
}

func TestInbox_Empty(t *testing.T) {
	// Arrange: only the bot's chat is left.
	e := newInboxEnv(t)
	e.src.chats = e.src.chats[1:2]

	// Act
	staff := e.open(t, e.staff(), page("/admin/inbox"))
	mine := e.open(t, e.staff(), page("/admin/inbox?view=mine"))
	none := e.open(t, e.owner(), page("/admin/inbox?q=zzz"))
	e.src.chats = nil
	e.h.Inbox.Chats = inbox.NewService(e.src)
	owner := e.open(t, e.owner(), page("/admin/inbox"))

	// Assert
	wantText(t, staff, 200, "No customer is waiting", "The bot is answering 1 chat.")
	if strings.Contains(staff.Body.String(), "See my chats") {
		t.Error("a way to chats this person does not have")
	}
	wantText(t, mine, 200, "No chat is assigned to you.")
	wantText(t, none, 200, "No chat matches “zzz”.")
	wantText(t, owner, 200, "No open chats.")
}

func TestInbox_WorksByLinksAlone(t *testing.T) {
	// Arrange: more chats than one page.
	e := newInboxEnv(t)
	for i := range 30 {
		e.src.chats = append(e.src.chats, inbox.Chat{AccountID: 3, ID: int64(100 + i), InboxID: 31, Status: inbox.Open, Name: fmt.Sprint("Customer ", i), WaitingSince: time.Now(), LastIncoming: true})
	}

	// Act
	first := e.open(t, e.owner(), page("/admin/inbox?view=needs"))
	second := e.open(t, e.owner(), page("/admin/inbox?view=needs&page=2"))
	chat := e.open(t, e.owner(), page("/admin/inbox/41?view=needs&page=1"))
	customer := e.open(t, e.owner(), page("/admin/inbox/41/customer?view=needs"))
	earlier := e.open(t, e.owner(), page("/admin/inbox/41?before=401"))

	// Assert
	wantText(t, first, 200, `href="/admin/inbox?account=3&page=2&view=needs"`, `href="/admin/inbox/41?account=3&view=needs"`)
	wantText(t, second, 200, `href="/admin/inbox?account=3&view=needs"`)
	wantText(t, chat, 200, `href="/admin/inbox/41/customer?account=3&view=needs"`, `href="/admin/inbox?account=3&view=needs"`)
	wantText(t, customer, 200, `href="/admin/inbox/41?account=3&view=needs"`)
	wantText(t, earlier, 200, "Back to the newest messages")
}

func TestInbox_MenuForEachRole(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	// Act
	team := sidebarOf(e.team(t, page("/admin/inbox?account=3")).Body.String())
	owner := sidebarOf(e.open(t, e.owner(), page("/admin/inventory")).Body.String())
	staff := sidebarOf(e.open(t, e.staff(), page("/admin/inventory")).Body.String())

	// Assert
	if link := linkHTML(team, "/admin/inbox"); !strings.Contains(link, `aria-current="page"`) || !strings.Contains(link, `class="nav-count">1`) {
		t.Errorf("team link %q", link)
	}
	order := func(s string) int {
		return strings.Index(s, "/admin/inbox") - strings.Index(s, `/admin/inventory?account`)
	}
	if linkHTML(owner, "/admin/inbox") == "" || order(owner) < 0 || linkHTML(staff, "/admin/inbox") == "" || order(staff) > 0 {
		t.Error("owners start with the inventory, staff with the chats")
	}
	if strings.Contains(owner+staff, `class="nav-count`) {
		t.Error("the drawing gives clients no number in the menu")
	}
}

func TestInbox_TeamBadAccountIsNotAnother(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	for _, path := range inboxURLs {
		// Act
		rec := e.team(t, page(path+"?account=x"))

		// Assert: the other pages fall back to a business; here that would show the wrong customers.
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	if len(e.src.accts) != 0 {
		t.Fatalf("asked %v", e.src.accts)
	}
}

func TestInbox_ManyChatsAreCountedHonestly(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)
	for i := range inbox.MaxOpen + 40 {
		e.src.chats = append(e.src.chats, inbox.Chat{AccountID: 3, ID: int64(1000 + i), InboxID: 31, Status: inbox.Open, WaitingSince: time.Now(), LastIncoming: true})
	}

	// Act
	rec := e.team(t, page("/admin/inbox?account=3&view=needs"))

	// Assert
	views := region(t, rec, "views")
	if !strings.Contains(views, "199+") && !strings.Contains(views, "200+") {
		t.Fatalf("no honest limit in %s", views)
	}
}

func TestInitial(t *testing.T) {
	for name, want := range map[string]string{"คุณธีร์": "ธ", "คุณ": "ค", "แพร": "พ", "jane": "J", "": "?", "  😀 ": "?", "123": "1", "คุณ เอก": "อ"} {
		// Act and Assert
		if got := initial(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestInbox_ChangedIsJSON(t *testing.T) {
	// Arrange
	e := newInboxEnv(t)

	// Act
	rec := e.open(t, e.owner(), page("/admin/inbox/changed?chat=nonsense"))
	ok := e.open(t, e.owner(), page("/admin/inbox/changed"))

	// Assert
	var got map[string]bool
	if rec.Code != 404 || json.Unmarshal(ok.Body.Bytes(), &got) != nil || !got["changed"] || len(got) != 1 {
		t.Fatalf("%d, %s", rec.Code, ok.Body)
	}
}

func TestInbox_EveryWordHasThai(t *testing.T) {
	// Arrange
	keys := []string{}
	for _, name := range []string{"inbox.go", "inbox_file.go", "inbox_act.go", "inbox_upload.go"} {
		for _, m := range regexp.MustCompile(`tr\(lang, "((?:[^"\\]|\\.)*)"`).FindAllStringSubmatch(readFile(t, name), -1) {
			keys = append(keys, m[1])
		}
	}
	for _, v := range viewLabels {
		keys = append(keys, v)
	}
	for _, re := range []string{`saying\([\w.]+, "((?:[^"\\]|\\.)*)"`, `refuse\([\w.]+, "((?:[^"\\]|\\.)*)"`, `return "((?:[A-Z][^"\\]|\\.)[^"]*)"`, `emptyFile = "([^"]*)"`} {
		for _, name := range []string{"inbox_act.go", "inbox_upload.go"} {
			for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(readFile(t, name), -1) {
				keys = append(keys, m[1])
			}
		}
	}
	for _, err := range []error{identity.ErrNotAllowed, identity.ErrNotConnected, identity.ErrRefused, identity.ErrUnavailable} {
		keys = append(keys, identity.Reason(err))
	}
	for _, m := range []map[string]string{fileKinds, handoffReasons, failedWhy, inboxDone} {
		for _, v := range m {
			keys = append(keys, v)
		}
	}
	keys = append(keys, "All", "Website", "Email", "Other channel")

	// Act and Assert
	for _, k := range keys {
		if thai[k] == "" {
			t.Errorf("no Thai for %q", k)
		}
	}
}

// The bot names its reasons in internal/bot; a new one needs a sentence here.
func TestInbox_EveryHandoffReasonHasWords(t *testing.T) {
	for _, m := range regexp.MustCompile(`= "ai-handoff:([a-z-]+)"`).FindAllStringSubmatch(botSources(t), -1) {
		// Act and Assert
		if handoffReasons[m[1]] == "" {
			t.Errorf("no sentence for %q", m[1])
		}
	}
}

func botSources(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob("../bot/*.go")
	if err != nil || len(files) == 0 {
		t.Fatal("no bot sources", err)
	}
	all := ""
	for _, f := range files {
		all += readFile(t, f)
	}
	return all
}

func TestCalls_GrowOnlyWhenTheCustomerWritesAgain(t *testing.T) {
	// Arrange
	at := time.Unix(1_800_000_000, 0)
	for name, c := range map[string]struct {
		chat inbox.Chat
		want int64
	}{
		"bot has it":          {inbox.Chat{Status: inbox.Pending, LastIncoming: true, LastActivity: at}, 0},
		"answered":            {inbox.Chat{Status: inbox.Open, LastActivity: at}, 0},
		"handed over":         {inbox.Chat{Status: inbox.Open, WaitingSince: at, LastActivity: at}, 1},
		"customer wrote":      {inbox.Chat{Status: inbox.Open, WaitingSince: at, LastIncoming: true, LastActivity: at}, at.Unix()},
		"customer wrote more": {inbox.Chat{Status: inbox.Open, WaitingSince: at, LastIncoming: true, LastActivity: at.Add(time.Second)}, at.Unix() + 1},
	} {
		// Act
		got := calls(c.chat)

		// Assert
		if got != c.want {
			t.Errorf("%s: calls %d, want %d", name, got, c.want)
		}
	}
}
