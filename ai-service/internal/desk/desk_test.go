package desk

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

const me, nok = int64(80), int64(70)

// room is a Chatwoot with one chat. wrote is everything it was asked to change.
type room struct {
	mu    sync.Mutex
	chat  inbox.Chat
	bot   int64
	wrote []string
	// err answers the writes; done says whether they happen all the same.
	err   error
	done  bool
	deny  int // so many reads are refused with 401
	after func(*room)
	slow  time.Duration
}

func (r *room) InboxChat(_ context.Context, acct, id int64) (inbox.Chat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deny > 0 {
		r.deny--
		return inbox.Chat{}, &chatwoot.APIError{Status: http.StatusUnauthorized}
	}
	if acct != r.chat.AccountID || id != r.chat.ID {
		return inbox.Chat{}, inbox.ErrNotFound
	}
	return r.chat, nil
}

func (r *room) write(what string, change func()) error {
	time.Sleep(r.slow)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wrote = append(r.wrote, what)
	if r.err == nil || r.done {
		change()
	}
	if r.after != nil {
		r.after(r)
	}
	return r.err
}

func (r *room) OpenChat(context.Context, int64, int64) error {
	return r.write("open", func() { r.chat.Status, r.chat.AssigneeID = inbox.Open, me })
}
func (r *room) CloseChat(context.Context, int64, int64) error {
	return r.write("close", func() { r.chat.Status = inbox.Resolved })
}
func (r *room) TakeChat(_ context.Context, _, _, user int64) error {
	return r.write("take", func() { r.chat.AssigneeID = user })
}
func (r *room) GiveToBot(context.Context, int64, int64, int64) error {
	return r.write("give", func() { r.chat.Status, r.chat.AssigneeID = inbox.Pending, 0 })
}
func (r *room) InboxBot(context.Context, int64, int64) (int64, error) { return r.bot, nil }
func (r *room) Post(_ context.Context, _, _ int64, m chatwoot.Outgoing) error {
	kind := "reply "
	if m.Private {
		kind = "note "
	}
	return r.write(kind+m.Text, func() {})
}

// sends is the store of inbox.Postgres in memory.
type sends struct {
	mu  sync.Mutex
	m   map[[32]byte]inbox.SendState
	err error
	// endErr answers EndSend, which then notes nothing.
	endErr error
}

func (s *sends) SendStateOf(_ context.Context, k [32]byte) (inbox.SendState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", s.err
	}
	return cmp.Or(s.m[k], inbox.ToSend), nil
}

func (s *sends) BeginSend(_ context.Context, k [32]byte) (inbox.SendState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", s.err
	}
	if st, ok := s.m[k]; ok {
		return st, nil
	}
	s.m[k] = inbox.Sending
	return inbox.ToSend, nil
}

func (s *sends) EndSend(_ context.Context, k [32]byte, st inbox.SendState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.endErr != nil {
		return s.endErr
	}
	if s.m[k] = st; st == inbox.NotSent {
		delete(s.m, k)
	}
	return nil
}

func setup(c inbox.Chat) (*room, *Desk, Who) {
	c.AccountID, c.ID, c.InboxID, c.Channel = 3, 42, 31, inbox.Messenger
	r := &room{chat: c, bot: 9}
	return r, &Desk{Sends: &sends{m: map[[32]byte]inbox.SendState{}}}, Who{Person: 1, Account: 3,
		Hands: func(context.Context, bool) (Hands, int64, error) { return r, me, nil },
		Still: func(context.Context) error { return nil }}
}

var (
	bots    = inbox.Chat{Status: inbox.Pending}
	nobodys = inbox.Chat{Status: inbox.Open}
	mine    = inbox.Chat{Status: inbox.Open, AssigneeID: me}
	noks    = inbox.Chat{Status: inbox.Open, AssigneeID: nok, Assignee: "Nok"}
	closed  = inbox.Chat{Status: inbox.Resolved}
	held    = inbox.Chat{Status: inbox.Snoozed, AssigneeID: nok, Assignee: "Nok"}
)

