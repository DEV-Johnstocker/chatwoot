package admin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
)

// Acting on chats from the Inbox page, over a Chatwoot that answers by HTTP.
// Issue: DEV-Johnstocker/chatwoot#1

const actor80 = int64(80) // the person's own user in Chatwoot

// actEnv is an inboxEnv whose people can act. sent is every change Chatwoot was
// asked for, whoever asked.
type actEnv struct {
	*inboxEnv
	users  *fakeAgents
	events *memEvents
	mu     sync.Mutex
	sent   []string
	files  []string
	// answer replaces what Chatwoot says to a change; 0 is as usual, -1 hangs up.
	answer int
	said   string
}

// fakeAgents stands for internal/identity.
type fakeAgents struct {
	url     string
	err     error
	asked   []people.Person
	dropped int
	before  func() // happens between opening the page and writing
}

func (f *fakeAgents) Removed(int64)     {}
func (f *fakeAgents) Drop(int64, int64) { f.dropped++ }
func (f *fakeAgents) Agent(_ context.Context, p people.Person, account int64) (identity.Agent, error) {
	f.asked = append(f.asked, p)
	if f.before != nil {
		f.before()
	}
	if f.err != nil {
		return identity.Agent{}, f.err
	}
	return identity.Agent{AccountID: account, UserID: actor80, Client: chatwoot.NewPlatform(f.url, "platform").As("person")}, nil
}

// everybody has the same user in Chatwoot.
type everybody int64

func (e everybody) ChatUser(context.Context, int64) (int64, error) { return int64(e), nil }
func (e everybody) Ours(_ context.Context, users []int64) ([]int64, error) {
	return slices.DeleteFunc(slices.Clone(users), func(id int64) bool { return id != int64(e) }), nil
}

type memSends struct {
	mu sync.Mutex
	m  map[[32]byte]inbox.SendState
}

func (s *memSends) SendStateOf(_ context.Context, k [32]byte) (inbox.SendState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.m[k]; ok {
		return st, nil
	}
	return inbox.ToSend, nil
}

func (s *memSends) BeginSend(_ context.Context, k [32]byte) (inbox.SendState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st, ok := s.m[k]; ok {
		return st, nil
	}
	s.m[k] = inbox.Sending
	return inbox.ToSend, nil
}

func (s *memSends) EndSend(_ context.Context, k [32]byte, st inbox.SendState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[k] = st; st == inbox.NotSent {
		delete(s.m, k)
	}
	return nil
}

func newActEnv(t *testing.T) *actEnv {
	t.Helper()
	e := &actEnv{inboxEnv: newInboxEnv(t), events: &memEvents{}}
	srv := httptest.NewServer(http.HandlerFunc(e.chatwoot))
	t.Cleanup(srv.Close)
	e.users = &fakeAgents{url: srv.URL}
	e.h.ChatUsers, e.h.Events = e.users, e.events
	e.h.Inbox.Users = everybody(actor80)
	e.h.Inbox.Desk = &desk.Desk{Sends: &memSends{m: map[[32]byte]inbox.SendState{}}}
	return e
}

var chatPathRE = regexp.MustCompile(`^/api/v1/accounts/(\d+)/conversations/(\d+)(/\w+)?$`)

func (e *actEnv) chatwoot(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/agent_bot") {
		_, _ = io.WriteString(w, `{"agent_bot":{"id":9}}`)
		return
	}
	m := chatPathRE.FindStringSubmatch(r.URL.Path)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	acct, _ := strconv.ParseInt(m[1], 10, 64)
	id, _ := strconv.ParseInt(m[2], 10, 64)
	what := ""
	if r.Method == http.MethodPost {
		what = e.keep(m[3], r)
	}
	e.src.mu.Lock()
	defer e.src.mu.Unlock()
	i := slices.IndexFunc(e.src.chats, func(c inbox.Chat) bool { return c.AccountID == acct && c.ID == id })
	if i < 0 {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":"Resource could not be found"}`)
		return
	}
	c := &e.src.chats[i]
	if r.Method == http.MethodPost {
		if e.answer == -1 {
			panic(http.ErrAbortHandler)
		}
		if e.answer != 0 {
			w.WriteHeader(e.answer)
			_, _ = io.WriteString(w, e.said)
			return
		}
		switch what {
		case `/toggle_status {"status":"open"}`:
			c.Status, c.AssigneeID, c.Assignee = inbox.Open, actor80, "Mali"
		case `/toggle_status {"status":"resolved"}`:
			c.Status = inbox.Resolved
		case `/assignments {"assignee_id":80}`:
			c.AssigneeID, c.Assignee = actor80, "Mali"
		case `/assignments {"assignee_id":9,"assignee_type":"AgentBot"}`:
			c.Status, c.AssigneeID, c.Assignee = inbox.Pending, 0, ""
		}
	}
	kind := map[inbox.Channel]string{inbox.Messenger: "Channel::FacebookPage", inbox.LINE: "Channel::Line", inbox.TikTok: "Channel::Tiktok"}[c.Channel]
	meta := map[string]any{"channel": kind, "sender": map[string]any{"name": c.Name}}
	if c.AssigneeID != 0 {
		meta["assignee"], meta["assignee_type"] = map[string]any{"id": c.AssigneeID, "name": c.Assignee}, "User"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": c.ID, "account_id": c.AccountID, "inbox_id": c.InboxID, "status": c.Status, "can_reply": !c.TooLate, "meta": meta})
}

// keep notes a change: its path and what it says.
func (e *actEnv) keep(path string, r *http.Request) string {
	what, file := "", ""
	if kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind == "multipart/form-data" {
		form := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := form.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			if p.FileName() != "" {
				file = p.FileName() + "|" + p.Header.Get("Content-Type") + "|" + string(b)
			} else {
				what += p.FormName() + "=" + string(b) + ";"
			}
		}
	} else {
		b, _ := io.ReadAll(r.Body)
		what = string(b)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, path+" "+what)
	if file != "" {
		e.files = append(e.files, file)
	}
	return path + " " + what
}

func (e *actEnv) took() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.sent)
}

