package turns

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// who is a person of a business who asks.
func who(business, person int64) context.Context {
	return WithPerson(InBusiness(context.Background(), business), person)
}

// take gets a turn at once or fails the test.
func take(t *testing.T, p *Pool, ctx context.Context, c Class) (leave func()) {
	t.Helper()
	_, leave, err := p.Enter(ctx, c, time.Millisecond)
	if err != nil {
		t.Fatalf("class %d: %v", c, err)
	}
	return leave
}

func refused(p *Pool, c Class) bool {
	_, leave, err := p.Enter(who(9, 9), c, time.Millisecond)
	if err == nil {
		leave()
	}
	return errors.Is(err, ErrBusy)
}

func TestPool_WhatStaysFree(t *testing.T) {
	for _, c := range []struct{ threads, most, others int }{{3, 2, 1}, {5, 3, 2}} {
		synctest.Test(t, func(t *testing.T) {
			// Arrange
			p := New(c.threads)
			others := 0

			// Act: everything but replies asks for as much as it can get.
			for _, class := range []Class{Slow, Upload, Read, Slow, Upload, Read, Read, Read} {
				if _, _, err := p.Enter(who(3, 1), class, time.Millisecond); err == nil {
					others++
				}
			}
			reply := take(t, p, who(3, 1), Reply)

			// Assert
			if others != c.others || !refused(p, Reply) || others+1 != c.most {
				t.Errorf("%d threads: %d of the others got in", c.threads, others)
			}
			reply()
			if refused(p, Reply) || !refused(p, Read) {
				t.Errorf("%d threads: the place kept for replies went to somebody else", c.threads)
			}
		})
	}
}

func TestPool_OneSlowThingAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		p := New(5)
		slow := take(t, p, who(3, 1), Slow)

		// Act and assert: a page is still read beside it.
		if !refused(p, Slow) || refused(p, Read) {
			t.Fatal("a second search ran, or a page waited for the first")
		}
		slow()
		if refused(p, Slow) {
			t.Fatal("the next search did not start")
		}
	})
}

func TestPool_WhoIsNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange: one place for all but replies, and a queue.
		p := New(3)
		first := take(t, p, who(3, 1), Read)
		order := make(chan string, 9)
		wait := func(name string, ctx context.Context, c Class) {
			go func() {
				_, leave, err := p.Enter(ctx, c, time.Hour)
				if err != nil {
					t.Error(err)
					return
				}
				order <- name
				time.Sleep(time.Second)
				leave()
			}()
			synctest.Wait()
		}
		wait("search", who(3, 1), Slow)
		wait("loop 1", who(3, 1), Read)
		wait("loop 2", who(3, 1), Read)
		wait("loop 3", who(3, 1), Read)
		wait("colleague", who(3, 2), Read)
		wait("other business", who(4, 7), Read)
		wait("upload", who(3, 1), Upload)

		// Act
		first()
		time.Sleep(time.Minute)
		synctest.Wait()
		close(order)

		// Assert: the search is last at first, but not for ever.
		var got []string
		for name := range order {
			got = append(got, name)
		}
		if s := strings.Join(got, ", "); s != "upload, other business, colleague, search, loop 1, loop 2, loop 3" {
			t.Fatal(s)
		}
	})
}

// Somebody who sends one file after the other does not keep pages from loading.
func TestPool_FilesDoNotStarvePages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		p := New(3)
		ctx, stop := context.WithCancel(who(3, 1))
		for range 3 {
			go func() {
				for ctx.Err() == nil {
					if _, leave, err := p.Enter(ctx, Upload, time.Hour); err == nil {
						time.Sleep(time.Second)
						leave()
					}
				}
			}()
		}
		synctest.Wait()

		// Act
		began := time.Now()
		_, leave, err := p.Enter(who(4, 2), Read, 8*time.Second)
		stop()
		leave()

		// Assert
		if took := time.Since(began); err != nil || took > patience+time.Second {
			t.Fatalf("a page waited %v: %v", took, err)
		}
	})
}