func reply(text string) Message { return Message{Kind: Reply, Form: "form", Text: text} }

func TestTake(t *testing.T) {
	for name, c := range map[string]struct {
		chat  inbox.Chat
		from  string
		wrote []string
		err   error
	}{
		"from the bot":                    {bots, "bot", []string{"open"}, nil},
		"nobody has it":                   {nobodys, "nobody", []string{"take"}, nil},
		"on purpose from a colleague":     {noks, "70", []string{"take"}, nil},
		"a closed one is opened again":    {closed, "closed", []string{"open"}, nil},
		"on hold":                         {held, "hold", []string{"open"}, nil},
		"mine already":                    {mine, "bot", nil, nil},
		"the bot gave it up meanwhile":    {nobodys, "bot", []string{"take"}, nil},
		"a colleague was faster":          {noks, "bot", nil, ErrTaken},
		"another colleague than was seen": {noks, "71", nil, ErrTaken},
		"closed meanwhile":                {closed, "bot", nil, ErrClosed},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			r, d, who := setup(c.chat)

			// Act
			err := d.Take(context.Background(), who, 42, c.from)

			// Assert
			if !errors.Is(err, c.err) || !slices.Equal(r.wrote, c.wrote) || err == nil && !r.chat.Has(me) {
				t.Fatalf("%v, wrote %v, chat %+v", err, r.wrote, r.chat)
			}
			var taken *TakenError
			if errors.Is(err, ErrTaken) && (!errors.As(err, &taken) || taken.By != "Nok") {
				t.Fatalf("does not say who has it: %v", err)
			}
		})
	}
}

