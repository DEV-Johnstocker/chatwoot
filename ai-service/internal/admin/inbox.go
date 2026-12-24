// The Inbox: a business's chats with its customers, read from Chatwoot. The
// team opens it at /admin and a client's own people at the client address.
//
// The desktop page has four columns (views, chats, one chat, its customer). A
// phone shows one of them, by address, so Back works: /admin/inbox is the
// list, /admin/inbox/{chat} the chat and /admin/inbox/{chat}/customer the
// customer. Everything works by links; admin.js only keeps an open page fresh.
//
// The reader's token sees several businesses. The business comes from the
// address after scopeAccount has checked it, every read names it, and a chat
// it does not have is 404 with the same page as a chat nobody has.
//
// What customers write is shown as text, never as HTML or as a link.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/leads"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratelimit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

const (
	inboxPath     = "/admin/inbox"
	inboxTemplate = "inbox.html"
	// inboxTimeout bounds one page: Chatwoot and our own database together.
	inboxTimeout = 10 * time.Second
	maxPreview   = 140 // letters of a message in the list
	maxReason    = 200
	maxQuoted    = 20
	// maxSearches is how often one person may search in a minute.
	maxSearches = 30
	// maxViews is how many pages, questions and files one person may ask for in
	// a minute. An open tab asks 12 times, and up to 12 more when it is redrawn.
	maxViews = 240
	// maxThreadPages is how many pages of a chat are read to fill one.
	maxThreadPages = 3
	// refreshHeader marks what admin.js asks by itself, with nobody there.
	refreshHeader = "X-Pronto-Refresh"
)

// inboxCSP is partsCSP for a page that may ask its own server for news.
const inboxCSP = partsCSP + "; connect-src 'self'"

// InboxPage is what the Inbox needs. Only Chats must be set.
type InboxPage struct {
	Chats *inbox.Service
	// Files opens what customers and staff sent (media.Fetcher).
	Files interface {
		Stored(raw string) bool
		Open(ctx context.Context, raw string) (io.ReadCloser, error)
	}
	// Users finds a person's own Chatwoot user, 0 for none (inbox.Postgres).
	Users interface {
		ChatUser(ctx context.Context, person int64) (int64, error)
		// Ours are those of the Chatwoot users that are a person of Pronto.
		Ours(ctx context.Context, users []int64) ([]int64, error)
	}
	// Stages and Quotes fill the customer column.
	Stages interface {
		StageOf(ctx context.Context, acct, chat int64) (leads.Stage, error)
	}
	Quotes interface {
		Quotes(ctx context.Context, acct, chat int64) ([]inventory.Quote, error)
	}

	// Desk does what people do with chats. Nil: the Inbox is read only.
	Desk *desk.Desk

	// Turns shares Chatwoot's threads; nil for no limit.
	Turns *turns.Pool

	files   slots // on disk, on their way to people
	held    slots // in memory, the same
	uploads slots // on disk, on their way to Chatwoot
	sending slots // messages
	refused slots // messages that are refused, while their text is read
	// By person.
	views, searches, acts ratelimit.Limiter
}

// inboxRoutes registers the pages through each address's own checks.
func (h *Handler) inboxRoutes(handle func(pattern string, f http.HandlerFunc)) {
	page, plain := h.notTooOften(h.tooManyPages), h.notTooOften(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "too many requests; try again in a minute", http.StatusTooManyRequests)
	})
	handle("GET /admin/inbox", page(h.showInbox))
	handle("GET /admin/inbox/changed", plain(h.inboxChanged))
	handle("GET /admin/inbox/{chat}", page(h.showInbox))
	handle("GET /admin/inbox/{chat}/customer", page(h.showInbox))
	handle("GET /admin/inbox/{chat}/files/{message}/{file}", plain(h.inboxFile))
}

// notTooOften answers with over, before anything is asked of Chatwoot, when a
// person has asked for very much. The actions have a limit of their own.
func (h *Handler) notTooOften(over http.HandlerFunc) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if h.Inbox != nil && !h.Inbox.views.Allow(asker(r), maxViews) {
				w.Header().Set("Retry-After", "60")
				over(w, r)
				return
			}
			next(w, r)
		}
	}
}

func (h *Handler) tooManyPages(w http.ResponseWriter, r *http.Request) {
	data := inboxData{AccountID: currentAccount(r), Page: "list", RetryURL: r.URL.RequestURI(),
		Problem: tr(langOf(r), "You opened very many pages in a short while. Wait a minute and try again.")}
	h.renderPage(w, r, http.StatusTooManyRequests, inboxTemplate, data)
}

// asking says for whom Chatwoot is asked, so that turns are shared fairly.
func (h *Handler) asking(ctx context.Context, r *http.Request, a inboxAsk) context.Context {
	p, _ := personOf(r)
	return turns.WithPerson(turns.InBusiness(ctx, a.acct), p.ID)
}

// seesAllNotes is true for the team, and for the sign-in without a person.
func seesAllNotes(r *http.Request) bool {
	person, named := personOf(r)
	return !named || person.Role == people.RoleTeam
}

