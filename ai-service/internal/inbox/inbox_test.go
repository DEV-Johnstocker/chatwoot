package inbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// What each view of the Inbox holds, how it is counted, and how little it asks
// of Chatwoot. Issue: DEV-Johnstocker/chatwoot#1

var noon = time.Date(2026, 12, 24, 5, 0, 0, 0, time.UTC)

func ago(min int) time.Time { return noon.Add(-time.Duration(min) * time.Minute) }

// fakeSource is a Chatwoot with the chats of a few businesses.
type fakeSource struct {
	mu    sync.Mutex
	chats []Chat
	msgs  map[int64][]Message
	calls map[string]int
	err   error
	gate  chan struct{} // when set, List waits for it
	find  func(context.Context) (Found, error)
	meta  func() error // may refuse a count
	boxes []Inbox
	words []bool // for each search, whether it looked in messages
}

func (f *fakeSource) called(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[name]++
	return f.err
}

func (f *fakeSource) total() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *fakeSource) match(acct int64, q Query) []Chat {
	var out []Chat
	for _, c := range f.chats {
		ok := c.AccountID == acct && (len(q.Statuses) == 0 || contains(q.Statuses, c.Status)) &&
			(len(q.Inboxes) == 0 || contains(q.Inboxes, c.InboxID)) && (q.Assignee == 0 || c.AssigneeID == q.Assignee) &&
			(len(q.IDs) == 0 || contains(q.IDs, c.ID))
		if ok {
			out = append(out, c)
		}
	}
	return out
}

func contains[T comparable](list []T, v T) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (f *fakeSource) List(_ context.Context, acct int64, q Query) (Page, error) {
	if f.gate != nil {
		<-f.gate
	}
	if err := f.called("list"); err != nil {
		return Page{}, err
	}
	all := f.match(acct, q)
	from := min((max(q.Page, 1)-1)*PageSize, len(all))
	return Page{Chats: all[from:min(from+PageSize, len(all))], Total: len(all)}, nil
}

func (f *fakeSource) Count(_ context.Context, acct int64, status string, inboxes []int64) (int, error) {
	if err := f.called("count"); err != nil {
		return 0, err
	}
	if f.meta != nil {
		if err := f.meta(); err != nil {
			return 0, err
		}
	}
	return len(f.match(acct, Query{Statuses: []string{status}, Inboxes: inboxes})), nil
}

func (f *fakeSource) Chat(_ context.Context, acct, id int64) (Chat, error) {
	if err := f.called("chat"); err != nil {
		return Chat{}, err
	}
	for _, c := range f.chats {
		if c.AccountID == acct && c.ID == id {
			return c, nil
		}
	}
	return Chat{}, ErrNotFound
}

func (f *fakeSource) Messages(_ context.Context, _, chat, before int64) (Thread, error) {
	if err := f.called("messages"); err != nil {
		return Thread{}, err
	}
	out := Thread{}
	for _, m := range f.msgs[chat] {
		if before == 0 || m.ID < before {
			out.Messages = append(out.Messages, m)
			if m.From != Note {
				out.Last = m.At
			}
		}
	}
	if n := len(out.Messages); n >= 20 {
		out.Messages = out.Messages[n-20:]
		out.Earlier = out.Messages[0].ID
	}
	return out, nil
}

func (f *fakeSource) Message(_ context.Context, _, chat, id int64) (Message, error) {
	if err := f.called("message"); err != nil {
		return Message{}, err
	}
	for _, m := range f.msgs[chat] {
		if m.ID == id {
			return m, nil
		}
	}
	return Message{}, ErrNotFound
}

func (f *fakeSource) Find(ctx context.Context, acct int64, _ string, words bool) (Found, error) {
	if err := f.called("find"); err != nil {
		return Found{}, err
	}
	f.mu.Lock()
	f.words = append(f.words, words)
	f.mu.Unlock()
	if f.find != nil {
		return f.find(ctx)
	}
	var out Found
	for _, c := range f.chats {
		if c.AccountID == acct {
			out.IDs = append(out.IDs, c.ID)
		}
	}
	return out, nil
}

func (f *fakeSource) Inboxes(_ context.Context, acct int64) ([]Inbox, error) {
	if err := f.called("inboxes"); err != nil {
		return nil, err
	}
	if f.boxes != nil {
		return f.boxes, nil
	}
	return []Inbox{{ID: acct*10 + 1, Channel: Messenger}, {ID: acct*10 + 2, Channel: LINE}, {ID: acct*10 + 3, Channel: Messenger}}, nil
}