// What Chatwoot has afterwards counts, not what it answered.
func TestTake_LooksAgain(t *testing.T) {
	lost := errors.New("the connection was lost")
	for name, c := range map[string]struct {
		done  bool
		err   error
		after func(*room)
		want  error
	}{
		"no answer, but done":     {true, lost, nil, nil},
		"no answer, not done":     {false, lost, nil, ErrUnsure},
		"refused":                 {false, &chatwoot.APIError{Status: 404}, nil, nil},
		"failed on the way":       {false, &chatwoot.APIError{Status: 422}, nil, ErrUnsure},
		"a colleague right after": {true, nil, func(r *room) { r.chat.AssigneeID, r.chat.Assignee = nok, "Nok" }, ErrTaken},
	} {
		// Arrange
		r, d, who := setup(nobodys)
		r.err, r.done, r.after = c.err, c.done, c.after

		// Act
		err := d.Take(context.Background(), who, 42, "nobody")

		// Assert
		if name == "refused" {
			if err == nil || errors.Is(err, ErrUnsure) {
				t.Errorf("%s: %v", name, err)
			}
		} else if !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTake_TwoPeopleAtOnce(t *testing.T) {
	// Arrange: the same chat, two people who both saw the bot in it.
	r, d, who := setup(bots)
	r.slow = 20 * time.Millisecond
	other := who
	other.Hands = func(context.Context, bool) (Hands, int64, error) { return r, nok, nil }
	r.chat.Assignee = "Mali"

	// Act
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, w := range []Who{who, who} {
		if i == 1 {
			w = other
		}
		wg.Go(func() {
			time.Sleep(time.Duration(i) * 5 * time.Millisecond)
			errs[i] = d.Take(context.Background(), w, 42, "bot")
		})
	}
	wg.Wait()

	// Assert
	if errs[0] != nil || !errors.Is(errs[1], ErrTaken) || !slices.Equal(r.wrote, []string{"open"}) {
		t.Fatalf("%v, wrote %v", errs, r.wrote)
	}
}

func TestGiveAndClose(t *testing.T) {
	give := func(d *Desk, w Who) error { return d.Give(context.Background(), w, 42) }
	shut := func(d *Desk, w Who) error { return d.Close(context.Background(), w, 42) }
	for name, c := range map[string]struct {
		act   func(*Desk, Who) error
		chat  inbox.Chat
		wrote []string
		err   error
	}{
		"give mine":             {give, mine, []string{"give"}, nil},
		"give, the bot has it":  {give, bots, nil, nil},
		"give nobody's":         {give, nobodys, nil, ErrNobody},
		"give a colleague's":    {give, noks, nil, ErrTaken},
		"give a closed one":     {give, closed, nil, ErrClosed},
		"close mine":            {shut, mine, []string{"close"}, nil},
		"close the bot's":       {shut, bots, []string{"close"}, nil},
		"close nobody's":        {shut, nobodys, []string{"close"}, nil},
		"close a colleague's":   {shut, noks, nil, ErrTaken},
		"close what is closed":  {shut, closed, nil, nil},
		"close what Nok paused": {shut, held, nil, ErrTaken},
	} {
		// Arrange
		r, d, who := setup(c.chat)

		// Act
		err := c.act(d, who)

		// Assert
		if !errors.Is(err, c.err) || !slices.Equal(r.wrote, c.wrote) {
			t.Errorf("%s: %v, wrote %v", name, err, r.wrote)
		}
	}
}

func TestGive_WithoutABot(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	r.bot = 0

	// Act
	err := d.Give(context.Background(), who, 42)

	// Assert
	if !errors.Is(err, ErrNoBot) || len(r.wrote) != 0 {
		t.Fatalf("%v, wrote %v", err, r.wrote)
	}
}

func TestSend_WhoMayWrite(t *testing.T) {
	late := mine
	late.TooLate = true
	for name, c := range map[string]struct {
		chat       inbox.Chat
		reply, not error
	}{
		"mine": {mine, nil, nil}, "the bot's": {bots, ErrBot, nil}, "nobody's": {nobodys, ErrNobody, nil}, "a colleague's": {noks, ErrTaken, nil},
		"closed": {closed, ErrClosed, nil}, "on hold": {held, ErrOnHold, nil}, "too late": {late, ErrTooLate, nil},
	} {
		for kind, want := range map[Kind]error{Reply: c.reply, Note: c.not} {
			// Arrange
			r, d, who := setup(c.chat)

			// Act
			err := d.Send(context.Background(), who, 42, Message{Kind: kind, Form: "f", Text: "hello"})

			// Assert
			wrote := []string{string(kind) + " hello"}
			if want != nil {
				wrote = nil
			}
			if !errors.Is(err, want) || !slices.Equal(r.wrote, wrote) {
				t.Errorf("%s, %s: %v, wrote %v", name, kind, err, r.wrote)
			}
		}
	}
}

func TestSend_Limits(t *testing.T) {
	big := &File{Name: "a", Type: "a/b", Size: inbox.MaxFile + 1, Body: strings.NewReader("")}
	for name, c := range map[string]struct {
		m    Message
		want error
	}{
		"longest":            {reply(strings.Repeat("ก", 2000)), nil},
		"too long":           {reply(strings.Repeat("ก", 2001)), ErrTooLong},
		"a long note":        {Message{Kind: Note, Text: strings.Repeat("ก", 2001)}, nil},
		"too long a note":    {Message{Kind: Note, Text: strings.Repeat("ก", 10001)}, ErrTooLong},
		"nothing":            {reply(""), ErrEmpty},
		"file":               {Message{Kind: Reply, File: big}, ErrFileTooBig},
		"an empty file":      {Message{Kind: Reply, File: &File{Name: "a"}}, ErrEmptyFile},
		"no kind":            {Message{Text: "a"}, ErrKind},
		"another kind":       {Message{Kind: "Note", Text: "a"}, ErrKind},
		"both kinds in one ": {Message{Kind: "reply note", Text: "a"}, ErrKind},
	} {
		// Arrange
		r, d, who := setup(mine)

		// Act
		err := d.Send(context.Background(), who, 42, c.m)

		// Assert
		if !errors.Is(err, c.want) || (len(r.wrote) == 1) != (c.want == nil) {
			t.Errorf("%s: %v, wrote %d", name, err, len(r.wrote))
		}
	}
}

func TestSend_Once(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	r.slow = 30 * time.Millisecond
	ctx := context.Background()

	// Act: a double click, a reload, then other words from the same form.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { errs[i] = d.Send(ctx, who, 42, reply("hello")) })
	}
	wg.Wait()
	reload := d.Send(ctx, who, 42, reply("hello"))
	other := d.Send(ctx, who, 42, reply("hello again"))

	// Assert
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrAlready) || !errors.Is(reload, ErrAlready) || other != nil {
		t.Fatalf("%v, reload %v, other %v", errs, reload, other)
	}
	if !slices.Equal(r.wrote, []string{"reply hello", "reply hello again"}) {
		t.Fatalf("wrote %v", r.wrote)
	}
}

