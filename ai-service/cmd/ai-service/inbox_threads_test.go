package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/admin"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/config"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// The Inbox and the bot share Chatwoot's threads.
// Issue: DEV-Johnstocker/chatwoot#1

// fewThreads is a Chatwoot that works on so many requests at once. The others
// wait, and it goes on with a request when the client has left, as Puma does.
type fewThreads struct {
	threads   chan struct{}
	busy, top atomic.Int32
	slow      [3]atomic.Int32 // files read, searches, files taken in
}

func (f *fewThreads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body) // Puma takes in a request before a thread does
	f.threads <- struct{}{}
	defer func() { <-f.threads }()
	n := f.busy.Add(1)
	defer f.busy.Add(-1)
	for t := f.top.Load(); n > t && !f.top.CompareAndSwap(t, n); t = f.top.Load() {
	}
	switch {
	case strings.Contains(r.URL.Path, "/active_storage/"):
		f.slowly(0)
	case strings.Contains(r.URL.Path, "search"):
		f.slowly(1)
	case strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/"):
		f.slowly(2)
	default:
		time.Sleep(10 * time.Millisecond)
	}
	id := "42"
	if m := chatInPath.FindStringSubmatch(r.URL.Path); m != nil {
		id = m[1]
	}
	_, _ = io.WriteString(w, `{"id":`+id+`,"account_id":3,"inbox_id":31,"status":"open","meta":{"channel":"Channel::FacebookPage","assignee":{"id":80,"name":"Mali"},"assignee_type":"User"},"payload":[]}`)
}

func (f *fewThreads) slowly(kind int) {
	f.slow[kind].Add(1)
	time.Sleep(700 * time.Millisecond)
}

func (f *fewThreads) sawAll() bool {
	return f.slow[0].Load() > 0 && f.slow[1].Load() > 0 && f.slow[2].Load() > 0
}

var chatInPath = regexp.MustCompile(`/conversations/(\d+)`)

type noSends struct{}

func (noSends) SendStateOf(context.Context, [32]byte) (inbox.SendState, error) {
	return inbox.ToSend, nil
}
func (noSends) BeginSend(context.Context, [32]byte) (inbox.SendState, error) {
	return inbox.ToSend, nil
}
func (noSends) EndSend(context.Context, [32]byte, inbox.SendState) error { return nil }

func TestInboxTurns_AWrongNumberIsLogged(t *testing.T) {
	for name, c := range map[string]struct {
		wrong bool
		token string
		want  bool
	}{"wrong": {true, "t", true}, "right": {false, "t", false}, "no Inbox": {true, "", false}} {
		// Arrange
		var said bytes.Buffer
		cfg := config.Config{ChatwootWebThreads: 3, ChatwootWebThreadsWrong: c.wrong, ChatwootReaderToken: c.token}

		// Act
		pool := inboxTurns(cfg, slog.New(slog.NewJSONHandler(&said, nil)))

		// Assert
		if pool == nil || strings.Contains(said.String(), `"level":"ERROR","msg":"CHATWOOT_WEB_THREADS`) != c.want {
			t.Errorf("%s: %q", name, &said)
		}
	}
}