// set changes a chat of business 3 behind everybody's back.
func (e *actEnv) set(id int64, change func(*inbox.Chat)) {
	e.src.mu.Lock()
	defer e.src.mu.Unlock()
	for i := range e.src.chats {
		if e.src.chats[i].ID == id {
			change(&e.src.chats[i])
		}
	}
}

func (e *actEnv) mine(id int64) {
	e.set(id, func(c *inbox.Chat) { c.Status, c.AssigneeID, c.Assignee = inbox.Open, actor80, "Mali" })
}

// writer is a named person of business 3.
func (e *actEnv) writer(role people.Role) *peopletest.Person {
	p := e.owner()
	if role == people.RoleStaff {
		p = e.staff()
	}
	p.Name = "Mali"
	return p
}

type formFile struct{ name, kind, body string }

// sendForm is what the reply box posts.
func sendForm(chat int, file *formFile, kv ...string) *http.Request {
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for i := 0; i+1 < len(kv); i += 2 {
		_ = m.WriteField(kv[i], kv[i+1])
	}
	if file != nil {
		h := map[string][]string{"Content-Disposition": {`form-data; name="file"; filename="` + file.name + `"`}, "Content-Type": {file.kind}}
		part, _ := m.CreatePart(h)
		_, _ = io.WriteString(part, file.body)
	}
	_ = m.Close()
	r := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/admin/inbox/%d/send?account=3&view=needs", chat), &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Accept", "text/html")
	return r
}

const formID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func message(kind, text string) []string { return []string{"kind", kind, "id", formID, "text", text} }

// acts is every action, on the chat it works on.
var acts = map[string]struct {
	chat int
	form func(chat int) *http.Request
	sent string
}{
	"take":  {42, func(c int) *http.Request { return act(c, "take", "from", "bot") }, `/toggle_status {"status":"open"}`},
	"give":  {41, func(c int) *http.Request { return act(c, "give") }, `/assignments {"assignee_id":9,"assignee_type":"AgentBot"}`},
	"close": {41, func(c int) *http.Request { return act(c, "close") }, `/toggle_status {"status":"resolved"}`},
	"reply": {41, func(c int) *http.Request { return sendForm(c, nil, message("reply", "secret words")...) }, `/messages {"content":"secret words","message_type":"outgoing","private":false}`},
	"note":  {41, func(c int) *http.Request { return sendForm(c, nil, message("note", "secret words")...) }, `/messages {"content":"secret words","message_type":"outgoing","private":true}`},
	"file": {41, func(c int) *http.Request {
		return sendForm(c, &formFile{"secret plan.pdf", "application/pdf", "%PDF-1.7"}, message("reply", "")...)
	}, `/messages content=;message_type=outgoing;private=false;`},
}

func act(chat int, what string, kv ...string) *http.Request {
	return submit(fmt.Sprintf("/admin/inbox/%d/%s?account=3&view=needs", chat, what), kv...)
}

func TestAct_EachIsDoneOnceAndRemembered(t *testing.T) {
	for name, a := range acts {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newActEnv(t)
			e.mine(41)

			// Act
			rec := e.open(t, e.writer(people.RoleOwner), a.form(a.chat))

			// Assert
			if to := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(to, fmt.Sprintf("/admin/inbox/%d?account=3", a.chat)) {
				t.Fatalf("%d to %q: %s", rec.Code, to, words(text(rec)))
			}
			if got := e.took(); len(got) != 1 || got[0] != a.sent {
				t.Fatalf("sent %q, want %q", got, a.sent)
			}
			if len(e.events.events) != 1 {
				t.Fatalf("events %+v", e.events.events)
			}
			ev := e.events.events[0]
			if ev.AccountID != 3 || ev.Actor != "owner@example.com" || !strings.HasPrefix(ev.Action, "chat ") || ev.Summary != fmt.Sprintf("chat #%d", a.chat) || ev.Before != nil {
				t.Fatalf("event %+v", ev)
			}
			if logs := e.logs.String(); strings.Contains(logs, "secret") || strings.Contains(logs, "example.com") {
				t.Fatalf("logs %s", logs)
			}
		})
	}
}

func TestAct_TheTeamToo(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	p, _ := e.enrolled("team@example.com")
	p.Name = "Pronto"
	token := e.session(t, p, true)

	// Act
	took := e.do(signed(act(42, "take", "from", "bot"), token))
	replied := e.do(signed(sendForm(42, nil, message("reply", "hello")...), token))

	// Assert
	if took.Code != http.StatusSeeOther || replied.Code != http.StatusSeeOther || len(e.took()) != 2 {
		t.Fatalf("%d %d, sent %q", took.Code, replied.Code, e.took())
	}
}

// Client staff may not open a chat any more that the bot has or that is
// closed, so they come back to the list.
func TestAct_WhereItLeads(t *testing.T) {
	for _, c := range []struct {
		role people.Role
		act  string
		want string
	}{
		{people.RoleStaff, "give", "/admin/inbox?account=3&done=give&view=needs"}, {people.RoleStaff, "close", "/admin/inbox?account=3&done=close&view=needs"},
		{people.RoleOwner, "give", "/admin/inbox/41?account=3&done=give&view=needs"}, {people.RoleOwner, "close", "/admin/inbox/41?account=3&done=close&view=needs"},
		{people.RoleStaff, "reply", "/admin/inbox/41?account=3&done=reply&view=needs"},
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)
		p := e.writer(c.role)

		// Act
		rec := e.open(t, p, acts[c.act].form(41))
		shown := e.open(t, p, page(rec.Header().Get("Location")))

		// Assert
		if got := rec.Header().Get("Location"); got != c.want || shown.Code != http.StatusOK || !strings.Contains(text(shown), "data-flash") {
			t.Errorf("%s %s: to %q, then %d", c.role, c.act, got, shown.Code)
		}
	}
}