func TestSend_NoAnswerIsNeverSentAgain(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	r.err = errors.New("the connection was lost")
	ctx := context.Background()

	// Act
	first := d.Send(ctx, who, 42, reply("hello"))
	r.err = nil
	again := d.Send(ctx, who, 42, reply("hello"))

	// Assert
	if !errors.Is(first, ErrUnsure) || !errors.Is(again, ErrUnsure) || len(r.wrote) != 1 {
		t.Fatalf("%v, %v, wrote %v", first, again, r.wrote)
	}
}

// Chatwoot answers 422 for whatever goes wrong, also when it has the message.
func TestSend_AnUnknownFailureIsNotARefusal(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	r.err = &chatwoot.APIError{Status: 422, Body: "answer not shown"}

	// Act
	first := d.Send(context.Background(), who, 42, reply("hello"))
	r.err = nil
	again := d.Send(context.Background(), who, 42, reply("hello"))

	// Assert
	if !errors.Is(first, ErrUnsure) || !errors.Is(again, ErrUnsure) || len(r.wrote) != 1 {
		t.Fatalf("%v, %v, wrote %v", first, again, r.wrote)
	}
}

func TestSend_ARefusedOneCanBeSentAgain(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	r.err = &chatwoot.APIError{Status: 422, Body: "Too many messages"}
	ctx := context.Background()

	// Act
	first := d.Send(ctx, who, 42, reply("hello"))
	r.err = nil
	again := d.Send(ctx, who, 42, reply("hello"))

	// Assert
	if first == nil || errors.Is(first, ErrUnsure) || again != nil || len(r.wrote) != 2 {
		t.Fatalf("%v, %v, wrote %v", first, again, r.wrote)
	}
}

// A file can take longer than a second request waits for the chat. "Nothing was
// sent, try again" would be untrue then, and send the customer a second copy.
func TestSend_TheSameFormWhileTheFirstIsSlow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		r, d, who := setup(mine)
		r.slow = 2 * time.Minute
		file := reply("the plan")
		file.File = &File{Name: "plan.pdf", Type: "a/b", Size: 1, Sum: "s", Body: strings.NewReader("a")}
		first := make(chan error, 1)
		go func() { first <- d.Send(context.Background(), who, 42, file) }()
		time.Sleep(time.Second)

		// Act: the same form, another message, and the same form when the store is away.
		again := d.Send(context.Background(), who, 42, file)
		other := d.Send(context.Background(), who, 42, reply("other words"))
		store := d.Sends.(*sends)
		store.mu.Lock()
		store.err = errors.New("database away")
		store.mu.Unlock()
		away := d.Send(context.Background(), who, 42, file)

		// Assert
		if !errors.Is(again, ErrUnsure) || !errors.Is(other, ErrBusy) || !errors.Is(away, ErrUnsure) {
			t.Errorf("again %v, other %v, away %v", again, other, away)
		}
		if err := <-first; err != nil || !slices.Equal(r.wrote, []string{"reply the plan"}) {
			t.Errorf("first %v, wrote %q", err, r.wrote)
		}
	})
}

