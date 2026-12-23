package inbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// What a crowd in the Inbox costs Chatwoot, and what happens when Chatwoot
// refuses. Issue: DEV-Johnstocker/chatwoot#1

// busy is a business with five channels, 230 open chats and 40 the bot has.
func busy() *fakeSource {
	src := &fakeSource{boxes: []Inbox{{31, Messenger}, {32, Instagram}, {33, LINE}, {34, TikTok}, {35, Website}}}
	for i := range MaxOpen + 70 {
		c := Chat{AccountID: 3, ID: int64(i + 1), InboxID: int64(31 + i%5), Status: Open, WaitingSince: ago(1000 - i), LastIncoming: true}
		if i >= MaxOpen+30 {
			c.Status = Pending
		}
		src.chats = append(src.chats, c)
	}
	return src
}

// metaLimit refuses as Chatwoot does (config/initializers/rack_attack.rb): 30
// counts of a user in a business in each minute of the clock, and the refused
// ones count too.
type metaLimit struct{ window, n, refused, most int }

func (m *metaLimit) allow() error {
	if w := int(time.Now().Unix() / 60); w != m.window {
		m.window, m.n = w, 0
	}
	m.n++
	m.most = max(m.most, m.n)
	if m.n > 30 {
		m.refused++
		return errors.New("status 429")
	}
	return nil
}

// The table in pronto-inbox.contract.md comes from here (go test -v).
func TestLimits_WhatOpenTabsAskOfChatwoot(t *testing.T) {
	const minutes = 6
	for _, tabs := range []int{1, 3, 10} {
		t.Run(fmt.Sprint(tabs, " tabs"), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Arrange: every tab is another person with another chat, looks at
				// another page of "All open", and began at another moment.
				src, limit := busy(), &metaLimit{}
				src.meta = func() error { src.mu.Lock(); defer src.mu.Unlock(); return limit.allow() }
				s := NewService(src)
				ctx := context.Background()
				failed := make([]error, tabs)
				var wg sync.WaitGroup

				// Act: a check every five seconds, as admin.js makes them.
				for tab := range tabs {
					wg.Go(func() {
						time.Sleep(time.Duration(tab) * 470 * time.Millisecond)
						for range minutes * 12 {
							me := int64(500 + tab)
							counts, err := s.Counts(ctx, 3, me)
							_, err2 := s.List(ctx, 3, Filter{View: All, Me: me, Page: tab + 1})
							_, err3 := s.Chat(ctx, 3, int64(tab+1))
							_, err4 := s.Thread(ctx, 3, int64(tab+1), 0)
							if counts.All != MaxOpen+70 {
								err = fmt.Errorf("%+v", counts)
							}
							failed[tab] = errors.Join(failed[tab], err, err2, err3, err4)
							time.Sleep(5 * time.Second)
						}
					})
				}
				wg.Wait()

				// Assert
				if err := errors.Join(failed...); err != nil {
					t.Errorf("a page failed: %.300v", err)
				}
				perMinute := src.total() / minutes
				t.Logf("%d tabs: at most %d counts in a minute of 30, %d requests a minute in all of 3000: %v", tabs, limit.most, perMinute, src.calls)
				if limit.refused > 0 || limit.most > 10 {
					t.Errorf("%d counts in one minute, %d refused", limit.most, limit.refused)
				}
				if most := 60 + 50*tabs; perMinute > most {
					t.Errorf("%d requests a minute, want at most %d", perMinute, most)
				}
			})
		})
	}
}

func TestCounts_ARefusedCountIsTheLastOneKnown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		src := sample()
		s := NewService(src)
		ctx := context.Background()

		// Act: known, then refused with one more chat of the bot; and refused from the start.
		before, err := s.Counts(ctx, 3, 0)
		src.chats = append(src.chats, Chat{AccountID: 3, ID: 90, InboxID: 32, Status: Pending})
		src.meta = func() error { return errors.New("status 429") }
		time.Sleep(countsFresh + time.Second)
		after, err2 := s.Counts(ctx, 3, 0)
		asked := src.calls["count"]
		time.Sleep(Fresh + time.Second)
		_, _ = s.Counts(ctx, 3, 0)
		never, err3 := NewService(src).Counts(ctx, 3, 0)

		// Assert
		if err != nil || err2 != nil || err3 != nil {
			t.Fatalf("a count fails nothing: %v, %v, %v", err, err2, err3)
		}
		if fmt.Sprint(after.Channels) != fmt.Sprint(before.Channels) || after.Bot != 2 || after.All != 6 {
			t.Errorf("before %+v, after %+v", before, after)
		}
		if n := src.calls["count"] - asked; n != 2 { // the new service's two channels
			t.Errorf("asked %d times again within the minute that refused", n)
		}
		if never.Channels[0].N != NoCount || never.Bot != 2 {
			t.Errorf("never known: %+v", never)
		}
	})
}