// Nobody who may not act changes anything, whichever action they try.
func TestAct_RefusedAndNothingSent(t *testing.T) {
	type try struct {
		send func(e *actEnv, t *testing.T, r *http.Request) *httptest.ResponseRecorder
		code int
		to   string
	}
	as := func(p func(*actEnv) *peopletest.Person, change func(*actEnv, *peopletest.Person, *http.Request)) func(*actEnv, *testing.T, *http.Request) *httptest.ResponseRecorder {
		return func(e *actEnv, t *testing.T, r *http.Request) *httptest.ResponseRecorder {
			who := p(e)
			if change != nil {
				change(e, who, r)
			}
			return e.open(t, who, r)
		}
	}
	owner := func(e *actEnv) *peopletest.Person { return e.writer(people.RoleOwner) }
	address := func(from, to string) func(*actEnv, *peopletest.Person, *http.Request) {
		return func(_ *actEnv, _ *peopletest.Person, r *http.Request) {
			r.URL.Path = strings.Replace(r.URL.Path, from, to, 1)
			r.URL.RawQuery = strings.Replace(r.URL.RawQuery, from, to, 1)
		}
	}
	meanwhile := func(f func(*actEnv, *peopletest.Person)) func(*actEnv, *peopletest.Person, *http.Request) {
		return func(e *actEnv, p *peopletest.Person, _ *http.Request) { e.users.before = func() { f(e, p) } }
	}
	const again = signInPath + "?why=unsent"
	tries := map[string]try{
		"signed out":           {func(e *actEnv, _ *testing.T, r *http.Request) *httptest.ResponseRecorder { return serve(e.app, r) }, 303, again},
		"signed out at /admin": {func(e *actEnv, _ *testing.T, r *http.Request) *httptest.ResponseRecorder { return e.do(r) }, 303, again},
		"no code yet": {func(e *actEnv, t *testing.T, r *http.Request) *httptest.ResponseRecorder {
			return serve(e.app, signed(r, e.session(t, owner(e), false)))
		}, 303, ""},
		"a client at /admin": {func(e *actEnv, t *testing.T, r *http.Request) *httptest.ResponseRecorder {
			return e.do(signed(r, e.session(t, owner(e), true)))
		}, 303, again},
		"the team at the client address": {func(e *actEnv, t *testing.T, r *http.Request) *httptest.ResponseRecorder {
			p, _ := e.enrolled("team@example.com")
			return serve(e.app, signed(r, e.session(t, p, true)))
		}, 303, again},
		"the shared password": {func(e *actEnv, _ *testing.T, r *http.Request) *httptest.ResponseRecorder {
			r.SetBasicAuth(Username, pw)
			return e.do(r)
		}, 403, ""},
		"staff of another business": {as(func(e *actEnv) *peopletest.Person {
			p := e.member("rival@example.com", people.RoleStaff, 4)
			p.Name = "Rival"
			return p
		}, nil), 404, ""},
		"another business":            {as(owner, address("account=3", "account=4")), 404, ""},
		"two businesses":              {as(owner, address("account=3", "account=3&account=4")), 404, ""},
		"a chat of another business":  {as(owner, address("/4", "/5")), 404, ""},
		"a chat that is no number":    {as(owner, address("/4", "/x")), 404, ""},
		"from another site":           {as(owner, func(_ *actEnv, _ *peopletest.Person, r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }), 403, ""},
		"from a sister address":       {as(owner, func(_ *actEnv, _ *peopletest.Person, r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }), 403, ""},
		"disabled meanwhile":          {as(owner, meanwhile(func(e *actEnv, p *peopletest.Person) { _ = e.db.Disable(context.Background(), p.ID) })), 303, again},
		"lost the business meanwhile": {as(owner, meanwhile(func(_ *actEnv, p *peopletest.Person) { p.Accounts = []int64{5} })), 404, ""},
		"signed out meanwhile":        {as(owner, meanwhile(func(e *actEnv, _ *peopletest.Person) { clear(e.db.Sessions) })), 303, again},
		"sessions cannot be read":     {as(owner, meanwhile(func(e *actEnv, _ *peopletest.Person) { e.db.SessionErr = context.DeadlineExceeded })), 502, ""},
		"no user in Chatwoot":         {as(owner, func(e *actEnv, _ *peopletest.Person, _ *http.Request) { e.users.err = identity.ErrRefused }), 502, ""},
		"no platform token":           {as(owner, func(e *actEnv, _ *peopletest.Person, _ *http.Request) { e.h.ChatUsers = nil }), 403, ""},
		"a colleague has it meanwhile": {as(owner, meanwhile(func(e *actEnv, _ *peopletest.Person) {
			for _, id := range []int64{41, 42} {
				e.set(id, func(c *inbox.Chat) { c.Status, c.AssigneeID, c.Assignee = inbox.Open, 70, "Nok" })
			}
		})), 409, ""},
	}
	for why, try := range tries {
		for name, a := range acts {
			if name == "note" && why == "a colleague has it meanwhile" {
				continue // a note is for everybody who sees the chat
			}
			// Arrange
			e := newActEnv(t)
			e.mine(41)

			// Act
			rec := try.send(e, t, a.form(a.chat))

			// Assert
			if to := rec.Header().Get("Location"); rec.Code != try.code || try.to != "" && to != try.to {
				t.Errorf("%s, %s: %d to %q, want %d to %q", why, name, rec.Code, to, try.code, try.to)
			}
			if got := e.took(); len(got) != 0 || len(e.events.events) != 0 {
				t.Errorf("%s, %s: sent %q, events %v", why, name, got, e.events.events)
			}
		}
	}
}

func TestAct_StaffCannotReachWhatIsNotTheirs(t *testing.T) {
	for name, a := range acts {
		for _, chat := range []int{42, 44} { // the bot's and a closed one
			// Arrange
			e := newActEnv(t)

			// Act
			rec := e.open(t, e.writer(people.RoleStaff), a.form(chat))

			// Assert
			if rec.Code != http.StatusNotFound || len(e.took()) != 0 {
				t.Errorf("%s %d: %d, sent %q", name, chat, rec.Code, e.took())
			}
		}
	}
}