func TestSend_ANoteThatIsNotKeptIsLogged(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	var log bytes.Buffer
	d.Logger = slog.New(slog.NewTextHandler(&log, nil))
	d.Sends = &sends{m: map[[32]byte]inbox.SendState{}, endErr: errors.New("database away")}

	// Act
	err := d.Send(context.Background(), who, 42, reply("secret words"))

	// Assert: it was sent, and the log has ids only.
	got := log.String()
	if err != nil || len(r.wrote) != 1 || !strings.Contains(got, "database away") || strings.Contains(got, "secret") ||
		!strings.Contains(got, "user_id=1") || !strings.Contains(got, "account_id=3") || !strings.Contains(got, "conversation_id=42") {
		t.Fatalf("%v, log %q", err, got)
	}
}

// Every way in, for somebody who may not: nothing is written.
func TestNothingIsWrittenForWhoMayNot(t *testing.T) {
	gone := errors.New("the session has ended")
	acts := map[string]func(*Desk, Who, int64) error{
		"take":  func(d *Desk, w Who, chat int64) error { return d.Take(context.Background(), w, chat, "nobody") },
		"give":  func(d *Desk, w Who, chat int64) error { return d.Give(context.Background(), w, chat) },
		"close": func(d *Desk, w Who, chat int64) error { return d.Close(context.Background(), w, chat) },
		"reply": func(d *Desk, w Who, chat int64) error { return d.Send(context.Background(), w, chat, reply("a")) },
		"note": func(d *Desk, w Who, chat int64) error {
			return d.Send(context.Background(), w, chat, Message{Kind: Note, Text: "a"})
		},
	}
	for name, act := range acts {
		start := mine
		if name == "take" {
			start = nobodys
		}
		for why, c := range map[string]struct {
			change func(*room, *Who)
			want   error
		}{
			"the session ended while the page was open": {func(_ *room, w *Who) { w.Still = func(context.Context) error { return gone } }, gone},
			"no Chatwoot user": {func(_ *room, w *Who) {
				w.Hands = func(context.Context, bool) (Hands, int64, error) { return nil, 0, gone }
			}, gone},
			"a chat of another business": {func(_ *room, w *Who) { w.Account = 4 }, inbox.ErrNotFound},
			"staff, and the bot has it":  {func(r *room, w *Who) { w.Limited, r.chat.Status, r.chat.AssigneeID = true, inbox.Pending, 0 }, inbox.ErrNotFound},
		} {
			// Arrange
			r, d, who := setup(start)
			c.change(r, &who)

			// Act
			err := act(d, who, 42)

			// Assert
			if !errors.Is(err, c.want) || errors.Is(err, ErrUnsure) || len(r.wrote) != 0 {
				t.Errorf("%s, %s: %v, wrote %v", name, why, err, r.wrote)
			}
		}
	}
}

// The token Pronto remembers can have been replaced: asked for once more.
func TestHands_AskedAgainOnce(t *testing.T) {
	for deny, ok := range map[int]bool{1: true, 2: false} {
		// Arrange
		r, d, who := setup(mine)
		r.deny = deny
		var again []bool
		who.Hands = func(_ context.Context, a bool) (Hands, int64, error) { again = append(again, a); return r, me, nil }

		// Act
		err := d.Send(context.Background(), who, 42, reply("a"))

		// Assert
		if (err == nil) != ok || !slices.Equal(again, []bool{false, true}) || (len(r.wrote) == 1) != ok {
			t.Errorf("%d: %v, asked %v, wrote %v", deny, err, again, r.wrote)
		}
	}
}

// Setting somebody up in Chatwoot can wait long for another one who does it, and
// that one needs turns too.
func TestHands_AreWaitedForWithoutATurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange: all the pool has is free, and Chatwoot refuses the first hands.
		r, d, w := setup(mine)
		d.Turns, r.deny = turns.New(3), 1
		var free []bool
		w.Hands = func(ctx context.Context, _ bool) (Hands, int64, error) {
			var leave []func()
			ok := true
			for range 2 {
				_, l, err := d.Turns.Enter(context.Background(), turns.Reply, time.Second)
				leave, ok = append(leave, l), ok && err == nil
			}
			for _, l := range leave {
				l()
			}
			free = append(free, ok)
			return r, me, nil
		}

		// Act
		err := d.Send(context.Background(), w, 42, reply("hello"))

		// Assert
		if err != nil || !slices.Equal(free, []bool{true, true}) || len(r.wrote) != 1 {
			t.Fatalf("%v, both turns free: %v, wrote %q", err, free, r.wrote)
		}
	})
}