// sample is business 3 with one chat of each kind, and business 4.
func sample() *fakeSource {
	return &fakeSource{chats: []Chat{
		{AccountID: 3, ID: 1, InboxID: 31, Status: Open, WaitingSince: ago(5), LastActivity: ago(1), LastIncoming: true},
		// The bot handed over: its own words are the last ones, and the customer waits.
		{AccountID: 3, ID: 2, InboxID: 32, Status: Open, WaitingSince: ago(40), LastActivity: ago(40), LastIncoming: false},
		// Opened again without a waiting time, and the customer wrote last.
		{AccountID: 3, ID: 3, InboxID: 31, Status: Open, LastActivity: ago(20), LastIncoming: true},
		{AccountID: 3, ID: 4, InboxID: 33, Status: Open, AssigneeID: 70, LastActivity: ago(9)},
		{AccountID: 3, ID: 5, InboxID: 31, Status: Pending, WaitingSince: ago(2), LastActivity: ago(2), LastIncoming: true},
		{AccountID: 3, ID: 6, InboxID: 31, Status: Resolved, LastActivity: ago(300), LastIncoming: true},
		{AccountID: 3, ID: 7, InboxID: 31, Status: Resolved, AssigneeID: 70, LastActivity: ago(301)},
		{AccountID: 4, ID: 1, InboxID: 41, Status: Open, WaitingSince: ago(500), LastIncoming: true},
	}}
}

func service(src Source) *Service {
	s := NewService(src)
	s.now = func() time.Time { return noon }
	return s
}

func ids(chats []Chat) (out []int64) {
	for _, c := range chats {
		out = append(out, c.ID)
	}
	return out
}

func TestList_WhatEachViewHolds(t *testing.T) {
	for name, c := range map[string]struct {
		f    Filter
		want []int64
	}{
		"needs a person, longest wait first": {Filter{View: Needs}, []int64{2, 3, 1}},
		"waiting for the customer":           {Filter{View: Waiting}, []int64{4}},
		"the bot is answering":               {Filter{View: Bot}, []int64{5}},
		"all open is open and pending":       {Filter{View: All}, []int64{1, 5, 4, 3, 2}},
		"mine is not the closed ones":        {Filter{View: Mine, Me: 70}, []int64{4}},
		"one channel, over its two inboxes":  {Filter{View: All, Channel: Messenger}, []int64{1, 5, 4, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := service(sample())

			// Act
			got, err := s.List(context.Background(), 3, c.f)

			// Assert
			if err != nil || fmt.Sprint(ids(got.Chats)) != fmt.Sprint(c.want) || got.Total != len(c.want) || got.More {
				t.Fatalf("got %v total %d more %v err %v, want %v", ids(got.Chats), got.Total, got.More, err, c.want)
			}
		})
	}
}

func TestMine_WithoutAUserAsksNothing(t *testing.T) {
	// Arrange
	src := sample()
	s := service(src)

	// Act
	got, err := s.List(context.Background(), 3, Filter{View: Mine})

	// Assert
	if err != nil || len(got.Chats) != 0 || src.total() != 0 {
		t.Fatalf("got %+v err %v after %d calls; every unassigned chat would have matched", got, err, src.total())
	}
}

func TestCounts_OfEveryViewAndChannel(t *testing.T) {
	// Arrange
	s := service(sample())

	// Act
	got, err := s.Counts(context.Background(), 3, 70)

	// Assert
	want := Counts{Mine: 1, Needs: 3, Bot: 1, Waiting: 1, All: 5, Channels: []ChannelCount{{Messenger, 4}, {LINE, 1}}}
	if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v err %v, want %+v", got, err, want)
	}
}

func TestCounts_SayWhenThereAreMoreThanWereRead(t *testing.T) {
	// Arrange: more open chats than are read, one more waiting than fits.
	src := &fakeSource{}
	for i := range MaxOpen + 30 {
		src.chats = append(src.chats, Chat{AccountID: 3, ID: int64(i + 1), InboxID: 31, Status: Open, WaitingSince: ago(1000 - i), LastIncoming: true})
	}
	s := service(src)

	// Act
	counts, err := s.Counts(context.Background(), 3, 0)
	needs, err2 := s.List(context.Background(), 3, Filter{View: Needs, Page: MaxOpen / PageSize})

	// Assert
	if err != nil || err2 != nil || counts.Needs != MaxOpen || !counts.More || counts.All != MaxOpen+30 {
		t.Fatalf("counts %+v, errors %v %v", counts, err, err2)
	}
	if len(needs.Chats) != PageSize || !needs.More || needs.Next {
		t.Fatalf("last page: %d chats, more %v, next %v", len(needs.Chats), needs.More, needs.Next)
	}
	if n := src.calls["list"]; n != MaxOpen/PageSize+1 { // and the bot's
		t.Fatalf("%d pages read, want %d", n, MaxOpen/PageSize+1)
	}
}