func TestSend_WhenTheBotHasTheChat(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	p := e.writer(people.RoleOwner)

	// Act
	reply := e.open(t, p, sendForm(42, nil, message("reply", "hello")...))
	sent := len(e.took())
	note := e.open(t, p, sendForm(42, nil, message("note", "hello")...))

	// Assert: a note is not for the customer, so the bot goes on.
	if reply.Code != http.StatusConflict || sent != 0 || note.Code != http.StatusSeeOther {
		t.Fatalf("%d, sent %d, note %d", reply.Code, sent, note.Code)
	}
	if got := e.took(); len(got) != 1 || !strings.Contains(got[0], `"private":true`) {
		t.Fatalf("sent %q", got)
	}
	wantWords(t, reply, "The bot has this chat. Take over to write a reply.")
}

func TestSend_AKindMustBeSaid(t *testing.T) {
	for name, kv := range map[string][]string{
		"none": {"id", formID, "text", "a"}, "empty": message("", "a"), "unknown": message("message", "a"), "other letters": message("Note", "a"),
		"two": append(message("note", "a"), "kind", "reply"), "the same twice": append(message("note", "a"), "kind", "note"),
		"another field": append(message("note", "a"), "private", "false"), "a business": append(message("reply", "a"), "account", "4"),
		"two texts": append(message("note", "a"), "text", "b"), "no form": {"kind", "note", "text", "a"}, "a form that is no id": {"kind", "note", "id", "<b>", "text", "a"},
		"no text field": {"kind", "note", "id", formID},
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)

		// Act
		rec := e.open(t, e.writer(people.RoleOwner), sendForm(41, nil, kv...))

		// Assert
		if rec.Code != http.StatusBadRequest || len(e.took()) != 0 {
			t.Errorf("%s: %d, sent %q", name, rec.Code, e.took())
		}
	}
}

func TestSend_TheSameFormOnce(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	p := e.writer(people.RoleOwner)

	// Act
	first := e.open(t, p, sendForm(41, nil, message("reply", "hello")...))
	again := e.open(t, p, sendForm(41, nil, message("reply", "hello")...))
	shown := e.open(t, p, page(again.Header().Get("Location")))
	other := e.open(t, p, sendForm(41, nil, message("reply", "hello there")...))

	// Assert
	if first.Code != 303 || again.Code != 303 || other.Code != 303 || len(e.took()) != 2 {
		t.Fatalf("%d %d %d, sent %q", first.Code, again.Code, other.Code, e.took())
	}
	wantWords(t, shown, "This message was already sent. It was not sent again.")
}

func TestSend_FailedKeepsTheText(t *testing.T) {
	const typed = "มี \"โปร\" ไหม <b>&amp;"
	for name, c := range map[string]struct {
		answer int
		said   string
		code   int
		words  string
	}{
		"no answer":   {-1, "", 502, "It is not certain that your message was sent. Look for it in the chat before you send it again."},
		"server":      {500, "", 502, "It is not certain that your message was sent."},
		"failed":      {422, `{"error":"customer words"}`, 502, "It is not certain that your message was sent."},
		"refused":     {400, `{"error":"customer words"}`, 502, "Your message was not sent. Try again in a moment."},
		"thai":        {422, `{"error":"ไม่ผ่านการตรวจสอบ: Too many messages"}`, 429, "Very many messages were sent in this chat."},
		"too many":    {422, `{"error":"Validation failed: Too many messages"}`, 429, "Very many messages were sent in this chat. Yours was not sent. Wait a minute and try again."},
		"not allowed": {401, `{"error":"You are not authorized to do this action"}`, 403, "You cannot write in this channel. Ask the Pronto team."},
	} {
		for _, kind := range []string{"reply", "note"} {
			// Arrange
			e := newActEnv(t)
			e.mine(41)
			e.answer, e.said = c.answer, c.said
			p := e.writer(people.RoleOwner)

			// Act
			rec := e.open(t, p, sendForm(41, nil, message(kind, typed)...))
			body := rec.Body.String()

			// Assert
			box := regexp.MustCompile(`(?s)<form[^>]*data-kind="` + kind + `".*?</form>`).FindString(body)
			if rec.Code != c.code || len(e.took()) != 1 || !strings.Contains(box, ">"+strings.NewReplacer(`"`, "&#34;", "<", "&lt;", ">", "&gt;", "&", "&amp;").Replace(typed)+"</textarea>") {
				t.Errorf("%s %s: %d, sent %d, box %s", name, kind, rec.Code, len(e.took()), box)
			}
			if strings.Contains(body, "customer words") || strings.Contains(box, formID) || !strings.Contains(box, `name="id"`) {
				t.Errorf("%s %s: the page has the old form or Chatwoot's words", name, kind)
			}
			wantWords(t, rec, c.words, "คุณธีร์")
			if name == "no answer" {
				if ev := e.events.events; len(ev) != 1 || !strings.Contains(ev[0].Action, "unsure") {
					t.Errorf("events %+v", ev)
				}
				// The same form again: Chatwoot is not asked a second time.
				e.answer = 0
				if twice := e.open(t, p, sendForm(41, nil, message(kind, typed)...)); twice.Code != 502 || len(e.took()) != 1 {
					t.Errorf("sent again: %d, %q", twice.Code, e.took())
				}
			}
		}
	}
}

// The text is not lost either when there is no chat to put it in.
func TestSend_KeepsTheTextWithoutTheChat(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	p := e.writer(people.RoleStaff)

	// Act
	rec := e.open(t, p, sendForm(42, nil, message("reply", "my long answer")...))

	// Assert
	if rec.Code != 404 || !strings.Contains(text(rec), "my long answer</textarea>") || strings.Contains(text(rec), "คุณอาร์ม") {
		t.Fatalf("%d: %s", rec.Code, words(text(rec)))
	}
}

