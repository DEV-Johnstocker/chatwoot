// What people do with a chat on the Inbox page: take it over, give it back to
// the bot, close it, reply, add a private note and attach a file. Each is an
// ordinary form that works without script. internal/desk decides and writes;
// this file reads the forms and says in plain words how it went.
//
// Everything is done as the person's own Chatwoot user, so somebody who is not
// signed in as themselves only reads. Text somebody typed is never lost here:
// what was not sent, or may not have been, comes back in the box.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

const (
	// maxActs is how often one person may act in a minute.
	maxActs = 60
	// actTime bounds an action, and fileActTime one that passes on a file.
	actTime     = 40 * time.Second
	fileActTime = 3 * time.Minute
)

// errSignedOut: the session ended between opening the page and writing.
var errSignedOut = errors.New("the session has ended")

// inboxActRoutes registers the actions. send is the only one that takes files,
// and so has its own way through the checks (scopeUpload).
func (h *Handler) inboxActRoutes(plain, upload func(pattern string, f http.HandlerFunc)) {
	plain("POST /admin/inbox/{chat}/take", h.takeChat)
	plain("POST /admin/inbox/{chat}/give", h.giveChat)
	plain("POST /admin/inbox/{chat}/close", h.closeChat)
	plain("POST /admin/inbox/{chat}/name", h.nameSelf)
	upload("POST /admin/inbox/{chat}/send", h.sendMessage)
	for _, act := range []string{"take", "give", "close", "name", "send"} { // a page that said no has this address
		plain("GET /admin/inbox/{chat}/"+act, h.backToChat)
	}
}

func (h *Handler) backToChat(w http.ResponseWriter, r *http.Request) {
	a, ok := h.readAsk(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, a.link(a.chatPath(a.chat)), http.StatusSeeOther)
}

// inboxSay is what the page says about an action that was not done, and the
// text it must not lose.
type inboxSay struct {
	Status    int
	Error     string
	Kind      desk.Kind // whose text it is, "" for none
	Text      string
	FileGone  bool // a file was attached, and a page cannot give it back
	NameError string
	Name      string
}

// readOnly is why the person cannot act, through T, or "".
func (h *Handler) readOnly(r *http.Request) string {
	if _, ok := personOf(r); !ok {
		return "You are not signed in as yourself, so you can only read here."
	}
	if h.ChatUsers == nil || h.Inbox == nil || h.Inbox.Desk == nil {
		return "Writing in chats is not set up yet. Ask the Pronto team."
	}
	return ""
}

// asked reads whose chat an action is for. The business must be in the address:
// falling back to a remembered one could write to another one's customer.
func (h *Handler) asked(w http.ResponseWriter, r *http.Request) (inboxAsk, bool) {
	named := r.URL.Query()["account"]
	a, ok := h.readAsk(r)
	if !ok || len(named) != 1 || named[0] == "" || h.Inbox == nil {
		http.NotFound(w, r)
		return a, false
	}
	return a, true
}

// allowed says no to who cannot act or acts too often.
func (h *Handler) allowed(r *http.Request) (say inboxSay, ok bool) {
	lang := langOf(r)
	if why := h.readOnly(r); why != "" {
		return inboxSay{Status: http.StatusForbidden, Error: tr(lang, why)}, false
	}
	if !h.Inbox.acts.Allow(asker(r), maxActs) {
		return inboxSay{Status: http.StatusTooManyRequests, Error: tr(lang, "You did very much in a short while. Nothing was sent. Wait a minute and try again.")}, false
	}
	return inboxSay{}, true
}

// who is the person of the request, acting in the business.
func (h *Handler) who(r *http.Request, a inboxAsk) desk.Who {
	p, _ := personOf(r)
	return desk.Who{Person: p.ID, Account: a.acct, Limited: a.limited,
		Hands: func(ctx context.Context, again bool) (desk.Hands, int64, error) {
			if again {
				h.ChatUsers.Drop(p.ID, a.acct)
			}
			agent, err := h.ChatUsers.Agent(ctx, p, a.acct)
			return agent.Client, agent.UserID, err
		},
		Still: func(ctx context.Context) error { return h.still(ctx, r, p, a.acct) }}
}