func TestService_ManyPeopleAskChatwootOnce(t *testing.T) {
	// Arrange
	src := sample()
	src.gate = make(chan struct{})
	s := service(src)
	var wg sync.WaitGroup
	var failed atomic.Int32

	// Act: twenty people open the same page at once, then once more.
	for range 20 {
		wg.Go(func() {
			if got, err := s.List(context.Background(), 3, Filter{View: Needs}); err != nil || len(got.Chats) != 3 {
				failed.Add(1)
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	close(src.gate)
	wg.Wait()
	_, _ = s.List(context.Background(), 3, Filter{View: Needs})
	first := src.calls["list"]
	s.now = func() time.Time { return noon.Add(Fresh) }
	_, _ = s.List(context.Background(), 3, Filter{View: Needs})

	// Assert
	if failed.Load() != 0 || first != 1 || src.calls["list"] != 2 {
		t.Fatalf("%d failed, %d calls while fresh, %d after", failed.Load(), first, src.calls["list"])
	}
}

func TestService_OneVisitorLeavingDoesNotFailTheOthers(t *testing.T) {
	// Arrange
	src := sample()
	src.gate = make(chan struct{})
	s := service(src)
	leaves, leave := context.WithCancel(context.Background())
	left, stayed := make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.List(leaves, 3, Filter{View: Needs}); left <- err }()
	time.Sleep(10 * time.Millisecond)
	go func() { _, err := s.List(context.Background(), 3, Filter{View: Needs}); stayed <- err }()

	// Act
	leave()
	errLeft := <-left
	close(src.gate)

	// Assert
	if errStayed := <-stayed; !errors.Is(errLeft, context.Canceled) || errStayed != nil {
		t.Fatalf("left %v, stayed %v", errLeft, errStayed)
	}
}

func TestService_AFailureIsNotKept(t *testing.T) {
	// Arrange
	src := sample()
	src.err = errors.New("down")
	s := service(src)

	// Act
	_, first := s.Counts(context.Background(), 3, 0)
	src.err = nil
	_, second := s.Counts(context.Background(), 3, 0)

	// Assert
	if first == nil || second != nil {
		t.Fatalf("first %v, second %v", first, second)
	}
}

func TestService_BusinessesAreKeptApart(t *testing.T) {
	// Arrange: both have a chat 1.
	src := sample()
	src.msgs = map[int64][]Message{1: {{ID: 9}}}
	s := service(src)
	ctx := context.Background()

	// Act
	three, err3 := s.Chat(ctx, 3, 1)
	four, err4 := s.Chat(ctx, 4, 1)
	_, missing := s.Chat(ctx, 4, 2) // business 3 has it
	counts, _ := s.Counts(ctx, 4, 0)

	// Assert
	if err3 != nil || err4 != nil || three.AccountID != 3 || four.AccountID != 4 || !errors.Is(missing, ErrNotFound) || counts.All != 1 {
		t.Fatalf("%+v %v, %+v %v, missing %v, counts %+v", three, err3, four, err4, missing, counts)
	}
}

func TestSearch_ReadsWhatItFoundOnce(t *testing.T) {
	// Arrange
	src := sample()
	s := service(src)

	// Act
	got, err := s.List(context.Background(), 3, Filter{View: All, Search: "somchai"})
	blank, errBlank := s.List(context.Background(), 3, Filter{View: All, Search: "   "})

	// Assert: closed chats are found too, in one read.
	if err != nil || len(got.Chats) != 7 || src.calls["find"] != 1 || src.calls["chat"] != 0 {
		t.Fatalf("got %v err %v calls %v", ids(got.Chats), err, src.calls)
	}
	if errBlank != nil || blank.Total != 5 {
		t.Fatalf("a blank search is the plain list: %+v %v", blank, errBlank)
	}
}

func TestCache_StaysSmall(t *testing.T) {
	// Arrange
	c := cache[int, int]{keep: time.Minute}

	// Act
	for i := range 3 * maxKept {
		_, _ = c.get(context.Background(), i, noon, func(context.Context) (int, error) { return i, nil })
	}

	// Assert
	if len(c.m) > maxKept {
		t.Fatalf("%d entries kept, at most %d", len(c.m), maxKept)
	}
}
