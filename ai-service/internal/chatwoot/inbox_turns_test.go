package chatwoot

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// One person or business cannot stop the Inbox for the others.
// Issue: DEV-Johnstocker/chatwoot#1

func TestInboxReader_ABusinessLeavesRequestsForOthers(t *testing.T) {
	// Arrange
	r, got := inboxServer(t, map[string]string{"/api/v1/accounts/3/inboxes": `{"payload":[]}`, "/api/v1/accounts/4/inboxes": `{"payload":[]}`})
	r.budget, r.share = 10, 6
	ask := func(acct int64, times int) (n int, err error) {
		before := len(*got)
		for range times {
			_, err = r.Inboxes(context.Background(), acct)
		}
		return len(*got) - before, err
	}

	// Act
	loop, errLoop := ask(3, 20)
	other, errOther := ask(4, 4)
	_, errAll := ask(4, 1)

	// Assert
	if loop != 6 || !errors.Is(errLoop, inbox.ErrBusy) || other != 4 || errOther != nil || !errors.Is(errAll, inbox.ErrBusy) {
		t.Fatalf("one business %d (%v), the other %d (%v), then %v", loop, errLoop, other, errOther, errAll)
	}
}

func TestInboxReader_NobodyHoldsUpAnotherBusiness(t *testing.T) {
	for _, threads := range []int{3, 5} {
		// Arrange: a Chatwoot with so many threads. A search takes 1 s, a chat 10 ms.
		search := time.Second
		var at, most atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := at.Add(1)
			defer at.Add(-1)
			for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
			}
			if strings.Contains(r.URL.Path, "search") {
				time.Sleep(search)
			}
			time.Sleep(10 * time.Millisecond)
			_, _ = io.WriteString(w, `{"id":42,"account_id":4,"payload":[]}`)
		}))
		r := NewInboxReader(srv.URL, "t", turns.New(threads))
		ctx, stop := context.WithCancel(context.Background())
		for range 20 {
			go func() {
				for chat := int64(1); ctx.Err() == nil; chat++ {
					_, _ = r.Chat(turns.WithPerson(ctx, 1), 3, chat)
				}
			}()
			go func() {
				for ctx.Err() == nil {
					_, _ = r.Find(turns.WithPerson(ctx, 2), 3, "x", true)
				}
			}()
		}
		time.Sleep(50 * time.Millisecond)

		// Act
		var longest time.Duration
		var failed error
		for range 8 {
			began := time.Now()
			_, err := r.Chat(turns.WithPerson(context.Background(), 9), 4, 42)
			longest, failed = max(longest, time.Since(began)), errors.Join(failed, err)
		}
		stop()

		// Assert: with one place for all, the longest wait is one search.
		limit := search / 2
		if threads == 3 {
			limit = search * 3 / 2
		}
		if room := threads - map[int]int{3: 2, 5: 3}[threads]; failed != nil || longest > limit || int(most.Load()) > threads-room-1 {
			t.Errorf("%d threads: longest wait %v, %d at once, err %v", threads, longest, most.Load(), failed)
		}
		srv.Close()
	}
}