// thread is the newest messages of the chat, or those before one, as the person
// may see them. Where notes are left out, earlier messages take their place: a
// page that got shorter, or lost its first message, would tell of a new note.
func (h *Handler) thread(ctx context.Context, r *http.Request, a inboxAsk) (inbox.Thread, error) {
	if seesAllNotes(r) {
		return h.Inbox.Chats.Thread(ctx, a.acct, a.chat, a.before)
	}
	out := inbox.Thread{Earlier: a.before}
	var read []inbox.Message // together, because an answer can be a page after its note
	for range maxThreadPages {
		th, err := h.Inbox.Chats.Thread(ctx, a.acct, a.chat, out.Earlier)
		if err != nil {
			return inbox.Thread{}, err
		}
		read = append(slices.Clone(th.Messages), read...)
		out.Messages = h.shownTo(ctx, r, a, read)
		if out.Earlier = th.Earlier; out.Earlier == 0 || len(out.Messages) >= inbox.ThreadSize {
			break
		}
	}
	if n := len(out.Messages); n >= inbox.ThreadSize {
		out.Messages = out.Messages[n-inbox.ThreadSize:]
		out.Earlier = out.Messages[0].ID
	}
	return out, nil
}

// shownTo leaves out the notes that are not for the person looking. The team
// sees all. A client's people see those that a person of Pronto wrote, who knew
// that they would: a note written directly in Chatwoot was never meant for them.
// The bot's answer to a note is for whoever sees that note.
func (h *Handler) shownTo(ctx context.Context, r *http.Request, a inboxAsk, all []inbox.Message) []inbox.Message {
	if seesAllNotes(r) {
		return all
	}
	writer, notes := map[int64]int64{}, false // of each note
	var by, ours []int64
	for _, m := range all {
		notes = notes || m.From == inbox.Note
		if m.From == inbox.Note && m.Answers == 0 {
			writer[m.ID], by = m.By, append(by, m.By)
		}
	}
	if !notes {
		return all
	}
	if h.Inbox.Users != nil {
		var err error
		if ours, err = h.Inbox.Users.Ours(ctx, by); err != nil {
			h.Logger.Error("inbox: notes left out, their writers were not read", "account_id", a.acct, "conversation_id", a.chat, "error", err)
			ours = nil
		}
	}
	shown := make([]inbox.Message, 0, len(all)) // all is shared with others who look
	for _, m := range all {
		by, known := writer[cmp.Or(m.Answers, m.ID)]
		if m.From != inbox.Note || known && slices.Contains(ours, by) {
			shown = append(shown, m)
		}
	}
	return shown
}

// inboxAsk is what one address asks for, already allowed for the person.
type inboxAsk struct {
	acct     int64
	chat     int64 // 0 for the list alone
	customer bool  // the customer page of a phone
	before   int64 // the chat's messages before this one
	filter   inbox.Filter
	limited  bool // client staff
	// held: admin.js asks, so nothing is searched and the found chats that are
	// on the page stay there.
	held bool
}

// readAsk reads the address. An id or business that is not a plain number is
// refused: falling back to another one would show the wrong customers.
func (h *Handler) readAsk(r *http.Request) (inboxAsk, bool) {
	q := r.URL.Query()
	if raw := q.Get("account"); raw != "" {
		if _, ok := formAccount(raw); !ok {
			return inboxAsk{}, false
		}
	}
	a := inboxAsk{acct: currentAccount(r), customer: strings.HasSuffix(r.URL.Path, "/customer")}
	raw := r.PathValue("chat")
	if raw == "" {
		raw = q.Get("chat") // the "changed" question
		a.customer = q.Get("customer") == "1"
	}
	if raw != "" {
		var ok bool
		if a.chat, ok = formAccount(raw); !ok {
			return inboxAsk{}, false
		}
	}
	if n, ok := formAccount(q.Get("before")); ok && a.chat != 0 {
		a.before = n
	}
	// Only the owner, the team and the sign-in without a person see all. A role
	// that is added later sees less until somebody decides otherwise.
	person, named := personOf(r)
	a.limited = named && person.Role != people.RoleOwner && person.Role != people.RoleTeam
	a.filter = inbox.Filter{View: inbox.View(q.Get("view")), Search: inbox.CleanSearch(q.Get("q")), Limited: a.limited, NamesOnly: !seesAllNotes(r)}
	a.filter.Page, _ = strconv.Atoi(q.Get("page"))
	a.filter.Page = max(a.filter.Page, 1)
	if !slices.Contains(viewsFor(a.limited), a.filter.View) {
		a.filter.View = inbox.All
		if a.limited {
			a.filter.View = inbox.Needs
		}
	}
	if ch := inbox.Channel(q.Get("channel")); !a.limited && channelNamed(ch) {
		a.filter.Channel, a.filter.View = ch, inbox.All
	}
	a.held = a.filter.Search != "" && refreshes(r)
	return a, a.acct > 0
}

// refreshes reports a request that admin.js makes by itself on an open Inbox.
// It is no use of the session. Only the Inbox has such requests: a header that
// kept any page from counting would hide what somebody does. A forged one only
// shortens the forger's own session. A picture of a new message cannot carry
// it and counts; admin.js stops asking after two hours, which bounds that.
func refreshes(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path+"/", inboxPath+"/") {
		return false
	}
	return r.URL.Path == inboxPath+"/changed" || r.Header.Get(refreshHeader) != ""
}

// viewsFor lists a person's views in the drawing's order. Client staff answer
// the chats that are with people; what the bot does is for the owner and team.
func viewsFor(limited bool) []inbox.View {
	if limited {
		return []inbox.View{inbox.Needs, inbox.Mine, inbox.Waiting}
	}
	return []inbox.View{inbox.Mine, inbox.Needs, inbox.Bot, inbox.Waiting, inbox.All}
}