// still reads the session again: somebody disabled a moment ago writes nothing.
func (h *Handler) still(ctx context.Context, r *http.Request, p people.Person, acct int64) error {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return errSignedOut
	}
	sess, err := h.People.Store.PeekSession(ctx, people.HashToken(c.Value), time.Now())
	switch {
	case errors.Is(err, people.ErrNotFound):
		return errSignedOut
	case err != nil:
		return err
	case !sess.CodeOK || sess.Person.ID != p.ID || sess.Person.Role != p.Role || !sess.Person.Active:
		return errSignedOut
	case !sess.Person.MayUse(acct):
		return inbox.ErrNotFound
	}
	return nil
}

// plainAct is an action without a text.
type plainAct struct {
	done  string // for the address, "" for nothing to say
	event string
	leave bool // client staff may not see the chat afterwards
	do    func(ctx context.Context, who desk.Who, chat int64) error
}

func (h *Handler) act(w http.ResponseWriter, r *http.Request, act plainAct) {
	a, ok := h.asked(w, r)
	if !ok || !h.readForm(w, r) {
		return
	}
	if say, ok := h.allowed(r); !ok {
		h.showInboxSaying(w, r, say)
		return
	}
	// The person may close the page: what was begun is finished and noted.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), actTime)
	defer cancel()
	err := act.do(ctx, h.who(r, a), a.chat)
	h.Inbox.Chats.Forget(a.acct, a.chat)
	if err != nil {
		h.notDone(w, r, a, act.event, err, inboxSay{})
		return
	}
	h.record(r, a.acct, act.event, chatName(a), nil)
	to := a.chatPath(a.chat)
	if act.leave && a.limited {
		to = inboxPath
	}
	http.Redirect(w, r, a.link(to, "done", act.done), http.StatusSeeOther)
}

func chatName(a inboxAsk) string { return "chat #" + strconv.FormatInt(a.chat, 10) }

// readForm reads a small form without files. For clients scopeAccount has.
func (h *Handler) readForm(w http.ResponseWriter, r *http.Request) bool {
	if !plainForm(w, r) {
		return false
	}
	if r.PostForm == nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxAppForm)
	}
	if err := r.ParseForm(); err != nil {
		badForm(w, err)
		return false
	}
	return true
}

var holderRE = regexp.MustCompile(`^(bot|closed|hold|nobody|[0-9]{1,18})$`)

func (h *Handler) takeChat(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, plainAct{done: "take", event: "chat taken over", do: func(ctx context.Context, who desk.Who, chat int64) error {
		from := r.PostForm.Get("from")
		if !holderRE.MatchString(from) {
			from = "" // agrees with nobody: only a chat without a person is taken
		}
		return h.Inbox.Desk.Take(ctx, who, chat, from)
	}})
}

func (h *Handler) giveChat(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, plainAct{done: "give", event: "chat given to the bot", leave: true, do: func(ctx context.Context, who desk.Who, chat int64) error {
		return h.Inbox.Desk.Give(ctx, who, chat)
	}})
}

func (h *Handler) closeChat(w http.ResponseWriter, r *http.Request) {
	h.act(w, r, plainAct{done: "close", event: "chat closed", leave: true, do: func(ctx context.Context, who desk.Who, chat int64) error {
		return h.Inbox.Desk.Close(ctx, who, chat)
	}})
}

