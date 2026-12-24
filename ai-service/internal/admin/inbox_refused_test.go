package admin

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// Messages that are refused before they are read: only their text is read, to
// show it again, and that must not cost the memory the bot needs.
// Issue: DEV-Johnstocker/chatwoot#1

const noRoomToRead = "Too much is being sent right now. This try was not sent. Look in the chat before you send it again."

// stuckPost is the send form of a phone that stops in the middle of its text.
// Its connection remembers the deadline it is given and reaches it when over
// is closed.
type stuckPost struct {
	*httptest.ResponseRecorder
	begin io.Reader
	over  <-chan struct{}

	mu       sync.Mutex
	n        int
	deadline time.Duration
	stuck    bool
	answered bool
}

func (p *stuckPost) SetReadDeadline(at time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.deadline = time.Until(at)
	return nil
}

func (p *stuckPost) Read(b []byte) (int, error) {
	n, err := p.begin.Read(b)
	p.mu.Lock()
	p.n += n
	p.stuck = errors.Is(err, io.EOF)
	p.mu.Unlock()
	if errors.Is(err, io.EOF) {
		<-p.over
		return n, os.ErrDeadlineExceeded
	}
	return n, err
}

func (p *stuckPost) state() (read int, deadline time.Duration, stuck, answered bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n, p.deadline, p.stuck, p.answered
}

// stuckPosts sends such forms and keeps count of them.
type stuckPosts struct {
	e     *actEnv
	over  chan struct{}
	ended sync.WaitGroup
	all   []*stuckPost
}

func (s *stuckPosts) post(in, typed string) *stuckPost {
	r := sendForm(41, nil, message("reply", typed)...)
	whole, _ := io.ReadAll(r.Body)
	begin := string(whole[:strings.LastIndex(string(whole), "\r\n--")]) // the text has no end
	p := &stuckPost{ResponseRecorder: httptest.NewRecorder(), begin: strings.NewReader(begin), over: s.over}
	r.Body, r.ContentLength = io.NopCloser(p), int64(len(whole))
	s.all = append(s.all, p)
	s.ended.Go(func() {
		s.e.app.ServeHTTP(p, signed(r, in))
		p.mu.Lock()
		defer p.mu.Unlock()
		p.answered = true
	})
	return p
}

// settle waits until every post is stuck or answered, and counts the stuck ones.
func (s *stuckPosts) settle(t *testing.T) (stuck int) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		stuck = 0
		done := 0
		for _, p := range s.all {
			switch _, _, is, answered := p.state(); {
			case answered:
				done++
			case is:
				stuck++
			}
		}
		if stuck+done == len(s.all) {
			return stuck
		}
	}
	t.Fatal("some posts are neither read nor answered")
	return 0
}

// nameless are signed in and may not send yet, so what they send is refused.
func nameless(t *testing.T, e *actEnv, n int) (sessions []string) {
	t.Helper()
	for i := range n {
		p := e.member(fmt.Sprintf("p%d@example.com", i), people.RoleOwner, 3)
		p.Name = ""
		sessions = append(sessions, e.session(t, p, true))
	}
	return sessions
}