func TestSend_Limits(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		late  bool
		code  int
		words string
	}{
		"too long": {strings.Repeat("ก", 2001), false, 422, "Messenger takes at most 2,000 letters in one message, and yours has 2,001. It was not sent."},
		"empty":    {" \r\n ", false, 422, "Write a message or attach a file first."},
		"late":     {"hello", true, 409, "Messenger takes no reply now"},
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)
		e.set(41, func(ch *inbox.Chat) { ch.TooLate = c.late })

		// Act
		rec := e.open(t, e.writer(people.RoleOwner), sendForm(41, nil, message("reply", c.text)...))

		// Assert
		if rec.Code != c.code || len(e.took()) != 0 {
			t.Errorf("%s: %d, sent %q", name, rec.Code, e.took())
		}
		wantWords(t, rec, c.words)
	}
}

func TestSend_TemplatesAreRefusedAndKept(t *testing.T) {
	for _, typed := range []string{"Hi {{contact.name}}", "{% for i in (1..3) %}"} {
		for _, kind := range []string{"reply", "note"} {
			for _, file := range []*formFile{nil, {"map.png", "image/png", pngBytes}} {
				// Arrange
				e := newActEnv(t)
				e.mine(41)

				// Act
				rec := e.open(t, e.writer(people.RoleOwner), sendForm(41, file, message(kind, typed)...))

				// Assert
				if rec.Code != 422 || len(e.took()) != 0 || len(e.files) != 0 || !strings.Contains(text(rec), typed+"</textarea>") {
					t.Errorf("%s %q: %d, sent %q", kind, typed, rec.Code, e.took())
				}
				wantWords(t, rec, "Put a space between the two signs and send it again. Nothing was sent.")
			}
		}
	}
}

func TestSend_LinesAreAsTheyWereTyped(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)

	// Act
	e.open(t, e.writer(people.RoleOwner), sendForm(41, nil, message("reply", "  one\r\n\r\ntwo \r\n")...))

	// Assert
	if got := e.took(); len(got) != 1 || !strings.Contains(got[0], `"content":"one\n\ntwo"`) {
		t.Fatalf("sent %q", got)
	}
}

func TestSend_Files(t *testing.T) {
	big := strings.Repeat("x", inbox.MaxFile+1)
	for name, c := range map[string]struct {
		file formFile
		code int
		want string // name|type
	}{
		"a picture":            {formFile{"map.png", "text/html", pngBytes}, 303, "map.png|image/png"},
		"a path as its name":   {formFile{`C:\Users\me\plan.docx`, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "PK\x03\x04rest"}, 303, "plan.docx|application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		"a name of signs":      {formFile{"\u202e.\u200b", "", "\x00\x01\x02"}, 303, "file|application/octet-stream"},
		"the largest":          {formFile{"a.bin", "", big[:inbox.MaxFile]}, 303, "a.bin|text/plain"},
		"one byte more":        {formFile{"a.bin", "", big}, 413, ""},
		"nothing in it":        {formFile{"a.pdf", "application/pdf", ""}, 422, ""},
		"no file was chosen":   {formFile{"", "application/octet-stream", ""}, 303, "none"},
		"a type that is a lie": {formFile{"a.zip", "x\r\ny: z", "PK\x03\x04rest"}, 303, "a.zip|application/zip"},
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)

		// Act
		rec := e.open(t, e.writer(people.RoleOwner), sendForm(41, &c.file, message("reply", "with a file")...))

		// Assert
		got := ""
		if len(e.files) == 1 {
			parts := strings.SplitN(e.files[0], "|", 3)
			if got = parts[0] + "|" + parts[1]; parts[2] != c.file.body {
				t.Errorf("%s: %d bytes arrived of %d", name, len(parts[2]), len(c.file.body))
			}
		} else if len(e.took()) == 1 {
			got = "none"
		}
		if rec.Code != c.code || got != c.want {
			t.Errorf("%s: %d, sent %q", name, rec.Code, got)
		}
		if c.code != 303 && !strings.Contains(text(rec), "with a file</textarea>") {
			t.Errorf("%s: the text is gone", name)
		}
	}
}

// Only the reply box takes files, and nothing takes more than it needs.
func TestAppForms_OnlyTheReplyBoxTakesFiles(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	p := e.writer(people.RoleOwner)
	for _, path := range []string{"/admin/inbox/41/take", "/admin/inbox/41/give", "/admin/inbox/41/close", "/admin/inbox/41/name", "/admin/inventory", "/admin/theme"} {
		upload := sendForm(41, &formFile{"a.pdf", "application/pdf", "%PDF"}, message("reply", "a")...)
		upload.URL.Path = path
		long := submit(path+"?account=3", "from", strings.Repeat("x", 65<<10))

		// Act
		file, big := e.open(t, p, upload), e.open(t, p, long)

		// Assert
		if file.Code != http.StatusUnsupportedMediaType || big.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: a file %d, a long form %d", path, file.Code, big.Code)
		}
	}
	plain := e.open(t, p, submit("/admin/inbox/41/send?account=3", message("reply", "a")...))
	if plain.Code != http.StatusUnsupportedMediaType || len(e.took()) != 0 {
		t.Fatalf("a plain form %d, sent %q", plain.Code, e.took())
	}
}

func TestSend_AsksForANameFirst(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	p := e.owner()

	// Act
	shown := e.open(t, p, page("/admin/inbox/41?account=3"))
	refused := e.open(t, p, sendForm(41, nil, message("reply", "hello")...))
	bad := e.open(t, p, act(41, "name", "name", "Pronto"))
	named := e.open(t, p, act(41, "name", "name", " Mali "))
	sent := e.open(t, p, sendForm(41, nil, message("reply", "hello")...))

	// Assert
	if strings.Contains(text(shown), `name="kind"`) || !strings.Contains(text(shown), `action="/admin/inbox/41/name?`) {
		t.Error("the page lets somebody without a name write")
	}
	if refused.Code != 422 || bad.Code != 422 || named.Code != 303 || e.users.dropped != 1 || sent.Code != 303 || len(e.took()) != 1 {
		t.Fatalf("%d %d %d, dropped %d, sent %d %q", refused.Code, bad.Code, named.Code, e.users.dropped, sent.Code, e.took())
	}
	wantWords(t, bad, "Only the Pronto team can use the name Pronto.")
	if got := e.users.asked[len(e.users.asked)-1].Name; got != "Mali" {
		t.Fatalf("Chatwoot is told the name %q", got)
	}
}