// link is the address of a page that keeps the list as it is.
func (a inboxAsk) link(path string, more ...string) string {
	q := url.Values{"account": {strconv.FormatInt(a.acct, 10)}}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	switch {
	case a.filter.Channel != "":
		set("channel", string(a.filter.Channel))
	case a.filter.View != "":
		set("view", string(a.filter.View))
	}
	set("q", a.filter.Search)
	if a.filter.Page > 1 {
		set("page", strconv.Itoa(a.filter.Page))
	}
	for i := 0; i+1 < len(more); i += 2 {
		set(more[i], more[i+1])
	}
	return path + "?" + q.Encode()
}

func (a inboxAsk) chatPath(id int64) string { return inboxPath + "/" + strconv.FormatInt(id, 10) }

// inboxRead is all the page shows of Chatwoot.
type inboxRead struct {
	Me      int64
	Counts  inbox.Counts
	List    inbox.List
	Chat    *inbox.Chat
	Missing bool // the chat asked for is not one this person may open
	Thread  inbox.Thread
	// Why the list or the chat is not there. Part of the version, so that an
	// open page is drawn again when it is back.
	ListOff, ChatOff bool

	errCounts, errList, errChat error
}

// version names what is shown: two reads with the same version need no new page.
// The chats a search found are not in it: they are not looked for again.
func (d inboxRead) version(a inboxAsk, day string) string {
	if a.filter.Search != "" {
		d.List, d.ListOff = inbox.List{}, false
	}
	b, err := json.Marshal(d)
	if err != nil { // no field can fail; a page that always refreshes is safe
		return ""
	}
	sum := sha256.Sum256(append(b, day...))
	return hex.EncodeToString(sum[:8])
}

// openChat is the chat if this person may see it, else inbox.ErrNotFound.
func (h *Handler) openChat(ctx context.Context, a inboxAsk, me int64) (inbox.Chat, error) {
	c, err := h.Inbox.Chats.Chat(ctx, a.acct, a.chat)
	if err == nil && a.limited && !c.MaySee(me) {
		return inbox.Chat{}, inbox.ErrNotFound
	}
	return c, err
}

// readInbox reads the counts, the list and the chat side by side. The messages
// are read only once the chat is known to be the business's. What fails is
// missing alone; the errors say what.
func (h *Handler) readInbox(ctx context.Context, r *http.Request, a inboxAsk) inboxRead {
	ctx = h.asking(ctx, r, a)
	d := inboxRead{Me: h.chatUser(ctx, r)}
	a.filter.Me = d.Me
	var wg sync.WaitGroup
	wg.Go(func() { d.Counts, d.errCounts = h.Inbox.Chats.Counts(ctx, a.acct, d.Me) })
	if !a.held {
		wg.Go(func() { d.List, d.errList = h.Inbox.Chats.List(ctx, a.acct, a.filter) })
	}
	if a.chat != 0 {
		var c inbox.Chat
		var th inbox.Thread
		if c, d.errChat = h.openChat(ctx, a, d.Me); d.errChat == nil {
			th, d.errChat = h.thread(ctx, r, a)
		}
		switch {
		case d.errChat == nil:
			d.Chat, d.Thread = &c, th
		case errors.Is(d.errChat, inbox.ErrNotFound):
			d.Missing, d.errChat = true, nil
		}
	}
	wg.Wait()
	d.ListOff, d.ChatOff = d.errList != nil, d.errChat != nil
	return d
}

// notConnected reports that Chatwoot does not let the reader into the business.
func (d inboxRead) notConnected() bool {
	return errors.Is(errors.Join(d.errCounts, d.errList), inbox.ErrNotConnected)
}

// nothing is why there is no page to show: neither a list nor a chat.
func (d inboxRead) nothing(a inboxAsk) error {
	if a.chat != 0 && d.errChat == nil && !d.Missing {
		return nil
	}
	return d.errList
}

// passing is a failure that may be over at the next question. An open page
// keeps what it shows and asks again; an answer that is too long stays so.
func (d inboxRead) passing() bool {
	for _, err := range []error{d.errCounts, d.errList, d.errChat} {
		if err != nil && !errors.Is(err, inbox.ErrTooLong) {
			return true
		}
	}
	return false
}

// logFailures logs each failure once: one outage often fails all three.
func (h *Handler) logFailures(a inboxAsk, d inboxRead) {
	seen := map[string]bool{}
	for _, err := range []error{d.errList, d.errChat, d.errCounts} {
		if err != nil && !seen[err.Error()] {
			seen[err.Error()] = true
			h.inboxFailed(a, err)
		}
	}
	if err := d.List.Missed; err != nil {
		h.Logger.Warn("inbox: messages not searched", "account_id", a.acct, "error", err)
	}
}

// chatUser is the Chatwoot user of the person looking, 0 when they have none.
// Without it only "Mine" is empty, so a failure is logged and the page shows.
func (h *Handler) chatUser(ctx context.Context, r *http.Request) int64 {
	p, ok := personOf(r)
	if !ok || h.Inbox.Users == nil {
		return 0
	}
	id, err := h.Inbox.Users.ChatUser(ctx, p.ID)
	if err != nil {
		h.Logger.Error("inbox: chatwoot user not read", "user_id", p.ID, "error", err)
	}
	return id
}

func (h *Handler) today() string { return time.Now().In(h.loc()).Format(time.DateOnly) }

// showInbox serves the list, a chat and a chat's customer.
func (h *Handler) showInbox(w http.ResponseWriter, r *http.Request) {
	h.showInboxSaying(w, r, inboxSay{})
}