func TestSend_RefusedOnesAreReadInFewPlaces(t *testing.T) {
	// Arrange
	e := newActEnv(t)
	e.mine(41)
	const everybody = maxRefused / maxOwnRefused
	in, sender := nameless(t, e, everybody+1), e.session(t, e.writer(people.RoleOwner), true)
	posts := &stuckPosts{e: e, over: make(chan struct{})}

	// Act: one person, then the others until every place is taken.
	for range maxOwnRefused {
		posts.post(in[0], "half a text")
	}
	own := posts.settle(t)
	ownOver := posts.post(in[0], "one more of mine")
	for _, other := range in[1:everybody] {
		for range maxOwnRefused {
			posts.post(other, "half a text")
		}
	}
	all := posts.settle(t)
	over := posts.post(in[everybody], "one more")
	posts.settle(t)
	normal := serve(e.app, signed(sendForm(41, nil, message("reply", "a normal answer")...), sender))
	sent := len(e.took())
	close(posts.over)
	posts.ended.Wait()
	again := serve(e.app, signed(sendForm(41, nil, message("reply", "typed again")...), in[0]))

	// Assert
	if own != maxOwnRefused || all != maxRefused {
		t.Errorf("read at once: %d of one person, %d of all", own, all)
	}
	for name, p := range map[string]*stuckPost{"one person's": ownOver, "everybody's": over} {
		if n, _, _, _ := p.state(); n != 0 || p.Code != http.StatusTooManyRequests {
			t.Errorf("%s next one: read %d bytes, %d", name, n, p.Code)
		}
		wantWords(t, p.ResponseRecorder, noRoomToRead)
	}
	if normal.Code != http.StatusSeeOther || sent != 1 || len(e.took()) != 1 {
		t.Errorf("a normal send meanwhile: %d, %d sent, then %d", normal.Code, sent, len(e.took()))
	}
	for i, p := range posts.all {
		if n, deadline, _, _ := p.state(); n > 0 {
			if deadline <= 0 || deadline > 10*time.Second || p.Code != http.StatusUnprocessableEntity {
				t.Errorf("post %d: %v to send it, then %d", i, deadline, p.Code)
			}
			wantWords(t, p.ResponseRecorder, "Say who you are first. Nothing was sent.")
		}
	}
	if again.Code != http.StatusUnprocessableEntity || !strings.Contains(text(again), "typed again</textarea>") || len(e.h.Inbox.refused.taken) != 0 {
		t.Errorf("after the deadline: %d, places %v", again.Code, e.h.Inbox.refused.taken)
	}
}

// ai-service has 256 MB on STAGING, and the bot runs in it.
func TestSend_RefusedOnesDoNotFillTheMemory(t *testing.T) {
	// Arrange: one person, and as much text as is ever read.
	e := newActEnv(t)
	e.mine(41)
	in := nameless(t, e, 1)[0]
	posts := &stuckPosts{e: e, over: make(chan struct{})}
	const many = 200
	typed := strings.Repeat("a", maxTextPart-1)
	before := heapInUse()

	// Act
	for range many {
		posts.post(in, typed)
	}
	stuck := posts.settle(t)
	ours := int64(0) // what the test itself holds: the forms and the answers
	for _, p := range posts.all {
		ours += p.begin.(*strings.Reader).Size() + int64(p.Body.Cap())
	}
	used := heapInUse() - before - ours
	close(posts.over)
	posts.ended.Wait()

	// Assert
	t.Logf("%d slow posts: %d being read, %d MB", many, stuck, used>>20)
	if stuck > maxOwnRefused || used > 8<<20 {
		t.Errorf("%d being read, %d MB", stuck, used>>20)
	}
}

// Go's server would wait for the rest of a form before it sends the answer.
func TestSend_AnUnreadFormIsAnsweredAtOnce(t *testing.T) {
	// Arrange: no place is free, and the phone sends only the beginning.
	e := newActEnv(t)
	e.mine(41)
	in := nameless(t, e, 1)[0]
	e.h.Inbox.refused.taken = map[string]int{"all": maxRefused}
	srv := httptest.NewServer(e.app)
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := signed(sendForm(41, nil, message("reply", "x")...), in)
	r.Header.Set("Content-Length", "9000")
	_, _ = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: %s\r\n", r.URL.RequestURI(), srv.Listener.Addr())
	_ = r.Header.Write(conn)
	_, _ = io.WriteString(conn, "\r\n--half")

	// Act
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)

	// Assert
	if err != nil {
		t.Fatalf("no answer while the phone is slow: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), "This try was not sent.") {
		t.Fatalf("%d", res.StatusCode)
	}
}