// nameSelf saves the name customers may see, before somebody's first message.
func (h *Handler) nameSelf(w http.ResponseWriter, r *http.Request) {
	a, ok := h.asked(w, r)
	if !ok || !h.readForm(w, r) {
		return
	}
	if say, ok := h.allowed(r); !ok {
		h.showInboxSaying(w, r, say)
		return
	}
	p, _ := personOf(r)
	name := r.PostForm.Get("name")
	say := inboxSay{Status: http.StatusUnprocessableEntity, Name: name}
	switch err := h.People.SetName(r.Context(), p, name); {
	case err == nil:
		h.ChatUsers.Drop(p.ID, a.acct) // it is told the new name the next time
		http.Redirect(w, r, a.link(a.chatPath(a.chat), "done", "name"), http.StatusSeeOther)
		return
	case errors.Is(err, people.ErrName):
		say.NameError = tr(langOf(r), "Enter your name, up to 100 characters.")
	case errors.Is(err, people.ErrNameReserved):
		say.NameError = tr(langOf(r), "Only the Pronto team can use the name Pronto.")
	default:
		h.Logger.Error("inbox: name not saved", "user_id", p.ID, "error", err)
		say.Status, say.NameError = http.StatusInternalServerError, tr(langOf(r), "Something went wrong. Try again in a moment.")
	}
	h.showInboxSaying(w, r, say)
}

var messageEvents = map[desk.Kind]string{desk.Reply: "chat reply sent", desk.Note: "chat note added"}

// maySend is what can be said before the message is read, so that nobody sends a
// large file for nothing. done ends the place that a message on its way takes.
//
// A refusal at a limit speaks of this try only, here and in readFile: an earlier
// copy of the same form may still be on its way.
func (h *Handler) maySend(r *http.Request) (say inboxSay, done func()) {
	none := func() {}
	if say, ok := h.allowed(r); !ok {
		if say.Status == http.StatusTooManyRequests {
			say.Error = tr(langOf(r), "You did very much in a short while. This try was not sent. Wait a minute, and look in the chat before you send it again.")
		}
		return say, none
	}
	if p, _ := personOf(r); p.Name == "" {
		return inboxSay{Status: http.StatusUnprocessableEntity, Error: tr(langOf(r), "Say who you are first. Nothing was sent.")}, none
	}
	done, ok := h.Inbox.sending.start(sendLimit(asker(r)))
	if !ok {
		return inboxSay{Status: http.StatusTooManyRequests, Error: tr(langOf(r), "You are sending several messages at once. This try was not sent. Look in the chat before you send it again.")}, none
	}
	return inboxSay{}, done
}

func (h *Handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	a, ok := h.asked(w, r)
	if !ok {
		return
	}
	say, done := h.maySend(r)
	defer done()
	if say.Error != "" {
		h.sayRefused(w, r, a, say)
		return
	}
	form, status := h.readSendForm(w, r, a.acct, true)
	defer form.close()
	if status != 0 {
		http.Error(w, "invalid form", status)
		return
	}
	if form.problem != "" {
		say = inboxSay{Status: form.status, Error: tr(langOf(r), form.problem, form.args...)}
	}
	say.keep(form)
	if say.Error != "" {
		h.showInboxSaying(w, r, say)
		return
	}
	limit := actTime
	if form.File != nil {
		limit = fileActTime
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), limit)
	defer cancel()
	err := h.Inbox.Desk.Send(ctx, h.who(r, a), a.chat, form.Message)
	h.Inbox.Chats.Forget(a.acct, a.chat)
	how := string(form.Kind)
	switch {
	case errors.Is(err, desk.ErrAlready):
		how += "-again"
	case err != nil:
		h.notDone(w, r, a, messageEvents[form.Kind], err, say)
		return
	default:
		h.record(r, a.acct, messageEvents[form.Kind], chatName(a), nil)
	}
	http.Redirect(w, r, a.link(a.chatPath(a.chat), "done", how), http.StatusSeeOther)
}

// sayRefused answers a message that is refused already. Its text is read to show
// it again, if one of the few places for that is free; the place is held until
// the page has gone out, because the page holds the text too. Without the text
// the draft in the browser still has it.
func (h *Handler) sayRefused(w http.ResponseWriter, r *http.Request, a inboxAsk, say inboxSay) {
	leave, ok := h.Inbox.refused.start(refusedLimits(asker(r))...)
	if !ok {
		// Go's server would wait for the rest of the form before it answers.
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
		h.showInboxSaying(w, r, inboxSay{Status: http.StatusTooManyRequests,
			Error: tr(langOf(r), "Too much is being sent right now. This try was not sent. Look in the chat before you send it again.")})
		return
	}
	defer leave()
	form, status := h.readSendForm(w, r, a.acct, false)
	switch {
	case status == 0:
		say.keep(form)
	case !form.late:
		http.Error(w, "invalid form", status)
		return
	}
	h.showInboxSaying(w, r, say)
}