// showInboxSaying is the page after an action that was not done, also at that
// action's own address. It asks Chatwoot as much as any page, so it counts as one.
func (h *Handler) showInboxSaying(w http.ResponseWriter, r *http.Request, say inboxSay) {
	lang := langOf(r)
	a, ok := h.readAsk(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data := inboxData{AccountID: a.acct, Page: "list", ListURL: a.link(inboxPath), Said: cmp.Or(say.Error, say.NameError), Kept: say.Text}
	data.fill(lang, r)
	switch {
	case a.customer:
		data.Page = "customer"
	case a.chat != 0:
		data.Page = "chat"
	}
	if say.Status != 0 {
		data.Self = a.link(a.chatPath(a.chat))
	}
	if h.Inbox == nil {
		data.Problem = tr(lang, "This business is not connected to the Inbox yet. Ask the Pronto team.")
		h.renderPage(w, r, http.StatusOK, inboxTemplate, data)
		return
	}
	if say.Status != 0 && !h.Inbox.views.Allow(asker(r), maxViews) { // others were counted before they came here
		w.Header().Set("Retry-After", "60")
		data.RetryURL = data.Self
		data.Problem = tr(lang, "You opened very many pages in a short while. Wait a minute and try again.")
		h.renderPage(w, r, http.StatusTooManyRequests, inboxTemplate, data)
		return
	}
	tooMany := false
	if a.filter.Search != "" && !a.held {
		if tooMany = !h.Inbox.searches.Allow(asker(r), maxSearches); tooMany {
			a.held = true
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), inboxTimeout)
	defer cancel()
	read := h.readInbox(ctx, r, a)
	h.logFailures(a, read)
	data.ChangedURL = a.changedURL(read.version(a, h.today()))
	data.RetryURL = cmp.Or(data.Self, r.URL.RequestURI())
	status := http.StatusOK
	switch {
	case read.notConnected():
		data.Problem, data.RetryURL = tr(lang, "This business is not connected to the Inbox yet. Ask the Pronto team."), ""
	case read.nothing(a) != nil:
		status = http.StatusServiceUnavailable
		data.Problem = tr(lang, "The chats cannot be reached right now. Try again in a moment.")
	default:
		h.fillInbox(ctx, r, lang, a, read, &data)
		if read.Missing {
			status = http.StatusNotFound
		} else {
			status = cmp.Or(say.Status, status)
		}
		if read.Chat != nil {
			data.Chat.Write = h.writeView(r, lang, a, read, say)
			data.Chat.Write.Done = data.Done
			data.Said, data.Kept = "", ""
		}
		if tooMany {
			status, data.Held = http.StatusTooManyRequests, false
			data.ListProblem = tr(lang, "You searched many times in a short while. Wait a minute and try again.")
		}
	}
	h.renderPage(w, r, status, inboxTemplate, data)
}

// inboxFailed logs an outage with ids only. Chatwoot not taking the reader's
// token needs somebody to act: no business has an Inbox until then.
func (h *Handler) inboxFailed(a inboxAsk, err error) {
	if errors.Is(err, context.Canceled) { // the visitor left
		return
	}
	level := slog.LevelWarn
	if errors.Is(err, inbox.ErrReaderRefused) {
		level = slog.LevelError
	}
	h.Logger.Log(context.Background(), level, "inbox: chatwoot not read", "account_id", a.acct, "conversation_id", a.chat, "error", err)
}

// changedURL is where admin.js asks whether the page is still what it was.
func (a inboxAsk) changedURL(version string) string {
	id, customer, before := "", "", ""
	if a.chat != 0 {
		id = strconv.FormatInt(a.chat, 10)
	}
	if a.customer {
		customer = "1"
	}
	if a.before != 0 {
		before = strconv.FormatInt(a.before, 10)
	}
	return a.link(inboxPath+"/changed", "chat", id, "customer", customer, "before", before, "v", version)
}

// inboxChanged answers one word: whether the page named by v is out of date.
func (h *Handler) inboxChanged(w http.ResponseWriter, r *http.Request) {
	a, ok := h.readAsk(r)
	if !ok || h.Inbox == nil {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), inboxTimeout)
	defer cancel()
	read := h.readInbox(ctx, r, a)
	h.logFailures(a, read)
	if read.passing() {
		http.Error(w, "not now", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	changed := read.version(a, h.today()) != r.URL.Query().Get("v")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

type inboxData struct {
	AccountID  int64
	Page       string // "list", "chat" or "customer": what a phone shows
	ListURL    string
	ChangedURL string
	Problem    string // the whole page is this message
	RetryURL   string
	Self       string // the address to come back to, when this one was an action's
	Done       string // what the last action did
	Said       string // how an action went, when there is no chat to say it in
	Kept       string // the text of it

	Views, Channels, Chips []inboxView
	Search                 string
	Keep                   []inboxField // the search form's hidden fields
	ClearURL               string
	Rows                   []inboxRow
	ListEmpty              string
	Limit                  string // "Only the 200 … are sorted here."
	Partial                string // the messages could not be searched
	NamesOnly              bool   // a search does not look in messages
	ListProblem            string // instead of the list
	ChatProblem            string // instead of the chat
	Held                   bool   // the found chats on the open page stay as they are
	PrevURL, NextURL       string
	AllQuiet               *quietView // nobody waits: it takes the place of the list and the chat
	Missing                bool
	Chat                   *inboxChatView
	Customer               *inboxCustomer
}

// fill says what the address says about the last action.
func (d *inboxData) fill(lang string, r *http.Request) {
	if text, ok := inboxDone[r.URL.Query().Get("done")]; ok {
		d.Done = tr(lang, text)
	}
}

type inboxField struct{ Name, Value string }

type inboxView struct {
	Label, Count, URL string
	Current           bool
}

type inboxRow struct {
	Key                          int64
	Calls                        int64 // see calls
	URL                          string
	Current                      bool
	Initial, Name, Text          string
	When, WhenFull               string
	Channel, ChannelName, Letter string
	Tag, TagKind                 string // TagKind: needs, bot, who
}

type quietView struct{ Text, MineURL string }

type inboxChatView struct {
	Initial, Name, Holder string
	BackURL, CustomerURL  string
	Lines                 []inboxLine
	EarlierURL, NewestURL string
	Write                 *inboxWrite
}

// inboxLine is a day, an event or a message.
type inboxLine struct {
	Key                      string
	Kind                     string // day, event, customer, bot, staff, note
	Text, Because, Who, When string
	Private                  bool   // a note: only the team sees it
	Cut                      bool   // only the beginning of the text
	Quiet                    string // said instead of the text: deleted, cannot be shown
	Failed                   bool
	FailedWhy                string
	Files                    []inboxFileView
}

type inboxFileView struct{ URL, SmallURL, Name, Size, Note, Alt string }

type inboxCustomer struct {
	Initial, Name, Since string
	BackURL              string
	Phone, From, Stage   string
	QuotedTitle          string
	Quotes               []inboxQuote
	ReserveURL, Reserve  string
}

type inboxQuote struct{ Code, Facts, Status, StatusLabel string }

type channelLook struct{ name, letter string }

var channelLooks = map[inbox.Channel]channelLook{
	inbox.Messenger: {"Messenger", "M"}, inbox.Instagram: {"Instagram", "I"}, inbox.LINE: {"LINE", "L"}, inbox.TikTok: {"TikTok", "T"},
	inbox.WhatsApp: {"WhatsApp", "A"}, inbox.Website: {"Website", "W"}, inbox.Email: {"Email", "E"}, inbox.Other: {"Other channel", "O"},
}

func channelNamed(ch inbox.Channel) bool { _, ok := channelLooks[ch]; return ok }

var viewLabels = map[inbox.View]string{inbox.Mine: "Mine", inbox.Needs: "Needs a person", inbox.Bot: "Bot is answering",
	inbox.Waiting: "Waiting for customer", inbox.All: "All open"}

// fillInbox turns what was read into what is shown.
func (h *Handler) fillInbox(ctx context.Context, r *http.Request, lang string, a inboxAsk, d inboxRead, data *inboxData) {
	h.fillViews(lang, a, d, data)
	h.fillList(lang, a, d, data)
	data.Missing = d.Missing
	if d.ChatOff {
		data.ChatProblem = tr(lang, "This chat cannot be shown right now. Try again in a moment.")
	}
	if d.Chat == nil {
		if a.filter.View == inbox.Needs && d.List.Total == 0 && a.filter.Search == "" && !d.Missing && !d.ListOff && !d.ChatOff {
			data.AllQuiet = quiet(lang, a, d.Counts)
		}
		return
	}
	data.Chat = h.chatView(lang, a, d)
	data.Customer = h.customerView(ctx, r, lang, a, *d.Chat)
}

// quiet says that nobody waits and what else there is.
func quiet(lang string, a inboxAsk, n inbox.Counts) *quietView {
	v := &quietView{Text: tr(lang, "When a customer needs a person, the chat appears here.")}
	switch {
	case n.Bot == 1:
		v.Text = tr(lang, "The bot is answering 1 chat.") + " " + v.Text
	case n.Bot != inbox.NoCount:
		v.Text = tr(lang, "The bot is answering %d chats.", n.Bot) + " " + v.Text
	}
	if n.Mine > 0 {
		v.MineURL = inboxAsk{acct: a.acct, filter: inbox.Filter{View: inbox.Mine}}.link(inboxPath)
	}
	return v
}

func (h *Handler) fillViews(lang string, a inboxAsk, d inboxRead, data *inboxData) {
	plain := inboxAsk{acct: a.acct}
	counts := map[inbox.View]string{inbox.Mine: countText(d.Counts.Mine, false), inbox.Needs: countText(d.Counts.Needs, d.Counts.More),
		inbox.Bot: countText(d.Counts.Bot, false), inbox.Waiting: countText(d.Counts.Waiting, d.Counts.More), inbox.All: countText(d.Counts.All, false)}
	view := func(v inbox.View, label string) inboxView {
		plain.filter = inbox.Filter{View: v}
		return inboxView{Label: tr(lang, label), Count: counts[v], URL: plain.link(inboxPath), Current: a.filter.View == v && a.filter.Channel == ""}
	}
	views := viewsFor(a.limited)
	for _, v := range views {
		data.Views = append(data.Views, view(v, viewLabels[v]))
	}
	if !a.limited {
		for _, c := range d.Counts.Channels {
			plain.filter = inbox.Filter{Channel: c.Channel}
			data.Channels = append(data.Channels, inboxView{Label: tr(lang, channelLooks[c.Channel].name), Count: countText(c.N, false), URL: plain.link(inboxPath), Current: a.filter.Channel == c.Channel})
		}
	}
	// A phone has them in one row, the widest view first and in short words.
	for _, v := range []inbox.View{inbox.All, inbox.Needs, inbox.Mine, inbox.Bot, inbox.Waiting} {
		if label := viewLabels[v]; slices.Contains(views, v) {
			switch v {
			case inbox.All:
				label = "All"
			case inbox.Bot:
				label = "Bot"
			}
			data.Chips = append(data.Chips, view(v, label))
		}
	}
	data.Chips = append(data.Chips, data.Channels...)
}

// countText writes a count, with a plus when there may be more, and nothing
// when it is not known.
func countText(n int, more bool) string {
	switch {
	case n == inbox.NoCount:
		return ""
	case more:
		return strconv.Itoa(n) + "+"
	}
	return strconv.Itoa(n)
}

func (h *Handler) fillList(lang string, a inboxAsk, d inboxRead, data *inboxData) {
	now := time.Now()
	data.Search, data.NamesOnly = a.filter.Search, a.filter.NamesOnly
	none := a
	none.filter.Search, none.filter.Page = "", 1
	data.ClearURL = none.link(inboxPath)
	data.Keep = []inboxField{{"account", strconv.FormatInt(a.acct, 10)}}
	if a.filter.Channel != "" {
		data.Keep = append(data.Keep, inboxField{"channel", string(a.filter.Channel)})
	} else {
		data.Keep = append(data.Keep, inboxField{"view", string(a.filter.View)})
	}
	if d.ListOff {
		data.ListProblem = tr(lang, "The chats cannot be reached right now. Try again in a moment.")
		return
	}
	if data.Held = a.held; a.held {
		return
	}
	for _, c := range d.List.Chats {
		at := c.LastActivity
		if a.filter.View == inbox.Needs && !c.WaitingSince.IsZero() {
			at = c.WaitingSince // this view is sorted by it
		}
		look := channelLooks[c.Channel]
		row := inboxRow{Key: c.ID, URL: a.link(a.chatPath(c.ID)), Current: c.ID == a.chat, Name: customerName(lang, c.Name), Initial: initial(c.Name),
			Text: lastSaid(lang, c), When: h.agoIn(lang, at, now), Channel: string(c.Channel), ChannelName: tr(lang, look.name), Letter: look.letter}
		if !at.IsZero() {
			row.WhenFull = h.whenIn(lang, at)
		}
		row.Tag, row.TagKind = chatTag(lang, c)
		row.Calls = calls(c)
		data.Rows = append(data.Rows, row)
	}
	step := func(page int) string {
		b := a
		b.filter.Page = page
		return b.link(inboxPath)
	}
	if d.List.Page > 1 {
		data.PrevURL = step(d.List.Page - 1)
	}
	if d.List.Next {
		data.NextURL = step(d.List.Page + 1)
	}
	if d.List.Missed != nil {
		data.Partial = tr(lang, "The messages could not be searched, so chats may be missing here.")
	}
	switch {
	case a.filter.Search != "" && d.List.More:
		data.Limit = tr(lang, "There may be more. Add a word to find others.")
	case d.List.More && !d.List.Next:
		data.Limit = tr(lang, "There are more open chats than the %d sorted here. Search finds the others.", inbox.MaxOpen)
	}
	if len(data.Rows) == 0 {
		data.ListEmpty = emptyList(lang, a)
	}
}

func emptyList(lang string, a inboxAsk) string {
	switch {
	case a.filter.Search != "":
		return tr(lang, "No chat matches “%s”.", a.filter.Search)
	case a.filter.Page > 1:
		return tr(lang, "No more chats.")
	case a.filter.View == inbox.Mine:
		return tr(lang, "No chat is assigned to you.")
	case a.filter.View == inbox.Bot:
		return tr(lang, "The bot is not answering any chat.")
	case a.filter.View == inbox.Waiting:
		return tr(lang, "You are not waiting for any customer.")
	case a.filter.View == inbox.Needs:
		return tr(lang, "No customer is waiting")
	}
	return tr(lang, "No open chats.")
}

// calls grows each time the customer writes while a person is needed, so the
// page can mark the chat again; 0 when nobody is needed. After the bot's own
// words, as it hands over, it is 1.
func calls(c inbox.Chat) int64 {
	switch {
	case !c.NeedsPerson():
		return 0
	case c.LastIncoming:
		return c.LastActivity.Unix()
	}
	return 1
}

// chatTag says who has to act next.
func chatTag(lang string, c inbox.Chat) (label, kind string) {
	switch {
	case c.NeedsPerson():
		return tr(lang, "Needs a person"), "needs"
	case c.Status == inbox.Pending:
		return tr(lang, "Bot"), "bot"
	case c.Status == inbox.Resolved:
		return tr(lang, "Closed"), "who"
	case c.Status == inbox.Snoozed:
		return tr(lang, "On hold"), "who"
	case c.AssigneeID != 0:
		return staffName(lang, c.Assignee), "who"
	}
	return tr(lang, "Waiting for customer"), "who"
}

// holder says who has the chat.
func holder(lang string, c inbox.Chat, me int64) string {
	switch {
	case c.Status == inbox.Pending:
		return tr(lang, "The bot is answering")
	case c.Status == inbox.Resolved:
		return tr(lang, "This chat is closed")
	case c.Status == inbox.Snoozed:
		return tr(lang, "This chat is on hold")
	case me != 0 && c.AssigneeID == me:
		return tr(lang, "You have this chat · the bot is quiet")
	case c.AssigneeID != 0:
		return tr(lang, "%s has this chat · the bot is quiet", staffName(lang, c.Assignee))
	}
	return tr(lang, "Nobody has this chat yet · the bot is quiet")
}

func customerName(lang, name string) string {
	if strings.TrimSpace(name) == "" {
		return tr(lang, "Customer")
	}
	return name
}

// staffName is a colleague's name. Somebody who never gave one is known to
// Chatwoot by an email address, which is not for others to read.
func staffName(lang, name string) string {
	if strings.TrimSpace(name) == "" || strings.Contains(name, "@") {
		return tr(lang, "Your team")
	}
	return name
}

// initial is the letter in the round picture: the first one that is spoken, so
// neither the "คุณ" in front nor a vowel written before its consonant.
func initial(name string) string {
	name = strings.TrimSpace(name)
	if rest := strings.TrimSpace(strings.TrimPrefix(name, "คุณ")); rest != "" {
		name = rest
	}
	for _, r := range name {
		if (unicode.IsLetter(r) || unicode.IsDigit(r)) && !strings.ContainsRune("เแโใไ", r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

// oneLine is text for a single line of at most n letters.
func oneLine(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return text
}

var fileKinds = map[string]string{"image": "Picture", "audio": "Voice note", "video": "Video", "file": "File", "location": "Shared location"}

func fileKind(lang, kind string) string {
	if name, ok := fileKinds[kind]; ok {
		return tr(lang, name)
	}
	return tr(lang, "Attachment")
}

// lastSaid is the last thing said, or what it was when it had no words.
func lastSaid(lang string, c inbox.Chat) string {
	switch text := oneLine(c.LastText, maxPreview); {
	case text != "":
		return text
	case c.LastFile != "":
		return fileKind(lang, c.LastFile)
	}
	return ""
}

// agoIn is how long ago t was, short enough for a list.
func (h *Handler) agoIn(lang string, t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case t.IsZero():
		return ""
	case d < time.Minute:
		return tr(lang, "now")
	case d < time.Hour:
		return tr(lang, "%d min", int(d/time.Minute))
	case d < 24*time.Hour:
		return tr(lang, "%d h", int(d/time.Hour))
	}
	return h.dayMonthIn(lang, t)
}

// dayName is a day as people say it: today, yesterday, or its date.
func (h *Handler) dayName(lang string, t time.Time) string {
	now := time.Now().In(h.loc())
	switch t.In(h.loc()).Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		return tr(lang, "Today")
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return tr(lang, "Yesterday")
	}
	return h.dayIn(lang, t)
}

// handoffReasons say why the bot passed a chat on (bot.Reason…), for a note
// without a sentence of its own.
var handoffReasons = map[string]string{
	"customer-request": "the customer asked for a person",
	"llm-error":        "the bot could not answer just then",
	"attachment":       "the customer sent a file the bot cannot open",
	"ai-request":       "the question needs a person",
	"staff-replied":    "your team answered the customer",
	"number-held":      "the answer had a number the bot could not check",
	"send-failed":      "the answer could not be sent",
	"bot-off":          "the bot is off at this hour",
	"reply-limit":      "the customer sent very many messages",
}

func eventText(lang string, m inbox.Message) (text, because string) {
	switch m.Event {
	case inbox.Handoff:
		if because = oneLine(m.Because, maxReason); because == "" {
			if reason, ok := handoffReasons[m.Reason]; ok {
				because = tr(lang, reason)
			}
		}
		if because == "" {
			return tr(lang, "The bot passed this chat to your team"), ""
		}
		return tr(lang, "The bot passed this chat to your team:"), because
	case inbox.Opened:
		return tr(lang, "From here your team has the chat"), ""
	case inbox.ToBot:
		return tr(lang, "The chat was given to the bot"), ""
	case inbox.Closed:
		return tr(lang, "The chat was closed"), ""
	case inbox.Paused:
		return tr(lang, "The chat was put on hold"), ""
	}
	return "", ""
}

func (h *Handler) chatView(lang string, a inboxAsk, d inboxRead) *inboxChatView {
	c := *d.Chat
	v := &inboxChatView{Name: customerName(lang, c.Name), Initial: initial(c.Name), Holder: holder(lang, c, d.Me),
		BackURL: a.link(inboxPath), CustomerURL: a.link(a.chatPath(c.ID) + "/customer")}
	if d.Thread.Earlier != 0 {
		v.EarlierURL = a.link(a.chatPath(c.ID), "before", strconv.FormatInt(d.Thread.Earlier, 10))
	}
	if a.before != 0 {
		v.NewestURL = a.link(a.chatPath(c.ID))
	}
	day := ""
	for _, m := range d.Thread.Messages {
		if m.At.IsZero() {
			m.At = c.Created
		}
		if name := h.dayName(lang, m.At); name != day {
			day = name
			v.Lines = append(v.Lines, inboxLine{Key: "day-" + m.At.In(h.loc()).Format(time.DateOnly), Kind: "day", Text: name})
		}
		v.Lines = append(v.Lines, h.lineView(lang, a, c, m))
	}
	return v
}

// failedWhy says why a channel did not deliver a message, when that is known.
var failedWhy = map[string]string{
	inbox.TooLate: "too long after the customer's last message", inbox.Away: "the customer cannot be reached",
	inbox.Disconnected: "the channel is not connected any more. Ask the Pronto team",
}

func (h *Handler) lineView(lang string, a inboxAsk, c inbox.Chat, m inbox.Message) inboxLine {
	l := inboxLine{Key: strconv.FormatInt(m.ID, 10), When: m.At.In(h.loc()).Format("15:04"), Text: strings.TrimSpace(m.Text), Failed: m.Failed, Cut: m.Cut}
	if why, ok := failedWhy[m.Undelivered]; ok {
		l.FailedWhy = tr(lang, why)
	}
	switch m.From {
	case inbox.Event:
		l.Kind = "event"
		l.Text, l.Because = eventText(lang, m)
		return l
	case inbox.Customer:
		l.Kind, l.Who = "customer", customerName(lang, m.Who)
	case inbox.Note:
		if l.Kind, l.Who, l.Private = "note", staffName(lang, m.Who), true; m.Answers != 0 {
			l.Who = tr(lang, "Bot")
		}
	case inbox.BotSender:
		l.Kind, l.Who = "bot", tr(lang, "Bot")
	case inbox.Automatic:
		l.Kind, l.Who = "staff", tr(lang, "Automatic message")
	default:
		l.Kind, l.Who = "staff", staffName(lang, m.Who)
	}
	for _, f := range m.Files {
		l.Files = append(l.Files, h.fileView(lang, a, c, m.ID, f))
	}
	switch {
	case m.Deleted:
		l.Quiet = tr(lang, "This message was deleted")
	case l.Text == "" && len(l.Files) == 0:
		l.Quiet = tr(lang, "This message can only be seen in %s", tr(lang, channelLooks[c.Channel].name))
	}
	return l
}

// fileView shows a picture small with a link to the whole one, and anything
// else as a download. What stays with the channel is only named.
func (h *Handler) fileView(lang string, a inboxAsk, c inbox.Chat, message int64, f inbox.File) inboxFileView {
	kind := fileKind(lang, f.Kind)
	if h.Inbox.Files == nil || !h.Inbox.Files.Stored(f.URL) {
		return inboxFileView{Note: tr(lang, "%s: it can only be seen in %s", kind, tr(lang, channelLooks[c.Channel].name))}
	}
	address := a.chatPath(c.ID) + "/files/" + strconv.FormatInt(message, 10) + "/" + strconv.FormatInt(f.ID, 10) + "?account=" + strconv.FormatInt(a.acct, 10)
	v := inboxFileView{URL: address, Name: f.Name, Size: fileSize(f.Size)}
	if v.Name == "" {
		v.Name = kind
	}
	if f.Kind == "image" {
		v.SmallURL, v.Alt = address+"&size=small", tr(lang, "Open the picture")
	}
	return v
}

// fileSize is a size people read: "820 KB", "1.2 MB".
func fileSize(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1<<20:
		return strconv.FormatInt((n+1023)>>10, 10) + " KB"
	}
	return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MB"
}

// customerView is the right column. What is not known is left out, except the
// phone: that it is missing is what staff need to see. A part that cannot be
// read is logged and left out too.
func (h *Handler) customerView(ctx context.Context, r *http.Request, lang string, a inboxAsk, c inbox.Chat) *inboxCustomer {
	v := &inboxCustomer{Name: customerName(lang, c.Name), Initial: initial(c.Name), Phone: oneLine(c.Phone, 60), BackURL: a.link(a.chatPath(c.ID))}
	v.Since = tr(lang, channelLooks[c.Channel].name)
	if !c.Created.IsZero() {
		if day := c.Created.In(h.loc()).Format(time.DateOnly); day == h.today() {
			v.Since += " · " + tr(lang, "chat started today")
		} else {
			v.Since += " · " + tr(lang, "chat started %s", h.dayIn(lang, c.Created))
		}
	}
	failed := func(what string, err error) {
		h.Logger.Warn("inbox: customer details not read", "part", what, "account_id", a.acct, "conversation_id", c.ID, "error", err)
	}
	if h.Ads != nil {
		byChat, err := h.Ads.ForChats(ctx, a.acct, []int64{c.ID}, 1)
		if err != nil {
			failed("ad", err)
		} else if refs := byChat[c.ID]; len(refs) > 0 {
			if v.From = adName(lang, refs[0]); refs[0].IsAd() && refs[0].AdTitle != "" {
				v.From = tr(lang, "Facebook ad “%s”", refs[0].AdTitle)
			}
		}
	}
	if h.Inbox.Stages != nil {
		stage, err := h.Inbox.Stages.StageOf(ctx, a.acct, c.ID)
		if err != nil {
			failed("stage", err)
		} else if stage != "" {
			v.Stage = tr(lang, stageLabel(stage))
		}
	}
	if h.Inbox.Quotes != nil {
		quotes, err := h.Inbox.Quotes.Quotes(ctx, a.acct, c.ID)
		if err != nil {
			failed("quotes", err)
		} else if len(quotes) > 0 {
			h.fillQuotes(r, lang, a, quotes, v)
		}
	}
	return v
}

func (h *Handler) fillQuotes(r *http.Request, lang string, a inboxAsk, quotes []inventory.Quote, v *inboxCustomer) {
	words := quotes[0].Collection.Words()
	v.QuotedTitle = tr(lang, "%s quoted", words.Item.Plural(lang))
	for _, q := range quotes[:min(len(quotes), maxQuoted)] {
		w := q.Collection.Words()
		facts := wholeBaht(q.PriceBaht)
		if q.Size > 0 && w.SizeHead.EN != "" {
			facts = sizeText(q.Size) + " " + w.UnitShort.In(lang) + " · " + facts
		}
		v.Quotes = append(v.Quotes, inboxQuote{Code: q.Code, Facts: facts, Status: string(q.Status), StatusLabel: w.StatusLabel(q.Status, lang)})
	}
	// Reserving is a change of status on the inventory page, for whoever may do it.
	if h.Inventory != nil && inventoryAllowed(r, "status") {
		v.Reserve = tr(lang, "Reserve a %s", strings.ToLower(words.Item.Name(lang)))
		v.ReserveURL = invPath + "?account=" + strconv.FormatInt(a.acct, 10) + "&collection=" + strconv.FormatInt(quotes[0].Collection.ID, 10)
	}
}