func TestInboxLeavesThreadsForTheBot(t *testing.T) {
	for _, c := range []struct{ threads, inbox int }{{3, 2}, {5, 3}} {
		t.Run(fmt.Sprint(c.threads, " threads"), func(t *testing.T) {
			t.Parallel()
			// Arrange: reads, searches, downloads and uploads, all without end.
			cw := &fewThreads{threads: make(chan struct{}, c.threads)}
			srv := httptest.NewServer(cw)
			defer srv.Close()
			base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) // files come over http only from a name without a dot
			cfg := config.Config{ChatwootBaseURL: base, ChatwootReaderToken: "t", ChatwootWebThreads: c.threads}
			pool := inboxTurns(cfg, slog.New(slog.DiscardHandler))
			box := adminInbox(cfg, &profile.Postgres{}, nil, pool, slog.New(slog.DiscardHandler))
			box.Desk.Sends = noSends{}
			hands := chatwoot.NewPlatform(base, "p").Through(pool.Through).As("person")
			who := func(person int64) desk.Who {
				return desk.Who{Person: person, Account: 3, Still: func(context.Context) error { return nil },
					Hands: func(context.Context, bool) (desk.Hands, int64, error) { return hands, 80, nil }}
			}
			ctx, stop := context.WithCancel(context.Background())
			var wg sync.WaitGroup
			endlessly := func(do func(i int64)) {
				for n := range int64(3) {
					wg.Go(func() {
						for i := n; ctx.Err() == nil; i += 3 {
							do(i)
						}
					})
				}
			}
			endlessly(func(i int64) { _, _ = box.Chats.Chat(ctx, 3, i+1) })
			endlessly(func(i int64) { _, _ = box.Chats.List(ctx, 3, inbox.Filter{Search: fmt.Sprint("word", i)}) })
			const pause = 5 * time.Second // less would fill the one place of 3 threads, and searches give up
			endlessly(func(int64) { time.Sleep(pause); _ = download(ctx, box, base) })
			endlessly(func(i int64) {
				time.Sleep(pause)
				_ = box.Desk.Send(ctx, who(1+i%3), 42+i, desk.Message{Kind: desk.Reply, Form: "f", File: &desk.File{Name: "a.pdf", Size: 3, Body: strings.NewReader("abc")}})
			})
			time.Sleep(300 * time.Millisecond)

			// Act
			bot := chatwoot.New(base, "bot", nil)
			var slowestBot, slowestReply time.Duration
			const soon = 350 * time.Millisecond // a slow thing takes 700 ms
			for i := 0; (i < 30 || i < 200 && !cw.sawAll()) && max(slowestBot, slowestReply) < soon; i++ {
				time.Sleep(50 * time.Millisecond)
				began := time.Now()
				if _, err := bot.InboxChat(ctx, 3, 42); err != nil {
					t.Error(err)
				}
				slowestBot = max(slowestBot, time.Since(began))
				began = time.Now()
				if err := box.Desk.Send(ctx, who(99), 7, desk.Message{Kind: desk.Reply, Form: "f", Text: "hello"}); err != nil {
					t.Error(err)
				}
				slowestReply = max(slowestReply, time.Since(began))
			}
			stop()
			wg.Wait()

			// Assert: neither waited for a slow thing, and one of the busy threads at
			// the top was the bot's own.
			if slowestBot >= soon || slowestReply >= soon || int(cw.top.Load()) > c.inbox+1 {
				t.Fatalf("the bot waited %v, a reply %v; %d threads busy at once", slowestBot, slowestReply, cw.top.Load())
			}
			if !cw.sawAll() {
				t.Errorf("downloads, searches, uploads: %d %d %d", cw.slow[0].Load(), cw.slow[1].Load(), cw.slow[2].Load())
			}
			t.Logf("the bot waited %v at most, a reply %v; %d threads busy at once", slowestBot, slowestReply, cw.top.Load())
		})
	}
}

func download(ctx context.Context, box *admin.InboxPage, base string) error {
	ctx, leave, err := box.Turns.Enter(ctx, turns.Slow, time.Minute)
	if err != nil {
		return err
	}
	defer leave()
	body, err := box.Files.Open(ctx, base+"/rails/active_storage/blobs/redirect/key/a.jpg")
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(io.Discard, body)
	return err
}

// What ai-service believes of Chatwoot is what each deployment gives it.
func TestComposeFilesAgreeOnTheThreads(t *testing.T) {
	for file, want := range map[string]string{"dokploy-compose.yml": "5", "dokploy-compose.staging.yml": "3"} {
		// Arrange
		b, err := os.ReadFile("../../deploy/" + file)
		if err != nil {
			t.Fatal(err)
		}

		// Act
		rails := regexp.MustCompile(`RAILS_MAX_THREADS: '(\d+)'`).FindSubmatch(b)
		ours := regexp.MustCompile(`CHATWOOT_WEB_THREADS: '(\d+)'`).FindSubmatch(b)

		// Assert
		if rails == nil || ours == nil || string(rails[1]) != want || string(ours[1]) != want {
			t.Errorf("%s: Rails %q, ai-service %q, want both %s", file, rails, ours, want)
		}
	}
}