func TestPool_WhoLeavesTheQueueTakesNoPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		p := New(3)
		leave := take(t, p, who(3, 1), Read)
		ctx, cancel := context.WithCancel(who(3, 2))
		left := make(chan error)
		go func() { _, _, err := p.Enter(ctx, Read, time.Hour); left <- err }()
		synctest.Wait()

		// Act
		cancel()
		err := <-left
		leave()
		leave() // a second time does nothing

		// Assert
		if !errors.Is(err, context.Canceled) || refused(p, Read) {
			t.Fatalf("err %v", err)
		}
		take(t, p, who(3, 1), Read)
		if !refused(p, Read) {
			t.Fatal("two places came out of one")
		}
	})
}

// Chatwoot works on a request to the end, whoever has left: the place stays
// taken until it answers.
func TestThrough_APlaceIsHeldUntilChatwootAnswers(t *testing.T) {
	// Arrange
	answer, asked := make(chan struct{}), make(chan struct{}, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		<-answer
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()
	p := New(3)
	client := &http.Client{Transport: p.Through(http.DefaultTransport)}
	ctx, cancel := context.WithCancel(who(3, 1))
	left := make(chan error)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		_, err := client.Do(req)
		left <- err
	}()
	<-asked

	// Act
	cancel()
	err := <-left
	held := refused(p, Read)
	close(answer)

	// Assert
	if !errors.Is(err, context.Canceled) || !held {
		t.Fatalf("err %v, place held %v", err, held)
	}
	if _, leave, err := p.Enter(who(3, 1), Read, 5*time.Second); err != nil {
		t.Fatalf("the place never came back: %v", err)
	} else {
		leave()
	}
}

// Several requests of one turn use its place, also while a body is read.
func TestThrough_OneTurnForAWholeAction(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer srv.Close()
	p := New(3)
	client := &http.Client{Transport: p.Through(http.DefaultTransport)}
	get := func(ctx context.Context) *http.Response {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Act
	alone := get(who(3, 1))
	reading := refused(p, Read)
	_ = alone.Body.Close()
	read := refused(p, Read)
	ctx, leave, err := p.Enter(who(3, 1), Read, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = get(ctx).Body.Close()
	last := get(ctx)
	between := refused(p, Read)
	leave()
	open := refused(p, Read)
	_ = last.Body.Close()

	// Assert
	if !reading || read || !between || !open || refused(p, Read) {
		t.Fatalf("held while reading %v, after %v; in a turn %v, with its last answer open %v", reading, read, between, open)
	}
}

// Sending a file asks the reader for the person's inboxes on its way: that is
// part of the same turn, or it would wait for the place it holds itself.
func TestPool_ATurnInsideATurnIsTheSame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Arrange
		p := New(3)
		ctx, leave, err := p.Enter(who(3, 1), Upload, time.Second)
		if err != nil {
			t.Fatal(err)
		}

		// Act
		_, leaveInner, errInner := p.Enter(ctx, Read, time.Second)
		leaveInner()
		held := refused(p, Read)
		leave()
		ended := refused(p, Read)
		_, leaveLate, errLate := p.Enter(ctx, Read, time.Second) // something that outlived the turn
		taken := refused(p, Read)
		leaveLate()

		// Assert
		if errInner != nil || !held || ended {
			t.Errorf("inside %v; held after it %v, after the whole %v", errInner, held, ended)
		}
		if errLate != nil || !taken || refused(p, Read) {
			t.Errorf("after its end: %v, took a place of its own %v", errLate, taken)
		}
	})
}

func TestPool_NoneIsNoLimit(t *testing.T) {
	var p *Pool
	for range 9 {
		if _, _, err := p.Enter(context.Background(), Slow, 0); err != nil {
			t.Fatal(err)
		}
	}
}
