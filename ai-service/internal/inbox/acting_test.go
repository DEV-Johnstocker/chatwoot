package inbox

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Who has a chat, what each channel takes, and a message that is sent once.
// Issue: DEV-Johnstocker/chatwoot#1

func TestHolder(t *testing.T) {
	for want, c := range map[string]Chat{
		"bot": {Status: Pending}, "closed": {Status: Resolved, AssigneeID: 70}, "hold": {Status: Snoozed, AssigneeID: 70},
		"nobody": {Status: Open}, "70": {Status: Open, AssigneeID: 70},
		// A colleague was assigned in Chatwoot while the bot still answers.
		"": {},
	} {
		if got := c.Holder(); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
	if (Chat{Status: Pending, AssigneeID: 70}).Holder() != "bot" {
		t.Error("a pending chat is the bot's, whoever is assigned")
	}
}

func TestChat_WhoMayDoWhat(t *testing.T) {
	const me = 70
	for name, c := range map[string]struct {
		chat                Chat
		reply, give, closed bool
	}{
		"mine":        {Chat{Status: Open, AssigneeID: me}, true, true, true},
		"the bot's":   {Chat{Status: Pending}, false, false, true},
		"bot, mine":   {Chat{Status: Pending, AssigneeID: me}, false, false, true},
		"nobody's":    {Chat{Status: Open}, false, false, true},
		"colleague's": {Chat{Status: Open, AssigneeID: 71}, false, false, false},
		"closed":      {Chat{Status: Resolved, AssigneeID: me}, false, false, false},
		"on hold":     {Chat{Status: Snoozed, AssigneeID: me}, false, false, true},
	} {
		if c.chat.MayReply(me) != c.reply || c.chat.MayGive(me) != c.give || c.chat.MayClose(me) != c.closed {
			t.Errorf("%s: reply %v, give %v, close %v", name, c.chat.MayReply(me), c.chat.MayGive(me), c.chat.MayClose(me))
		}
	}
	if (Chat{Status: Open}).MayReply(0) || (Chat{Status: Open}).MayGive(0) {
		t.Error("somebody without a Chatwoot user has nobody's chat")
	}
}

func TestTextLength_IsWhatChannelsCount(t *testing.T) {
	for text, want := range map[string]int{"abc": 3, "น้ำ": 3, "😀": 2, "": 0} {
		if got := TextLength(text); got != want {
			t.Errorf("%q: %d, want %d", text, got, want)
		}
	}
	if MaxTextFor(Messenger) != 2000 || MaxTextFor(Instagram) != 1000 || MaxTextFor(Channel("new")) != 10000 || MaxFileFor(TikTok) >= MaxFileFor(LINE) {
		t.Error("limits")
	}
}

func TestNow_IsNeverKept(t *testing.T) {
	// Arrange
	src := sample()
	s := service(src)
	ctx := context.Background()
	_, _ = s.Chat(ctx, 3, 5)

	// Act: a colleague takes the chat a moment later.
	src.chats[4].Status, src.chats[4].AssigneeID = Open, 71
	now, err := s.Now(ctx, 3, 5)
	kept, _ := s.Chat(ctx, 3, 5)
	_, missing := s.Now(ctx, 4, 5)

	// Assert
	if err != nil || now.AssigneeID != 71 || kept.AssigneeID != 0 || !errors.Is(missing, ErrNotFound) {
		t.Fatalf("now %+v %v, kept %+v, other business %v", now, err, kept, missing)
	}
}

func TestForget_OnlyThatBusiness(t *testing.T) {
	// Arrange
	src := sample()
	src.msgs = map[int64][]Message{1: {{ID: 9}}}
	s := service(src)
	ctx := context.Background()
	read := func() {
		for _, acct := range []int64{3, 4} {
			_, _ = s.Chat(ctx, acct, 1)
			_, _ = s.Thread(ctx, acct, 1, 0)
			_, _ = s.List(ctx, acct, Filter{View: Needs})
			_, _ = s.List(ctx, acct, Filter{View: All})
		}
	}
	read()
	before := src.total()

	// Act
	s.Forget(3, 1)
	read()

	// Assert
	if got := src.total() - before; got != 4 {
		t.Fatalf("%d questions again, want the 4 of business 3", got)
	}
}

func TestSends_Once(t *testing.T) {
	// Arrange
	db := testDB(t)
	ctx := context.Background()
	key := SendKey(1, 3, 42, "reply", "once-"+t.Name()+time.Now().String(), "hello")
	other := SendKey(1, 3, 42, "note", "x", "hello")

	// Act
	first, err := db.BeginSend(ctx, key)
	second, err2 := db.BeginSend(ctx, key)
	errEnd := db.EndSend(ctx, key, Sent)
	third, err3 := db.BeginSend(ctx, key)

	// Assert
	if first != ToSend || second != Sending || third != Sent || errors.Join(err, err2, errEnd, err3) != nil || key == other {
		t.Fatalf("%v %v %v, errors %v", first, second, third, errors.Join(err, err2, errEnd, err3))
	}
}

func TestSends_WhatWasNotSentMayBeSentAgain(t *testing.T) {
	// Arrange
	db := testDB(t)
	ctx := context.Background()
	key := SendKey(1, 3, 42, "reply", time.Now().String(), "refused")
	unsure := SendKey(1, 3, 42, "reply", time.Now().String(), "unsure")
	died := SendKey(1, 3, 42, "reply", time.Now().String(), "died")
	for _, k := range [][32]byte{key, unsure, died} {
		if s, err := db.BeginSend(ctx, k); s != ToSend || err != nil {
			t.Fatal(s, err)
		}
	}

	// Act: one is refused, one got no answer, and one's process died.
	err := errors.Join(db.EndSend(ctx, key, NotSent), db.EndSend(ctx, unsure, MaybeSent))
	again, errAgain := db.BeginSend(ctx, key)
	stillUnsure, errUnsure := db.BeginSend(ctx, unsure)
	afterDeath, errDied := db.BeginSend(ctx, died)

	// Assert
	if errors.Join(err, errAgain, errUnsure, errDied) != nil || again != ToSend || stillUnsure != MaybeSent || afterDeath != Sending {
		t.Fatalf("%v %v %v, errors %v", again, stillUnsure, afterDeath, errors.Join(err, errAgain, errUnsure, errDied))
	}
}

func TestSends_AreForgottenAfterMonths(t *testing.T) {
	// Arrange
	db := testDB(t)
	ctx := context.Background()
	old, recent := SendKey(1, 3, 42, "reply", time.Now().String(), "old"), SendKey(1, 3, 42, "reply", time.Now().String(), "recent")
	for k, days := range map[[32]byte]int{old: 91, recent: 89} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO pronto_inbox_sends (key, state, created_at) VALUES ($1, 'sent', now() - make_interval(days => $2))", k[:], days); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	_, err := db.BeginSend(ctx, SendKey(1, 3, 42, "reply", time.Now().String(), "new"))

	// Assert
	var left int
	if err2 := db.Pool.QueryRow(ctx, "SELECT count(*) FROM pronto_inbox_sends WHERE key = ANY($1)", [][]byte{old[:], recent[:]}).Scan(&left); err2 != nil || err != nil || left != 1 {
		t.Fatalf("%d left, %v %v", left, err, err2)
	}
}

// Tidying up is no reason to stop somebody's message.
func TestSends_CleaningUpMayFail(t *testing.T) {
	// Arrange: an old row that cannot be deleted.
	db := testDB(t)
	ctx := context.Background()
	var log bytes.Buffer
	db.Logger = slog.New(slog.NewTextHandler(&log, nil))
	old := SendKey(1, 3, 42, "reply", time.Now().String(), "old")
	run := func(sql string, args ...any) {
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO pronto_inbox_sends (key, state, created_at) VALUES ($1, 'sent', now() - interval '91 days')", old[:])
	run("CREATE FUNCTION no_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'locked'; END $$")
	run("CREATE TRIGGER no_delete BEFORE DELETE ON pronto_inbox_sends FOR EACH ROW EXECUTE FUNCTION no_delete()")
	t.Cleanup(func() { run("DROP FUNCTION no_delete CASCADE") })

	// Act
	state, err := db.BeginSend(ctx, SendKey(1, 3, 42, "reply", time.Now().String(), "new"))

	// Assert
	if state != ToSend || err != nil || !strings.Contains(log.String(), "locked") {
		t.Fatalf("%v %v, log %q", state, err, log.String())
	}
}

func TestSends_Lookup(t *testing.T) {
	// Arrange
	db := testDB(t)
	ctx := context.Background()
	key := SendKey(1, 3, 42, "reply", time.Now().String(), "looked up")

	// Act: looking begins nothing.
	before, err := db.SendStateOf(ctx, key)
	begun, err2 := db.BeginSend(ctx, key)
	during, err3 := db.SendStateOf(ctx, key)
	err4 := db.EndSend(ctx, key, Sent)
	after, err5 := db.SendStateOf(ctx, key)

	// Assert
	if errors.Join(err, err2, err3, err4, err5) != nil || before != ToSend || begun != ToSend || during != Sending || after != Sent {
		t.Fatalf("%v %v %v %v, %v", before, begun, during, after, errors.Join(err, err2, err3, err4, err5))
	}
}

func TestSendKey_EveryPartCounts(t *testing.T) {
	a := SendKey(1, 3, 42, "reply", "id", "ab", "c")
	for name, b := range map[string][32]byte{
		"person": SendKey(2, 3, 42, "reply", "id", "ab", "c"), "business": SendKey(1, 4, 42, "reply", "id", "ab", "c"), "chat": SendKey(1, 3, 43, "reply", "id", "ab", "c"),
		"kind": SendKey(1, 3, 42, "note", "id", "ab", "c"), "form": SendKey(1, 3, 42, "reply", "ie", "ab", "c"), "where a part ends": SendKey(1, 3, 42, "reply", "id", "a", "bc"),
	} {
		if a == b {
			t.Error(name)
		}
	}
	if a != SendKey(1, 3, 42, "reply", "id", strings.Clone("ab"), "c") {
		t.Error("the same message has two keys")
	}
}
