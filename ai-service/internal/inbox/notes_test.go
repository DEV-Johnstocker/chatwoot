package inbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// A staff note is no word to a customer. Not everybody sees every note, so a
// list must not show that one was written either.
// Issue: DEV-Johnstocker/chatwoot#1

// noted is business 3 with a note as the newest thing in some chats: Chatwoot
// then gives the note's time as the chat's, and nothing of the words before.
func noted(yes bool) *fakeSource {
	src := &fakeSource{msgs: map[int64][]Message{}, chats: []Chat{
		{AccountID: 3, ID: 1, InboxID: 31, Status: Open, LastActivity: ago(49), LastText: "is it still free?", LastIncoming: true, LastSender: Customer, Created: ago(900)},
		{AccountID: 3, ID: 2, InboxID: 31, Status: Open, AssigneeID: 70, LastActivity: ago(40), LastFile: "image", LastSender: Staff, Created: ago(900)},
		{AccountID: 3, ID: 4, InboxID: 31, Status: Open, LastActivity: ago(20), LastText: "wants A-05", LastSender: Event, Created: ago(900)},
		{AccountID: 3, ID: 3, InboxID: 31, Status: Open, AssigneeID: 70, LastActivity: ago(30), LastText: "see you", LastSender: Staff, Created: ago(900)},
	}}
	src.msgs[1] = []Message{{ID: 11, From: Customer, Text: "is it still free?", At: ago(50)}, {ID: 12, From: Event, Event: Closed, At: ago(49)}}
	src.msgs[2] = []Message{{ID: 21, From: Staff, Files: []File{{ID: 1, Kind: "image"}}, At: ago(40)}}
	src.msgs[4] = []Message{{ID: 41, From: Customer, Text: "hello", At: ago(21)}, {ID: 42, From: Event, Event: Handoff, Wants: "wants A-05", At: ago(20)}}
	if yes {
		for i, id := range []int64{1, 2, 4} {
			src.msgs[id] = append(src.msgs[id], Message{ID: id*10 + 5, From: Note, By: 99, Text: "older note", At: ago(6)}, Message{ID: id*10 + 6, From: Note, By: 99, Text: "note", At: ago(5 - i)})
			c := &src.chats[i]
			c.NoteID, c.NotedAt, c.LastActivity, c.LastText, c.LastFile, c.LastIncoming, c.LastSender = id*10+6, ago(5-i), ago(5-i), "", "", false, Event
		}
	}
	return src
}

func TestList_ANoteLeavesNoTrace(t *testing.T) {
	ctx := context.Background()
	for _, f := range []Filter{{View: All}, {View: Needs}, {View: Waiting}, {View: Mine, Me: 70}, {Search: "x"}, {Search: "x", NamesOnly: true}} {
		// Arrange
		before, after := service(noted(false)), service(noted(true))

		// Act
		want, err := before.List(ctx, 3, f)
		got, err2 := after.List(ctx, 3, f)

		// Assert: newest first where Chatwoot sorts by its own time.
		if f.View != Needs {
			slices.SortFunc(want.Chats, func(a, b Chat) int { return b.LastActivity.Compare(a.LastActivity) })
		}
		if err != nil || err2 != nil || fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
			t.Errorf("%+v:\n got %+v %v\nwant %+v %v", f, got, err2, want, err)
		}
	}
	countsBefore, _ := service(noted(false)).Counts(ctx, 3, 70)
	countsAfter, _ := service(noted(true)).Counts(ctx, 3, 70)
	chatBefore, _ := service(noted(false)).Chat(ctx, 3, 1)
	chatAfter, _ := service(noted(true)).Chat(ctx, 3, 1)
	if fmt.Sprint(countsBefore) != fmt.Sprint(countsAfter) || chatBefore != chatAfter {
		t.Errorf("counts %+v, were %+v; chat %+v, was %+v", countsAfter, countsBefore, chatAfter, chatBefore)
	}
}

// An assignment after the note moves the chat, as it would without the note.
func TestList_WhatCameAfterANoteCounts(t *testing.T) {
	// Arrange
	src := noted(true)
	src.chats[0].LastActivity = ago(1)

	// Act
	c, err := service(src).Chat(context.Background(), 3, 1)

	// Assert
	if err != nil || !c.LastActivity.Equal(ago(1)) || c.LastText != "is it still free?" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestList_NotesCostLittle(t *testing.T) {
	// Arrange: every open chat ends with a note.
	src := &fakeSource{msgs: map[int64][]Message{}}
	for i := range int64(60) {
		src.chats = append(src.chats, Chat{AccountID: 3, ID: i + 1, InboxID: 31, Status: Open, NoteID: 9, NotedAt: ago(1), LastActivity: ago(1), Created: ago(100)})
		src.msgs[i+1] = []Message{{ID: 1, From: Customer, Text: "hello", At: ago(30)}}
	}
	s := service(src)

	// Act
	first, err := s.List(context.Background(), 3, Filter{View: Needs})
	once := src.calls["messages"]
	s.Forget(3, 1)
	_, _ = s.List(context.Background(), 3, Filter{View: Needs})
	twice := src.calls["messages"]

	// Assert: a few at a time, each once.
	if err != nil || once != maxBehind || twice != 2*maxBehind || first.Total != maxBehind {
		t.Fatalf("asked %d then %d times, %d chats wait, %v", once, twice, first.Total, err)
	}
	for _, c := range src.chats[:1] {
		if c.NoteID != 9 {
			t.Error("what was read was changed")
		}
	}
}

// failing is a Chatwoot that gives no messages.
type failing struct{ *fakeSource }

func (failing) Messages(context.Context, int64, int64, int64) (Thread, error) {
	return Thread{}, errors.New("status 500")
}

func TestList_WordsBehindANoteThatCannotBeRead(t *testing.T) {
	// Arrange
	s := service(failing{noted(true)})

	// Act
	list, err := s.List(context.Background(), 3, Filter{View: All})

	// Assert: the list is there, and still says nothing of the note.
	if err != nil || len(list.Chats) != 4 {
		t.Fatalf("%+v %v", list, err)
	}
	for _, c := range list.Chats {
		if c.NoteID != 0 || c.ID != 3 && !c.LastActivity.Equal(ago(900)) {
			t.Errorf("chat %d: note %d, time %v", c.ID, c.NoteID, c.LastActivity)
		}
	}
}

func TestSearch_NamesOnly(t *testing.T) {
	// Arrange
	src := sample()
	s := service(src)
	ctx := context.Background()

	// Act: the same words, by one who sees every note and one who does not.
	_, err := s.List(ctx, 3, Filter{Search: "x"})
	_, err2 := s.List(ctx, 3, Filter{Search: "x", NamesOnly: true})

	// Assert: neither gets what was found for the other.
	if err != nil || err2 != nil || !slices.Equal(src.words, []bool{true, false}) {
		t.Fatalf("looked in messages: %v (%v %v)", src.words, err, err2)
	}
}