func TestAct_NothingByOpeningAnAddress(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)

	for _, what := range []string{"take", "give", "close", "send", "name"} {
		// Act
		rec := e.open(t, e.writer(people.RoleOwner), page("/admin/inbox/41/"+what+"?account=3&view=needs"))

		// Assert
		if rec.Code != 303 || rec.Header().Get("Location") != "/admin/inbox/41?account=3&view=needs" || len(e.took()) != 0 {
			t.Errorf("%s: %d to %q", what, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestAct_NotTooOften(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	p := e.writer(people.RoleOwner)
	send := func(i int) *httptest.ResponseRecorder {
		return e.open(t, p, sendForm(41, nil, message("reply", "n"+strconv.Itoa(i))...))
	}
	for i := range maxActs {
		send(i)
	}

	// Act
	rec := send(maxActs)

	// Assert
	if rec.Code != http.StatusTooManyRequests || len(e.took()) != maxActs || !strings.Contains(text(rec), ">n"+strconv.Itoa(maxActs)+"</textarea>") {
		t.Fatalf("%d, sent %d", rec.Code, len(e.took()))
	}
}

// What the page offers, by who has the chat.
func TestInbox_ReplyBox(t *testing.T) {
	late := func(e *actEnv) {
		e.mine(41)
		e.set(41, func(c *inbox.Chat) { c.TooLate = true })
	}
	for name, c := range map[string]struct {
		chat   int
		change func(*actEnv)
		role   people.Role
		offers string // of take, give, close, reply, note
		words  string
	}{
		"mine":        {41, func(e *actEnv) { e.mine(41) }, people.RoleStaff, "give close reply note", "You have this chat"},
		"the bot's":   {42, nil, people.RoleOwner, "take close note", "The bot is answering this chat. Take over to write a reply."},
		"nobody's":    {41, nil, people.RoleStaff, "take close note", "Nobody has this chat yet. Take over to write a reply."},
		"colleague's": {43, nil, people.RoleStaff, "take note", "คุณนก has this chat. Take over to write a reply."},
		"closed":      {44, nil, people.RoleOwner, "take note", "This chat is closed. Take over to open it again and write a reply."},
		"late":        {41, late, people.RoleOwner, "give close note", "Messenger takes no reply now"},
		"no token":    {41, func(e *actEnv) { e.h.ChatUsers = nil }, people.RoleOwner, "", "Writing in chats is not set up yet. Ask the Pronto team."},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			e := newActEnv(t)
			if c.change != nil {
				c.change(e)
			}
			p := e.writer(c.role)

			// Act
			rec := e.open(t, p, page(fmt.Sprintf("/admin/inbox/%d?account=3", c.chat)))

			// Assert
			body, offers := text(rec), []string{}
			for _, what := range []string{"take", "give", "close"} {
				if strings.Contains(body, fmt.Sprintf(`action="/admin/inbox/%d/%s?`, c.chat, what)) {
					offers = append(offers, what)
				}
			}
			for _, kind := range []string{"reply", "note"} {
				if strings.Contains(body, `name="kind" value="`+kind+`"`) {
					offers = append(offers, kind)
				}
			}
			if got := strings.Join(offers, " "); got != c.offers {
				t.Errorf("offers %q, want %q", got, c.offers)
			}
			wantWords(t, rec, c.words)
		})
	}
}

// On Back a browser puts what was typed into a page it asks for anew, which has
// a new form id: the text would be sent a second time.
func TestInbox_TheBrowserDoesNotFillTheBoxAgain(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)

	// Act
	rec := e.open(t, e.writer(people.RoleOwner), page("/admin/inbox/41?account=3"))

	// Assert
	forms := regexp.MustCompile(`<form[^>]*data-kind="[^>]*>`).FindAllString(text(rec), -1)
	if len(forms) != 2 || !strings.Contains(forms[0], `autocomplete="off"`) || !strings.Contains(forms[1], `autocomplete="off"`) {
		t.Fatalf("%q", forms)
	}
}

func TestInbox_TheSharedPasswordOnlyReads(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	r := page("/admin/inbox/41?account=3")
	r.SetBasicAuth(Username, pw)

	// Act
	rec := e.do(r)

	// Assert
	wantWords(t, rec, "You are not signed in as yourself, so you can only read here.")
	if strings.Contains(region(t, rec, "write"), "<form") {
		t.Fatal("offers something to somebody without a name")
	}
}

func TestInbox_WhyAMessageDidNotArrive(t *testing.T) {
	for why, want := range map[string]string{inbox.TooLate: "too long after the customer's last message", inbox.Away: "the customer cannot be reached", inbox.Disconnected: "the channel is not connected any more"} {
		// Arrange
		e := newActEnv(t)
		e.src.messages[41] = []inbox.Message{{ID: 1, From: inbox.Staff, Who: "Mali", Text: "hello", Failed: true, Undelivered: why}}

		// Act
		rec := e.open(t, e.writer(people.RoleOwner), page("/admin/inbox/41?account=3"))

		// Assert
		wantWords(t, rec, "Not delivered: "+want)
	}
}

func TestSignIn_SaysThatTheMessageWasNotSent(t *testing.T) {
	// Arrange
	e := newActEnv(t)

	// Act
	rec := serve(e.app, page(signInPath+"?why=unsent"))

	// Assert
	wantWords(t, rec, "Nothing was sent, because your sign-in had ended. Sign in and open the chat again.")
}

// The browser also keeps the text of a message that may have been sent, so the
// notice must not say that it was not.
func TestDrafts_TheNoticeDoesNotSayUnsent(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	owner := e.session(t, e.writer(people.RoleOwner), true)

	for name, rec := range map[string]*httptest.ResponseRecorder{
		// Act
		"sign-in":        serve(e.app, page(signInPath)),
		"the bot's chat": serve(e.app, signed(page("/admin/inbox/42?account=3"), owner)),
	} {
		// Assert
		if notice := section(t, text(rec), "data-draft-kept", "</"); !strings.HasSuffix(strings.TrimSuffix(notice, "</"), ">Your text is kept in this tab.") {
			t.Errorf("%s: %q", name, notice)
		}
	}
}

