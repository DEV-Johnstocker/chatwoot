// Package desk does what a person does with a chat on the Inbox page: take it,
// give it back to the bot, close it, reply and add a note.
//
// Everything that is written into Chatwoot for a person goes through visit and
// write, and so does the look at the chat before it. Both use the person's own
// Chatwoot user, not the Inbox's reader: Chatwoot checks them too, and a used
// up reading budget stops no reply. A visit takes one turn at Chatwoot's threads
// (internal/turns) for all it asks; a place is kept for those without a file.
//
// The chat is looked at afresh each time, one action at a time per chat, and
// looked at again afterwards: what Chatwoot has then is what happened, whatever
// its answer was. Only for a message nobody can tell, so a message without an
// answer is said to be uncertain and is never sent again by itself.
// Issue: DEV-Johnstocker/chatwoot#1
package desk

import (
	"cmp"
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/liquid"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// What an action is refused with. Nothing was written then, except for
// ErrUnsure and ErrAlready. inbox.ErrNotFound is a chat the person may not see.
var (
	ErrBot        = errors.New("the bot has the chat")
	ErrNobody     = errors.New("nobody has the chat")
	ErrTaken      = errors.New("a colleague has the chat") // as *TakenError
	ErrClosed     = errors.New("the chat is closed")
	ErrOnHold     = errors.New("the chat is on hold")
	ErrNoBot      = errors.New("no bot answers in this inbox")
	ErrTooLate    = errors.New("the channel takes no reply any more")
	ErrTooLong    = errors.New("the text is too long") // as *LimitError
	ErrFileTooBig = errors.New("the file is too big")  // as *LimitError
	ErrEmptyFile  = errors.New("the file is empty")
	ErrEmpty      = errors.New("nothing to send")
	ErrKind       = errors.New("neither a reply nor a note")
	ErrTemplate   = errors.New("the text could run as a template")
	ErrAlready    = errors.New("this message was sent before")
	ErrUnsure     = errors.New("nobody knows whether it was done")
	ErrBusy       = errors.New("somebody else is busy with this chat")
)

// TakenError says who has the chat.
type TakenError struct{ By string }

func (e *TakenError) Error() string        { return ErrTaken.Error() }
func (e *TakenError) Is(target error) bool { return target == ErrTaken }

// LimitError says how much the channel takes and how much there was: letters
// or bytes.
type LimitError struct {
	Channel  inbox.Channel
	Max, Has int64
	what     error
}

func (e *LimitError) Error() string        { return e.what.Error() }
func (e *LimitError) Is(target error) bool { return target == e.what }

// Hands is a person in Chatwoot (*chatwoot.Client).
type Hands interface {
	InboxChat(ctx context.Context, account, chat int64) (inbox.Chat, error)
	OpenChat(ctx context.Context, account, chat int64) error
	CloseChat(ctx context.Context, account, chat int64) error
	TakeChat(ctx context.Context, account, chat, user int64) error
	GiveToBot(ctx context.Context, account, chat, bot int64) error
	InboxBot(ctx context.Context, account, inbox int64) (int64, error)
	Post(ctx context.Context, account, chat int64, m chatwoot.Outgoing) error
}

// Who is the person acting in a business.
type Who struct {
	Person, Account int64
	Limited         bool // client staff: only the chats inbox.Chat.MaySee allows
	// Hands is the person in Chatwoot and their user there. again: Chatwoot did
	// not take the last ones.
	Hands func(ctx context.Context, again bool) (Hands, int64, error)
	// Still reads the person's session again, just before something is written.
	Still func(ctx context.Context) error
}

// Kind is what a message is. There is no default: a note must never go out.
type Kind string

// The kinds.
const (
	Reply Kind = "reply"
	Note  Kind = "note"
)

// Message is what somebody sends. Form is the random part of the form it was
// written in (inbox.SendKey).
type Message struct {
	Kind Kind
	Form string
	Text string
	File *File // nil for none
}

// File is a whole file, received before Chatwoot is asked for anything.
type File struct {
	Name, Type string
	Size       int64
	Sum        string // names the bytes, for sending once
	Body       io.Reader
}

// Sends remembers which messages were sent (inbox.Postgres).
type Sends interface {
	SendStateOf(ctx context.Context, key [32]byte) (inbox.SendState, error)
	BeginSend(ctx context.Context, key [32]byte) (inbox.SendState, error)
	EndSend(ctx context.Context, key [32]byte, state inbox.SendState) error
}

const (
	lockWait = 15 * time.Second // longer than one text takes
	endLimit = 5 * time.Second
	// How long an action waits for its turn. A file may have to wait for
	// another one that is on its way.
	turnWait = 15 * time.Second
	fileWait = time.Minute
)

// Desk is ready with Sends set.
type Desk struct {
	Sends Sends
	// Turns shares Chatwoot's threads; nil for no limit.
	Turns  *turns.Pool
	Logger *slog.Logger // nil for the default one

	mu    sync.Mutex
	locks map[place]*lock
}

type place struct{ account, chat int64 }

type lock struct {
	turn chan struct{}
	n    int // who has it or waits for it
}

// lock waits for a chat's turn. It holds in this process; across processes the
// second look and the stored sends do.
func (d *Desk) lock(ctx context.Context, p place) (unlock func(), err error) {
	d.mu.Lock()
	if d.locks == nil {
		d.locks = map[place]*lock{}
	}
	l := d.locks[p]
	if l == nil {
		l = &lock{turn: make(chan struct{}, 1)}
		d.locks[p] = l
	}
	l.n++
	d.mu.Unlock()
	left := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if l.n--; l.n == 0 {
			delete(d.locks, p)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	select {
	case l.turn <- struct{}{}:
		return func() { <-l.turn; left() }, nil
	case <-ctx.Done():
		left()
		return nil, ErrBusy
	}
}

// visit is one person at one chat.
type visit struct {
	who   Who
	id    int64
	hands Hands
	me    int64
	chat  inbox.Chat // as Chatwoot had it at the last look
	wrote bool       // Chatwoot was asked to change something
}

// visit has the chat to itself: the caller holds its lock. do gets the context
// that has the turn.
func (d *Desk) visit(ctx context.Context, w Who, chat int64, class turns.Class, do func(context.Context, *visit) error) (*visit, error) {
	v := &visit{who: w, id: chat}
	wait := turnWait
	if class == turns.Upload {
		wait = fileWait
	}
	ctx = turns.WithPerson(turns.InBusiness(ctx, w.Account), w.Person)
	come := func(again bool) (in context.Context, leave func(), err error) {
		// Without a turn: this can wait for another one who sets the person up in
		// Chatwoot, and who needs turns for it.
		if v.hands, v.me, err = w.Hands(ctx, again); err != nil {
			return ctx, func() {}, err
		}
		if in, leave, err = d.Turns.Enter(ctx, class, wait); err != nil {
			return in, leave, err
		}
		return in, leave, v.look(in)
	}
	in, leave, err := come(false)
	if chatwoot.Why(err) == chatwoot.NotAllowed {
		leave()
		in, leave, err = come(true)
	}
	defer leave()
	if err != nil {
		return v, err
	}
	if w.Limited && !v.chat.MaySee(v.me) {
		return v, inbox.ErrNotFound
	}
	return v, do(in, v)
}

func (v *visit) look(ctx context.Context) (err error) {
	v.chat, err = v.hands.InboxChat(ctx, v.who.Account, v.id)
	return err
}

// write is the only way to Chatwoot for a change.
func (v *visit) write(ctx context.Context, change func() error) error {
	if err := v.who.Still(ctx); err != nil {
		return err
	}
	v.wrote = true
	return change()
}

// unsure reports that Chatwoot may have done what it did not confirm.
func (v *visit) unsure(err error) bool { return v.wrote && chatwoot.Unsure(err) }

// settled looks at what a change came to.
func (v *visit) settled(ctx context.Context, err error, as func() bool) error {
	if err != nil && !v.unsure(err) {
		return err
	}
	if v.look(ctx) != nil {
		if err == nil { // Chatwoot said yes
			return nil
		}
		return ErrUnsure
	}
	switch {
	case as():
		return nil
	case err != nil:
		return ErrUnsure
	}
	return v.inTheWay()
}

// inTheWay is why the person does not have the chat.
func (v *visit) inTheWay() error {
	switch v.chat.Status {
	case inbox.Pending:
		return ErrBot
	case inbox.Resolved:
		return ErrClosed
	case inbox.Snoozed:
		return ErrOnHold
	}
	return v.taken()
}

func (v *visit) taken() error {
	if v.chat.AssigneeID == 0 {
		return ErrNobody
	}
	return &TakenError{By: v.chat.Assignee}
}

func (d *Desk) alone(ctx context.Context, w Who, chat int64, do func(context.Context, *visit) error) error {
	unlock, err := d.lock(ctx, place{w.Account, chat})
	if err != nil {
		return err
	}
	defer unlock()
	_, err = d.visit(ctx, w, chat, turns.Reply, do)
	return err
}

// Take gives the chat to the person. from is its inbox.Chat.Holder on the page
// they looked at: a colleague who has it since then keeps it, while one whom
// they saw there is relieved on purpose.
func (d *Desk) Take(ctx context.Context, w Who, chat int64, from string) error {
	return d.alone(ctx, w, chat, func(ctx context.Context, v *visit) error {
		if v.chat.Has(v.me) {
			return nil
		}
		if err := v.changedSince(from); err != nil {
			return err
		}
		err := v.write(ctx, func() error { return v.take(ctx) })
		return v.settled(ctx, err, func() bool { return v.chat.Has(v.me) })
	})
}

func (v *visit) changedSince(from string) error {
	switch now := v.chat.Holder(); {
	case now == from:
		return nil
	case v.chat.Status == inbox.Resolved:
		return ErrClosed
	case v.chat.Status == inbox.Open && v.chat.AssigneeID != 0:
		return v.taken()
	}
	return nil // the bot or nobody: there is nobody to ask
}

func (v *visit) take(ctx context.Context) error {
	if v.chat.Status != inbox.Open {
		// Opening also makes the person its assignee and ends the bot's turn.
		return v.hands.OpenChat(ctx, v.who.Account, v.id)
	}
	return v.hands.TakeChat(ctx, v.who.Account, v.id, v.me)
}

// Give hands the chat to the inbox's bot. It answers from the customer's next
// message. A pending chat without the bot as its assignee would be answered
// too, but stay in the person's own list.
func (d *Desk) Give(ctx context.Context, w Who, chat int64) error {
	return d.alone(ctx, w, chat, func(ctx context.Context, v *visit) error {
		if v.chat.Status == inbox.Pending {
			return nil
		}
		if !v.chat.MayGive(v.me) {
			return v.inTheWay()
		}
		bot, err := v.hands.InboxBot(ctx, w.Account, v.chat.InboxID)
		if err != nil {
			return err
		}
		if bot == 0 {
			return ErrNoBot
		}
		err = v.write(ctx, func() error { return v.hands.GiveToBot(ctx, w.Account, chat, bot) })
		return v.settled(ctx, err, func() bool { return v.chat.Status == inbox.Pending })
	})
}

// Close resolves the chat.
func (d *Desk) Close(ctx context.Context, w Who, chat int64) error {
	return d.alone(ctx, w, chat, func(ctx context.Context, v *visit) error {
		if v.chat.Status == inbox.Resolved {
			return nil
		}
		if !v.chat.MayClose(v.me) {
			return v.taken()
		}
		err := v.write(ctx, func() error { return v.hands.CloseChat(ctx, w.Account, chat) })
		return v.settled(ctx, err, func() bool { return v.chat.Status == inbox.Resolved })
	})
}

// Send writes a reply or a note, once for the same form and words. An error
// other than ErrUnsure and ErrAlready means that nothing was sent.
func (d *Desk) Send(ctx context.Context, w Who, chat int64, m Message) error {
	if err := m.check(); err != nil {
		return err
	}
	key := m.key(w, chat)
	unlock, err := d.lock(ctx, place{w.Account, chat})
	if err != nil {
		return d.whileBusy(ctx, key, err)
	}
	defer unlock()
	state, err := d.Sends.BeginSend(ctx, key)
	switch {
	case err != nil:
		return err
	case state == inbox.Sent:
		return ErrAlready
	case state != inbox.ToSend: // another process, or one that died at it
		return ErrUnsure
	}
	class := turns.Reply
	if m.File != nil {
		class = turns.Upload
	}
	v, err := d.visit(ctx, w, chat, class, func(ctx context.Context, v *visit) error { return v.send(ctx, m) })
	state = inbox.NotSent
	switch {
	case err == nil:
		state = inbox.Sent
	case v.unsure(err):
		state, err = inbox.MaybeSent, errors.Join(ErrUnsure, err)
	}
	ending, cancel := context.WithTimeout(context.WithoutCancel(ctx), endLimit)
	defer cancel()
	// A row that cannot be changed reads as unsure later, which sends nothing.
	if failed := d.Sends.EndSend(ending, key, state); failed != nil {
		cmp.Or(d.Logger, slog.Default()).Error("inbox: how a message went was not kept",
			"user_id", w.Person, "account_id", w.Account, "conversation_id", chat, "error", failed)
	}
	return err
}

// whileBusy is what to say when the chat did not become free: the message may be
// on its way from the same form, and then "nothing was sent" is not true.
func (d *Desk) whileBusy(ctx context.Context, key [32]byte, busy error) error {
	switch state, err := d.Sends.SendStateOf(ctx, key); {
	case err != nil:
		return errors.Join(ErrUnsure, err)
	case state == inbox.Sent:
		return ErrAlready
	case state != inbox.ToSend:
		return ErrUnsure
	}
	return busy
}

func (m Message) check() error {
	switch {
	case m.Kind != Reply && m.Kind != Note:
		return ErrKind
	case m.File != nil && m.File.Size == 0:
		return ErrEmptyFile
	case m.Text == "" && m.File == nil:
		return ErrEmpty
	case liquid.Has(m.Text):
		return ErrTemplate
	}
	return nil
}

func (m Message) key(w Who, chat int64) [32]byte {
	parts := []string{string(m.Kind), m.Form, m.Text}
	if m.File != nil {
		parts = append(parts, m.File.Name, m.File.Sum)
	}
	return inbox.SendKey(w.Person, w.Account, chat, parts...)
}

func (v *visit) send(ctx context.Context, m Message) error {
	ch := v.chat.Channel
	longest := inbox.MaxNote()
	if m.Kind == Reply {
		if !v.chat.MayReply(v.me) {
			return v.inTheWay()
		}
		if v.chat.TooLate {
			return ErrTooLate
		}
		longest = inbox.MaxTextFor(ch)
	}
	out := chatwoot.Outgoing{Text: m.Text, Private: m.Kind == Note}
	if n := inbox.TextLength(m.Text); n > longest {
		return &LimitError{Channel: ch, Max: int64(longest), Has: int64(n), what: ErrTooLong}
	}
	if m.File != nil {
		if most := inbox.MaxFileFor(ch); m.File.Size > most {
			return &LimitError{Channel: ch, Max: most, Has: m.File.Size, what: ErrFileTooBig}
		}
		out.File = &chatwoot.OutgoingFile{Name: m.File.Name, Type: m.File.Type, Size: m.File.Size, Body: m.File.Body}
	}
	return v.write(ctx, func() error { return v.hands.Post(ctx, v.who.Account, v.id, out) })
}