// keep takes over what the page must not lose of the form.
func (s *inboxSay) keep(f *posted) {
	s.Kind, s.Text, s.FileGone = f.Kind, f.Text, f.hadFile && !f.aboutFile
}

// notDone shows the chat as it is now with what went wrong.
func (h *Handler) notDone(w http.ResponseWriter, r *http.Request, a inboxAsk, event string, err error, say inboxSay) {
	p, _ := personOf(r)
	if errors.Is(err, errSignedOut) {
		signInAgain(w, r)
		return
	}
	if errors.Is(err, desk.ErrUnsure) {
		h.record(r, a.acct, event+" (unsure)", chatName(a), nil)
	}
	why := refusalOf(err)
	level := slog.LevelInfo
	if why.fault {
		level = slog.LevelWarn
	}
	h.Logger.Log(context.Background(), level, "inbox: not done", "action", event, "user_id", p.ID, "account_id", a.acct, "conversation_id", a.chat, "error", err)
	say.Status = why.status
	say.Error = why.words(langOf(r), say.Kind != "")
	say.FileGone = say.FileGone && !why.aboutFile
	h.showInboxSaying(w, r, say)
}

// refusal is an error of an action as people read it.
type refusal struct {
	status int
	fault  bool // somebody has to look at it
	// aboutFile: the words already say what to do about the file.
	aboutFile bool
	words     func(lang string, message bool) string
}

func (f refusal) ofFile() refusal { f.aboutFile = true; return f }

func saying(status int, text string) refusal {
	return refusal{status: status, words: func(lang string, _ bool) string { return tr(lang, text) }}
}

const noTemplates = `A message cannot have "{{" in it, or "{" right before a percent sign. Put a space between the two signs and send it again. Nothing was sent.`

// refusals are the ones that say the same for every chat.
var refusals = []struct {
	err error
	refusal
}{
	{inbox.ErrNotFound, saying(http.StatusNotFound, "This chat is not here any more. Nothing was sent.")},
	{desk.ErrBot, saying(http.StatusConflict, "The bot has this chat. Take over to write a reply.")},
	{desk.ErrNobody, saying(http.StatusConflict, "Nobody has this chat. Take over first.")},
	{desk.ErrClosed, saying(http.StatusConflict, "This chat was closed. Take over to open it again.")},
	{desk.ErrOnHold, saying(http.StatusConflict, "This chat is on hold. Take over first.")},
	{desk.ErrNoBot, saying(http.StatusConflict, "No bot answers in this channel, so the chat stays with you.")},
	{desk.ErrBusy, saying(http.StatusServiceUnavailable, "Somebody is busy with this chat right now. Nothing was sent. Try again in a moment.")},
	{turns.ErrBusy, refusal{status: http.StatusServiceUnavailable, fault: true, words: failedWords}},
	{desk.ErrEmpty, saying(http.StatusUnprocessableEntity, "Write a message or attach a file first.")},
	{desk.ErrTemplate, saying(http.StatusUnprocessableEntity, noTemplates)},
	{desk.ErrEmptyFile, saying(http.StatusUnprocessableEntity, emptyFile).ofFile()},
	{identity.ErrNotAllowed, saying(http.StatusForbidden, identity.Reason(identity.ErrNotAllowed))},
	{identity.ErrNotConnected, saying(http.StatusBadGateway, identity.Reason(identity.ErrNotConnected))},
	{identity.ErrRefused, saying(http.StatusBadGateway, identity.Reason(identity.ErrRefused))},
}