func TestSend_ASlowUploadOutlivesTheServersLimits(t *testing.T) {
	// Arrange: the server gives a page 200 ms; the phone needs about half a second.
	t.Setenv("TMPDIR", t.TempDir())
	e := newActEnv(t)
	e.mine(41)
	srv := httptest.NewUnstartedServer(e.app)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
	srv.Start()
	defer srv.Close()
	form := sendForm(41, &formFile{"a.bin", "", strings.Repeat("x", 1<<20)}, message("reply", "slow")...)
	all, _ := io.ReadAll(form.Body)
	out, in := io.Pipe()
	go func() {
		for part := range slices.Chunk(all, len(all)/10+1) {
			time.Sleep(50 * time.Millisecond)
			_, _ = in.Write(part)
		}
		_ = in.Close()
	}()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+form.URL.String(), out)
	req.Header = form.Header
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Act
	res, err := client.Do(signed(req, e.session(t, e.writer(people.RoleOwner), true)))

	// Assert: and no file is left behind.
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	left, _ := os.ReadDir(os.TempDir())
	if res.StatusCode != http.StatusSeeOther || len(e.files) != 1 || len(left) != 0 {
		t.Fatalf("%d, %d files sent, %d left", res.StatusCode, len(e.files), len(left))
	}
}

func TestSend_AnUploadThatBreaksOffSendsNothing(t *testing.T) {
	// Arrange
	t.Setenv("TMPDIR", t.TempDir())
	e := newActEnv(t)
	e.mine(41)
	whole := sendForm(41, &formFile{"a.bin", "", strings.Repeat("x", 1<<20)}, message("reply", "half")...)
	whole.Body = io.NopCloser(io.LimitReader(whole.Body, 1<<19))

	// Act
	rec := e.open(t, e.writer(people.RoleOwner), whole)

	// Assert
	left, _ := os.ReadDir(os.TempDir())
	if rec.Code != http.StatusBadGateway || !strings.Contains(text(rec), "half</textarea>") || len(e.took()) != 0 || len(left) != 0 {
		t.Fatalf("%d, sent %q, %d files left", rec.Code, e.took(), len(left))
	}
}

func TestSlots(t *testing.T) {
	// Arrange
	var s slots
	var ends []func()
	start := func(who string, acct int64) bool {
		end, ok := s.start(uploadLimits(who, acct)...)
		if ok {
			ends = append(ends, end)
		}
		return ok
	}

	// Act: one person, one business, everybody.
	own := []bool{start("a", 3), start("a", 3), start("a", 3)}
	business := []bool{start("b", 3), start("b", 3), start("c", 3)}
	all := []bool{start("d", 4), start("d", 4), start("e", 5)}
	for _, end := range ends {
		end()
	}

	// Assert
	if !slices.Equal(own, []bool{true, true, false}) || !slices.Equal(business, []bool{true, true, false}) ||
		!slices.Equal(all, []bool{true, true, false}) || !start("a", 3) || len(s.taken) != 3 {
		t.Fatalf("own %v, business %v, all %v, left %v", own, business, all, s.taken)
	}
}

// counted is a body that says how much of it was read.
type counted struct {
	io.Reader
	n int
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += n
	return n, err
}

// Whoever may not send anyway does not get to fill the disk or the line first.
func TestSend_ARefusedUploadIsNotReadToItsEnd(t *testing.T) {
	const most = 2 << 20
	whoIs := func(p *peopletest.Person) string {
		return asker(withPerson(httptest.NewRequest(http.MethodGet, "/", nil), p.Person))
	}
	hold := func(in *slots, n int, limits ...limit) {
		for range n {
			if _, ok := in.start(limits...); !ok {
				t.Fatal("no place to hold")
			}
		}
	}
	for name, c := range map[string]struct {
		prepare func(e *actEnv, p *peopletest.Person)
		text    string
		code    int
		words   string
	}{
		"too often": {func(e *actEnv, p *peopletest.Person) {
			for range maxActs {
				e.h.Inbox.acts.Allow(whoIs(p), maxActs)
			}
		}, "", 429, "You did very much in a short while. This try was not sent. Wait a minute, and look in the chat before you send it again."},
		"many at once": {func(e *actEnv, p *peopletest.Person) {
			hold(&e.h.Inbox.sending, maxOwnSends, sendLimit(whoIs(p)))
		}, "", 429, "You are sending several messages at once. This try was not sent. Look in the chat before you send it again."},
		"no name": {func(_ *actEnv, p *peopletest.Person) { p.Name = "" }, "", 422, "Say who you are first. Nothing was sent."},
		"no place for a file": {func(e *actEnv, p *peopletest.Person) {
			hold(&e.h.Inbox.uploads, maxOwnUploads, uploadLimits(whoIs(p), 3)...)
		}, "", 503, "Other files are being sent right now. This try was not sent. Look in the chat before you send it again."},
		"no writing here":  {func(e *actEnv, _ *peopletest.Person) { e.h.ChatUsers = nil }, "", 403, "Writing in chats is not set up yet."},
		"a book as a text": {func(*actEnv, *peopletest.Person) {}, strings.Repeat("a", 20<<20), 413, "This message is much too long."},
	} {
		// Arrange
		t.Setenv("TMPDIR", t.TempDir())
		e := newActEnv(t)
		e.mine(41)
		p := e.writer(people.RoleOwner)
		c.prepare(e, p)
		typed := cmp.Or(c.text, "my words")
		r := sendForm(41, &formFile{"a.bin", "", strings.Repeat("x", 20<<20)}, message("reply", typed)...)
		body := &counted{Reader: r.Body}
		r.Body = io.NopCloser(body)

		// Act
		rec := e.open(t, p, r)

		// Assert
		if rec.Code != c.code || body.n > most || len(e.took()) != 0 {
			t.Errorf("%s: %d, read %d bytes, sent %d", name, rec.Code, body.n, len(e.took()))
		}
		if c.text == "" && !strings.Contains(text(rec), "my words</textarea>") {
			t.Errorf("%s: the text is gone", name)
		}
		wantWords(t, rec, c.words)
	}
}