func TestCache_ASlowAnswerIsWaitedForNotAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		c := cache[int, int]{keep: Fresh}
		loads := 0
		load := func(context.Context) (int, error) { loads++; time.Sleep(Fresh + 2*time.Second); return 7, nil }
		got := make(chan int, 2)
		ask := func() { v, _ := c.get(context.Background(), 1, time.Now(), load); got <- v }

		// Act: the second asks when an answer would long be old.
		go ask()
		time.Sleep(Fresh + time.Second)
		go ask()

		// Assert
		if a, b := <-got, <-got; a != 7 || b != 7 || loads != 1 {
			t.Fatalf("%d %d, asked %d times", a, b, loads)
		}
	})
}

func TestSearch_StopsWhenItsReaderHasLeft(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		src := sample()
		var stopped error
		src.find = func(ctx context.Context) (Found, error) {
			<-ctx.Done()
			stopped = context.Cause(ctx)
			return Found{}, ctx.Err()
		}
		s := NewService(src)
		first, leave := context.WithCancel(context.Background())
		second, leaveToo := context.WithCancel(context.Background())
		for _, ctx := range []context.Context{first, second} {
			go func() { _, _ = s.List(ctx, 3, Filter{View: All, Search: "x"}) }()
		}
		synctest.Wait()

		// Act
		leave()
		synctest.Wait()
		early := stopped
		leaveToo()
		synctest.Wait()

		// Assert
		if early != nil || !errors.Is(stopped, context.Canceled) || src.calls["find"] != 1 {
			t.Fatalf("while one waited: %v; after: %v; %d searches", early, stopped, src.calls["find"])
		}
	})
}

func TestCache_WhatHasRunOutIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		src := sample()
		src.msgs = map[int64][]Message{1: {{ID: 9, Text: "a customer's words"}}}
		s := NewService(src)
		ctx := context.Background()

		// Act: a page is read once, and nobody comes back.
		_, _ = s.Counts(ctx, 3, 70)
		_, _ = s.List(ctx, 3, Filter{View: All})
		_, _ = s.List(ctx, 3, Filter{View: All, Search: "words"})
		_, _ = s.Chat(ctx, 3, 1)
		_, _ = s.Thread(ctx, 3, 1, 0)
		held := s.threads.size()
		time.Sleep(slowFresh)
		synctest.Wait()
		texts := s.threads.size() + s.chats.size() + s.lists.size() + s.open.size()
		time.Sleep(time.Minute)
		synctest.Wait()

		// Assert
		if held != 1 || texts != 0 || s.finds.size() != 0 {
			t.Fatalf("held %d, then %d texts and %d searches", held, texts, s.finds.size())
		}
	})
}

func TestSearch_StaffSeeTheirsBehindWhatIsHidden(t *testing.T) {
	// Arrange: the newest 28 hits are the bot's, the last three are with people.
	src := &fakeSource{}
	for i := range 31 {
		c := Chat{AccountID: 3, ID: int64(i + 1), InboxID: 31, Status: Pending, LastActivity: ago(i)}
		if i >= 28 {
			c.Status = Open
		}
		src.chats = append(src.chats, c)
	}
	s := service(src)

	// Act
	staff, err := s.List(context.Background(), 3, Filter{View: Needs, Search: "x", Limited: true})
	owner, err2 := s.List(context.Background(), 3, Filter{View: All, Search: "x"})

	// Assert
	if err != nil || len(staff.Chats) != 3 || staff.Total != 3 || staff.More {
		t.Errorf("staff: %v, more %v, %v", ids(staff.Chats), staff.More, err)
	}
	if err2 != nil || len(owner.Chats) != PageSize || !owner.More || owner.Next {
		t.Errorf("owner: %d chats, more %v, next %v, %v", len(owner.Chats), owner.More, owner.Next, err2)
	}
}

func TestSearch_TellsWhatItDidNotDo(t *testing.T) {
	// Arrange
	src := sample()
	slow := errors.New("status 500")
	src.find = func(context.Context) (Found, error) { return Found{IDs: []int64{1}, More: true, Missed: slow}, nil }
	nothing := sample()
	nothing.find = func(context.Context) (Found, error) { return Found{Missed: slow}, nil }

	// Act
	some, err := service(src).List(context.Background(), 3, Filter{View: All, Search: "x"})
	none, err2 := service(nothing).List(context.Background(), 3, Filter{View: All, Search: "x"})

	// Assert
	if err != nil || !some.More || !errors.Is(some.Missed, slow) || len(some.Chats) != 1 {
		t.Errorf("%+v %v", some, err)
	}
	if err2 != nil || !errors.Is(none.Missed, slow) || len(none.Chats) != 0 {
		t.Errorf("nothing found, but not everything was looked at: %+v %v", none, err2)
	}
}

func TestCounts_WhatFailsIsLeftOut(t *testing.T) {
	// Arrange
	src := sample()
	src.err = errors.New("down")

	// Act
	got, err := service(src).Counts(context.Background(), 3, 70)

	// Assert
	want := Counts{Mine: NoCount, Needs: NoCount, Bot: NoCount, Waiting: NoCount, All: NoCount}
	if err == nil || !strings.Contains(err.Error(), "down") || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%+v %v", got, err)
	}
}

func (c *cache[K, V]) size() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.m) }