// chatwootRefusals are its reasons that a person can do something about.
var chatwootRefusals = map[chatwoot.Refusal]refusal{
	chatwoot.TooMany:     saying(http.StatusTooManyRequests, "Very many messages were sent in this chat. Yours was not sent. Wait a minute and try again."),
	chatwoot.FileRefused: saying(http.StatusUnprocessableEntity, "This file cannot be sent. Try another kind or a smaller one.").ofFile(),
	chatwoot.NotAllowed:  saying(http.StatusForbidden, "You cannot write in this channel. Ask the Pronto team."),
}

func refusalOf(err error) refusal {
	var taken *desk.TakenError
	var limit *desk.LimitError
	switch {
	case errors.Is(err, desk.ErrUnsure):
		return refusal{status: http.StatusBadGateway, fault: true, words: unsureWords}
	case errors.As(err, &taken):
		return refusal{status: http.StatusConflict, words: func(lang string, _ bool) string {
			return tr(lang, "%s has this chat now.", staffName(lang, taken.By))
		}}
	case errors.Is(err, desk.ErrTooLate):
		return refusal{status: http.StatusConflict, words: func(lang string, _ bool) string {
			return tr(lang, "The customer's last message is too long ago for a reply.")
		}}
	case errors.As(err, &limit):
		return limitRefusal(limit)
	}
	for _, known := range refusals {
		if errors.Is(err, known.err) {
			return known.refusal
		}
	}
	if known, ok := chatwootRefusals[chatwoot.Why(err)]; ok {
		return known
	}
	return refusal{status: http.StatusBadGateway, fault: true, words: failedWords}
}

func unsureWords(lang string, message bool) string {
	if message {
		return tr(lang, "It is not certain that your message was sent. Look for it in the chat before you send it again.")
	}
	return tr(lang, "It is not certain that this worked. Look at the chat before you try again.")
}

func failedWords(lang string, message bool) string {
	if message {
		return tr(lang, "Your message was not sent. Try again in a moment.")
	}
	return tr(lang, "That did not work, and nothing was changed. Try again in a moment.")
}

func limitRefusal(l *desk.LimitError) refusal {
	name := channelLooks[l.Channel].name
	if errors.Is(l, desk.ErrFileTooBig) {
		return refusal{status: http.StatusRequestEntityTooLarge, aboutFile: true, words: func(lang string, _ bool) string {
			return tr(lang, "%s takes files up to %s. Nothing was sent.", tr(lang, name), fileSize(l.Max))
		}}
	}
	return refusal{status: http.StatusUnprocessableEntity, words: func(lang string, _ bool) string {
		return tr(lang, "%s takes at most %s letters in one message, and yours has %s. It was not sent.", tr(lang, name), grouped(l.Max), grouped(l.Has))
	}}
}

// signInAgain sends somebody whose session ended to sign in, and tells them
// that what they just sent in the Inbox was not done.
func signInAgain(w http.ResponseWriter, r *http.Request) {
	to := signInPath
	if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, inboxPath+"/") {
		to += "?why=unsent"
		takeIn(r)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// takeIn reads what is still coming, or the browser would report a broken
// connection instead of our answer. Somebody without a session gets less of it.
func takeIn(r *http.Request) {
	most := int64(maxStranger)
	if _, err := r.Cookie(sessionCookieName); err == nil {
		most = maxSendBody
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, most))
}

// inboxDone are the words for ?done=, after an action. "take" and "name" have
// none, as the page shows it: they only tell the script to go on to the box.
var inboxDone = map[string]string{
	"give":        "The bot has this chat again. It answers from the customer's next message.",
	"close":       "The chat was closed.",
	"reply":       "Reply sent.",
	"note":        "Note added.",
	"reply-again": "This message was already sent. It was not sent again.",
	"note-again":  "This note was already added. It was not added again.",
}

// inboxWrite is the head's buttons and the box under the messages.
type inboxWrite struct {
	Take, Give, Close string // addresses, "" when not offered
	From              string // who had the chat when the page was drawn
	Done, Error       string
	FileGone          bool
	Why               string // the whole box is this
	SignInURL         string
	NameURL           string // asks for a name first
	Name, NameError   string
	NoReply           string // instead of the reply's box
	NoReplyDraft      string // names a reply that waits in the browser
	BotIcon           bool
	Reply, Note       *inboxBox
	NoteFirst         bool
	Kept              string // a text that has no box any more
	Sent              string // the draft that is no longer one
}