// One file is all a form has: the whole body has an end.
func TestSend_TheWholeBodyHasAnEnd(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	r := sendForm(41, &formFile{"a.bin", "", strings.Repeat("x", 60<<20)}, message("reply", "big")...)
	body := &counted{Reader: r.Body}
	r.Body = io.NopCloser(body)

	// Act
	rec := e.open(t, e.writer(people.RoleOwner), r)

	// Assert
	if rec.Code != http.StatusRequestEntityTooLarge || body.n > inbox.MaxFile+maxTextPart+maxDrain+1<<20 || len(e.took()) != 0 {
		t.Fatalf("%d, read %d", rec.Code, body.n)
	}
}

// Somebody without a session gets no more than a small form's worth.
func TestSignInAgain_ReadsLittleOfAStranger(t *testing.T) {
	for name, c := range map[string]struct {
		cookie   bool
		from, to int
	}{"a stranger": {false, 0, 256<<10 + 64<<10}, "somebody whose session ended": {true, 20 << 20, 27 << 20}} {
		// Arrange
		e := newActEnv(t)
		r := sendForm(41, &formFile{"a.bin", "", strings.Repeat("x", 20<<20)}, message("reply", "x")...)
		body := &counted{Reader: r.Body}
		r.Body = io.NopCloser(body)
		if c.cookie {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: "ended"})
		}

		// Act
		rec := serve(e.app, r)

		// Assert
		if rec.Code != http.StatusSeeOther || body.n < c.from || body.n > c.to || len(e.took()) != 0 {
			t.Errorf("%s: %d, read %d", name, rec.Code, body.n)
		}
	}
}

// Drafts wait in the browser, so every page says whose they may be: a colleague
// who signs in on the same computer may open any page first.
func TestPages_SayWhoseDraftsMayStay(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	owner := e.writer(people.RoleOwner)
	lost := e.member("lost@example.com", people.RoleStaff)
	lost.Accounts = nil
	shared := page("/admin/inbox?account=3")
	shared.SetBasicAuth(Username, pw)
	id := func(p *peopletest.Person) string { return strconv.FormatInt(p.ID, 10) }

	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		want string // "" for a page of nobody, which removes no draft
	}{
		"the Inbox":           {e.open(t, owner, page("/admin/inbox")), id(owner)},
		"another page":        {e.open(t, owner, page("/admin/inventory")), id(owner)},
		"no business":         {e.open(t, lost, page("/admin/inbox")), id(lost)},
		"the shared password": {e.do(shared), "0"},
		"signing in":          {serve(e.app, page(signInPath)), ""},
	} {
		// Act
		found := regexp.MustCompile(`<meta name="pronto-person" content="(\d+)">`).FindStringSubmatch(text(c.rec))

		// Assert
		if got := strings.Join(found, ""); (c.want == "") != (found == nil) || found != nil && found[1] != c.want {
			t.Errorf("%s: %d, %q, want %q", name, c.rec.Code, got, c.want)
		}
	}
}

// A refused action draws the chat again, which asks Chatwoot as much as opening
// it does. So it counts as a page too, and past the limit nothing is read.
func TestAct_RefusedOnesCountAsPages(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	p := e.writer(people.RoleOwner)
	in := e.session(t, p, true)
	post := func(r *http.Request) *httptest.ResponseRecorder { return serve(e.app, signed(r, in)) }
	for i := range maxActs + maxViews {
		post(act(1000+i, "take", "from", "bot"))
	}
	asked := len(e.src.accts)

	// Act
	unread := post(act(9999, "take", "from", "bot"))
	button := post(act(41, "take", "from", "bot"))
	text := post(sendForm(41, nil, message("reply", "my long answer")...))
	after := len(e.src.accts)
	other := e.open(t, e.staff(), page("/admin/inbox/41"))

	// Assert
	for name, rec := range map[string]*httptest.ResponseRecorder{"another chat": unread, "button": button, "text": text} {
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || strings.Contains(rec.Body.String(), "คุณธีร์") {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	for _, rec := range []*httptest.ResponseRecorder{unread, button} {
		wantWords(t, rec, "Nothing was sent. Wait a minute and try again.")
	}
	wantWords(t, text, "This try was not sent. Wait a minute, and look in the chat before you send it again.")
	if after != asked || !strings.Contains(text.Body.String(), "my long answer</textarea>") || other.Code != 200 {
		t.Errorf("chatwoot was asked %d times more, a colleague got %d, page: %s", after-asked, other.Code, words(text.Body.String()))
	}
}

// Without the chat on the page, what happened to the message is still said.
func TestSend_SaysHowItWentWithoutTheChat(t *testing.T) {
	for name, happens := range map[string]func(e *actEnv, p *peopletest.Person){
		"chatwoot is down": func(e *actEnv, _ *peopletest.Person) { e.src.err = errors.New("connection refused") },
		"no messages":      func(e *actEnv, _ *peopletest.Person) { e.src.errThread = errors.New("connection refused") },
		"too many pages": func(e *actEnv, p *peopletest.Person) {
			for e.h.Inbox.views.Allow(strconv.FormatInt(p.ID, 10), maxViews) {
			}
		},
		"the chat is gone": func(e *actEnv, _ *peopletest.Person) { e.h.Inbox.Chats = inbox.NewService(&fakeChats{}) },
	} {
		// Arrange
		e := newActEnv(t)
		e.mine(41)
		e.answer = -1 // Chatwoot takes the message and does not answer
		p := e.writer(people.RoleOwner)
		in := e.session(t, p, true)
		happens(e, p)

		// Act
		rec := serve(e.app, signed(sendForm(41, nil, message("reply", "my long answer")...), in))

		// Assert
		if rec.Code < 400 || !strings.Contains(text(rec), "my long answer</textarea>") {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if said := words(text(rec)); !strings.Contains(said, "It is not certain that your message was sent.") || strings.Contains(said, "which was not sent") {
			t.Errorf("%s: %s", name, said[max(0, len(said)-300):])
		}
	}
}