func TestSend_NothingWithoutTheStore(t *testing.T) {
	// Arrange
	r, d, who := setup(mine)
	d.Sends = &sends{err: errors.New("database away")}

	// Act
	err := d.Send(context.Background(), who, 42, reply("a"))

	// Assert
	if err == nil || errors.Is(err, ErrUnsure) || len(r.wrote) != 0 {
		t.Fatalf("%v, wrote %v", err, r.wrote)
	}
}

// Writing takes a turn; the place kept for it is free however busy the rest is.
func TestTurns_ReplyDoesNotWaitForTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange: a search and a queue of pages.
		r, d, w := setup(mine)
		d.Turns = turns.New(3)
		_, leave, err := d.Turns.Enter(context.Background(), turns.Slow, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		file := reply("with a file")
		file.File = &File{Name: "a.pdf", Size: 3, Body: strings.NewReader("abc")}
		sent := make(chan error, 1)

		// Act
		go func() { sent <- d.Send(context.Background(), w, 42, file) }()
		synctest.Wait()
		waiting := len(r.wrote)
		w2 := w
		w2.Person = 2
		other := Desk{Sends: d.Sends, Turns: d.Turns} // the same threads, as for another chat
		errReply := other.Send(context.Background(), w2, 42, reply("quick"))
		took := time.Since(began)
		leave()
		errFile := <-sent

		// Assert
		if waiting != 0 || errReply != nil || took != 0 || errFile != nil || strings.Join(r.wrote, ",") != "reply quick,reply with a file" {
			t.Fatalf("file waited: %v; reply %v after %v; file %v; wrote %q", waiting == 0, errReply, took, errFile, r.wrote)
		}
	})
}

func TestTurns_WithoutOneNothingIsWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		r, d, w := setup(mine)
		d.Turns = turns.New(3)
		var leave []func()
		for range 2 {
			_, l, err := d.Turns.Enter(context.Background(), turns.Reply, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			leave = append(leave, l)
		}

		// Act
		err := d.Send(context.Background(), w, 42, reply("hello"))
		wrote := len(r.wrote)
		leave[0]()
		again := d.Send(context.Background(), w, 42, reply("hello"))

		// Assert: it was not sent, and the same form can be sent again.
		if !errors.Is(err, turns.ErrBusy) || errors.Is(err, ErrUnsure) || wrote != 0 || again != nil || len(r.wrote) != 1 {
			t.Fatalf("%v, wrote %d; again %v, %q", err, wrote, again, r.wrote)
		}
	})
}

// Chatwoot would run it (internal/liquid), so it is not asked for anything.
func TestSend_NoTemplates(t *testing.T) {
	file := &File{Name: "a", Type: "a/b", Size: 1, Body: strings.NewReader("a")}
	for _, text := range []string{"Hi {{contact.name}}", "{% for i in (1..3) %}", "{{", "a {%", "{{{x}}}", "`{{x}}`"} {
		for name, m := range map[string]Message{"reply": {Kind: Reply, Text: text}, "note": {Kind: Note, Text: text}, "caption": {Kind: Reply, Text: text, File: file}} {
			// Arrange
			r, d, who := setup(mine)
			asked := false
			who.Hands = func(context.Context, bool) (Hands, int64, error) { asked = true; return r, me, nil }

			// Act
			err := d.Send(context.Background(), who, 42, m)

			// Assert
			if !errors.Is(err, ErrTemplate) || asked || len(r.wrote) != 0 {
				t.Errorf("%s %q: %v, asked %v, wrote %q", name, text, err, asked, r.wrote)
			}
		}
	}
	for _, text := range []string{"{name}", "{ {x}}", "50% {a} %}", "}}"} {
		// Arrange
		_, d, who := setup(mine)

		// Act
		err := d.Send(context.Background(), who, 42, reply(text))

		// Assert
		if err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}