// inboxBox is one form to write in. A reply and a note are two forms, each with
// its own text and its own word for what it is.
type inboxBox struct {
	Kind        desk.Kind
	URL         string
	ID          string // random: the same form sends the same text once
	Draft       string // names the draft kept in the browser
	Text        string
	Label, Hint string
	About       string // the id of a line that explains the box
	Button      string
	Busy        string
	MaxFile     int64
	TooBig      string
}

func (h *Handler) writeView(r *http.Request, lang string, a inboxAsk, d inboxRead, say inboxSay) *inboxWrite {
	c := *d.Chat
	v := &inboxWrite{Error: say.Error, FileGone: say.FileGone}
	if why := h.readOnly(r); why != "" {
		v.Why = tr(lang, why)
		if say.Status == http.StatusForbidden {
			v.Error = "" // the same words
		}
		if _, ok := personOf(r); !ok && h.People != nil {
			v.SignInURL = signInPath
		}
		v.Kept = say.Text
		return v
	}
	address := func(act string) string { return a.link(a.chatPath(c.ID) + "/" + act) }
	v.offer(c, d.Me, address)
	p, _ := personOf(r)
	if kind, _ := strings.CutSuffix(r.URL.Query().Get("done"), "-again"); kind == "reply" || kind == "note" {
		v.Sent = draftName(p, a, desk.Kind(kind))
	}
	if p.Name == "" {
		v.NameURL, v.Name, v.NameError = address("name"), say.Name, say.NameError
		v.Kept = say.Text
		return v
	}
	box := func(kind desk.Kind) *inboxBox {
		b := newInboxBox(lang, c, kind)
		b.URL, b.Draft = address("send"), draftName(p, a, kind)
		if say.Kind == kind {
			b.Text = say.Text
		}
		return b
	}
	v.Note, v.NoteFirst = box(desk.Note), say.Kind == desk.Note
	if v.NoReply = noReply(lang, c, d.Me); v.NoReply == "" {
		v.Reply = box(desk.Reply)
	} else if v.NoReplyDraft = draftName(p, a, desk.Reply); say.Kind == desk.Reply {
		v.Kept = say.Text
	}
	if v.BotIcon = c.Status == inbox.Pending; v.BotIcon {
		v.Note.About = "note-bot"
	}
	return v
}

func (v *inboxWrite) offer(c inbox.Chat, me int64, address func(string) string) {
	if v.From = c.Holder(); !c.Has(me) {
		v.Take = address("take")
	}
	if c.MayGive(me) {
		v.Give = address("give")
	}
	if c.MayClose(me) {
		v.Close = address("close")
	}
}

func draftName(p people.Person, a inboxAsk, kind desk.Kind) string {
	return strings.Join([]string{strconv.FormatInt(p.ID, 10), strconv.FormatInt(a.acct, 10), strconv.FormatInt(a.chat, 10), string(kind)}, ".")
}

// noReply is why there is no box for a reply, "" when there is one.
func noReply(lang string, c inbox.Chat, me int64) string {
	switch {
	case c.Status == inbox.Pending:
		return tr(lang, "The bot is answering this chat. Take over to write a reply.")
	case c.Status == inbox.Resolved:
		return tr(lang, "This chat is closed. Take over to open it again and write a reply.")
	case c.Status == inbox.Snoozed:
		return tr(lang, "This chat is on hold. Take over to write a reply.")
	case c.AssigneeID == 0:
		return tr(lang, "Nobody has this chat yet. Take over to write a reply.")
	case !c.Has(me):
		return tr(lang, "%s has this chat. Take over to write a reply.", staffName(lang, c.Assignee))
	case c.TooLate:
		return tr(lang, "%s takes no reply now: the customer's last message is too long ago. You can reply when they write again.", tr(lang, channelLooks[c.Channel].name))
	}
	return ""
}
