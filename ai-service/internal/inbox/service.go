package inbox

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// View is one way to look at a business's chats.
type View string

// The views, by who has to act next.
const (
	All     View = "all"     // open and pending
	Needs   View = "needs"   // open, and the customer waits
	Mine    View = "mine"    // assigned to the person looking
	Bot     View = "bot"     // the bot is answering
	Waiting View = "waiting" // open, and the last public word is ours
)

const (
	// Fresh is how long one answer of Chatwoot serves everybody.
	Fresh = 4 * time.Second
	// MaxOpen is how many open chats are read to sort them into views, the
	// longest waiting first. Beyond it the counts say "200+".
	MaxOpen = 200
	// slowFresh is the same for a business with more open chats than two pages.
	slowFresh = 15 * time.Second
	// countsFresh: Chatwoot answers 30 counts a minute to one user in one
	// business. The reader is one user for everybody, and each channel is a count.
	countsFresh = time.Minute
	// inboxesFresh: channels are connected rarely.
	inboxesFresh = 5 * time.Minute
	// loadTimeout bounds one question to Chatwoot, all its pages together.
	loadTimeout = 8 * time.Second
	// countTimeout is shorter: a page waits for the numbers.
	countTimeout = 3 * time.Second
	maxSearch    = 100 // letters
	maxPage      = 400
	maxFound     = 2 * PageSize // chats of one search; Chatwoot gives 40
)

// Filter is what one page of the list shows.
type Filter struct {
	View    View
	Channel Channel // "" is every channel
	Search  string  // looks in every chat, closed ones too, whatever the view
	Page    int     // from 1
	Me      int64   // the Chatwoot user of the person looking, 0 without one
	// Limited keeps to the chats MaySee allows.
	Limited bool
	// NamesOnly keeps a search to names and numbers: for those who do not see
	// every note, since a search of the messages finds chats by notes too.
	NamesOnly bool
}

// MaySee is the rule for client staff: chats that are with people, and their
// own. What the bot is handling, and what others have closed, is not theirs.
func (c Chat) MaySee(me int64) bool {
	return c.Status == Open || me != 0 && c.AssigneeID == me
}

// List is one page of a view.
type List struct {
	Chats []Chat
	Total int
	More  bool // there are more chats than were read: Total is at least
	Page  int
	Next  bool
	// Missed is why a search looked only at names, nil when it looked at all.
	Missed error `json:"-"`
}

// ChannelCount is how many open and pending chats came through a channel.
type ChannelCount struct {
	Channel Channel
	N       int
}

// NoCount is a count that Chatwoot did not give and never gave before.
const NoCount = -1

// Counts is how many chats each view holds.
type Counts struct {
	Mine, Needs, Bot, Waiting, All int
	More                           bool // Needs and Waiting are at least
	Channels                       []ChannelCount
}

type openChats struct {
	chats []Chat // longest wait first
	total int
}

func (o openChats) more() bool { return o.total > len(o.chats) }

type listKey struct {
	acct  int64
	query string
}

type findKey struct {
	listKey
	names bool
}

type chatKey struct{ acct, chat, before int64 }

type countKey struct {
	acct   int64
	status string
}

type lastKey struct {
	countKey
	channel Channel
}

// Service answers the Inbox page.
type Service struct {
	// Logger hears of counts Chatwoot did not give; nil for none.
	Logger  *slog.Logger
	src     Source
	now     func() time.Time
	open    cache[int64, openChats]
	counts  cache[countKey, []ChannelCount]
	lists   cache[listKey, Page]
	finds   cache[findKey, Found]
	chats   cache[chatKey, Chat]
	threads cache[chatKey, Thread]
	inboxes cache[int64, []Inbox]
	said    cache[chatKey, lastSaid]

	mu   sync.Mutex
	last map[lastKey]int // the last count Chatwoot gave of each channel
}

// NewService returns a Service that reads from src.
func NewService(src Source) *Service {
	slowly := func(o openChats) time.Duration {
		if len(o.chats) > 2*PageSize {
			return slowFresh
		}
		return 0
	}
	return &Service{src: src, now: time.Now, last: map[lastKey]int{},
		open: cache[int64, openChats]{keep: Fresh, long: slowly}, counts: cache[countKey, []ChannelCount]{keep: countsFresh},
		lists: cache[listKey, Page]{keep: Fresh}, finds: cache[findKey, Found]{keep: 30 * time.Second},
		chats: cache[chatKey, Chat]{keep: Fresh}, threads: cache[chatKey, Thread]{keep: Fresh},
		inboxes: cache[int64, []Inbox]{keep: inboxesFresh}, said: cache[chatKey, lastSaid]{keep: saidFresh, most: 2048}}
}

// List returns one page of a view.
func (s *Service) List(ctx context.Context, acct int64, f Filter) (List, error) {
	f.Page = min(max(f.Page, 1), maxPage)
	if text := CleanSearch(f.Search); text != "" {
		return s.search(ctx, acct, f, text)
	}
	inboxes, err := s.inboxesOf(ctx, acct, f.Channel)
	if err != nil || f.Channel != "" && len(inboxes) == 0 {
		return List{Page: f.Page}, err
	}
	switch f.View {
	case Needs, Waiting:
		return s.sorted(ctx, acct, f, inboxes)
	case Mine:
		if f.Me == 0 { // Chatwoot would read 0 as no filter
			return List{Page: f.Page}, nil
		}
		return s.page(ctx, acct, Query{Statuses: []string{Open, Pending}, Assignee: f.Me, Inboxes: inboxes, Page: f.Page})
	case Bot:
		return s.page(ctx, acct, Query{Statuses: []string{Pending}, Inboxes: inboxes, Page: f.Page})
	}
	return s.page(ctx, acct, Query{Statuses: []string{Open, Pending}, Inboxes: inboxes, Page: f.Page})
}

// CleanSearch is what is looked for: one line, not endless.
func CleanSearch(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > maxSearch {
		text = strings.TrimSpace(string(r[:maxSearch]))
	}
	return text
}

// search shows the newest PageSize of what was found. Everything found is read
// first and what the person may not see is taken out, so that it hides nothing.
func (s *Service) search(ctx context.Context, acct int64, f Filter, text string) (List, error) {
	found, err := s.finds.get(ctx, findKey{listKey{acct, text}, f.NamesOnly}, s.now(), func(ctx context.Context) (Found, error) {
		return s.src.Find(ctx, acct, text, !f.NamesOnly)
	})
	ids := found.IDs[:min(len(found.IDs), maxFound)]
	out := List{Page: 1, More: found.More || len(ids) < len(found.IDs), Missed: found.Missed}
	if err != nil || len(ids) == 0 { // no ids would ask for every chat
		return out, err
	}
	for page := 1; (page-1)*PageSize < len(ids); page++ {
		p, err := s.page(ctx, acct, Query{IDs: ids, Page: page})
		if err != nil {
			return List{Page: 1}, err
		}
		for _, c := range p.Chats {
			if !f.Limited || c.MaySee(f.Me) {
				out.Chats = append(out.Chats, c)
			}
		}
	}
	newestFirst(out.Chats)
	if len(out.Chats) > PageSize {
		out.Chats, out.More = out.Chats[:PageSize], true
	}
	out.Total = len(out.Chats)
	return out, nil
}

func (s *Service) page(ctx context.Context, acct int64, q Query) (List, error) {
	p, err := s.lists.get(ctx, listKey{acct, fmt.Sprintf("%+v", q)}, s.now(), func(ctx context.Context) (Page, error) {
		p, err := s.src.List(ctx, acct, q)
		p.Chats = s.pastNotes(ctx, acct, p.Chats)
		newestFirst(p.Chats)
		return p, err
	})
	return List{Chats: p.Chats, Total: p.Total, Page: q.Page, Next: q.Page*PageSize < p.Total}, err
}

// sorted is a view Chatwoot has no filter for: it is picked out of the open
// chats that were read.
func (s *Service) sorted(ctx context.Context, acct int64, f Filter, inboxes []int64) (List, error) {
	open, err := s.openChats(ctx, acct)
	if err != nil {
		return List{Page: f.Page}, err
	}
	var all []Chat
	for _, c := range open.chats {
		if c.NeedsPerson() == (f.View == Needs) && (len(inboxes) == 0 || slices.Contains(inboxes, c.InboxID)) {
			all = append(all, c)
		}
	}
	slices.SortStableFunc(all, func(a, b Chat) int {
		if f.View == Needs {
			return a.since().Compare(b.since())
		}
		return b.LastActivity.Compare(a.LastActivity)
	})
	from := min((f.Page-1)*PageSize, len(all))
	to := min(from+PageSize, len(all))
	return List{Chats: all[from:to], Total: len(all), More: open.more(), Page: f.Page, Next: to < len(all)}, nil
}

// openChats reads the open chats page by page, at most MaxOpen.
func (s *Service) openChats(ctx context.Context, acct int64) (openChats, error) {
	return s.open.get(ctx, acct, s.now(), func(ctx context.Context) (openChats, error) {
		var out openChats
		seen := map[int64]bool{}
		for page := 1; page <= MaxOpen/PageSize; page++ {
			p, err := s.src.List(ctx, acct, Query{Statuses: []string{Open}, Longest: true, Page: page})
			if err != nil {
				return openChats{}, err
			}
			for _, c := range p.Chats { // a chat may move between two pages as they are read
				if !seen[c.ID] {
					seen[c.ID] = true
					out.chats = append(out.chats, c)
				}
			}
			if out.total = p.Total; page*PageSize >= p.Total || len(p.Chats) == 0 {
				out.total = len(out.chats)
				break
			}
		}
		out.chats = s.pastNotes(ctx, acct, out.chats)
		return out, nil
	})
}

// Waiting is how many customers wait for a person, for the menu.
func (s *Service) Waiting(ctx context.Context, acct int64) (n int, more bool, err error) {
	open, err := s.openChats(ctx, acct)
	for _, c := range open.chats {
		if c.NeedsPerson() {
			n++
		}
	}
	return n, open.more(), err
}

// Counts counts every view for a person whose Chatwoot user is me. What cannot
// be counted is NoCount; the error says why and is no reason to show no page.
func (s *Service) Counts(ctx context.Context, acct, me int64) (Counts, error) {
	var open openChats
	var bot, mine List
	var channels []ChannelCount
	var errOpen, errBot, errMine, errChannels error
	var wg sync.WaitGroup
	wg.Go(func() {
		open, errOpen = s.openChats(ctx, acct)
		channels, errChannels = s.byChannel(ctx, acct, open, errOpen == nil)
	})
	wg.Go(func() { bot, errBot = s.List(ctx, acct, Filter{View: Bot}) })
	wg.Go(func() { mine, errMine = s.List(ctx, acct, Filter{View: Mine, Me: me}) })
	wg.Wait()
	out := Counts{Mine: known(mine.Total, errMine), Bot: known(bot.Total, errBot), Needs: known(0, errOpen), Waiting: known(0, errOpen),
		All: known(open.total+bot.Total, errors.Join(errOpen, errBot)), More: open.more(), Channels: channels}
	if errOpen == nil {
		for _, c := range open.chats {
			if c.NeedsPerson() {
				out.Needs++
			} else {
				out.Waiting++
			}
		}
	}
	return out, cmp.Or(errOpen, errBot, errMine, errChannels)
}

func known(n int, err error) int {
	if err != nil {
		return NoCount
	}
	return n
}

// byChannel is how many open and pending chats came through each connected
// channel. Chatwoot is asked for the bot's, and for the open ones only when a
// business has more than were read.
func (s *Service) byChannel(ctx context.Context, acct int64, open openChats, openRead bool) ([]ChannelCount, error) {
	inboxes, err := s.allInboxes(ctx, acct)
	if err != nil {
		return nil, err
	}
	out, err := s.counted(ctx, acct, Pending, inboxes)
	if err != nil {
		return nil, err
	}
	out = slices.Clone(out)
	var opened []ChannelCount
	if open.more() {
		if opened, err = s.counted(ctx, acct, Open, inboxes); err != nil {
			return nil, err
		}
	}
	for i := range out {
		n := 0
		switch {
		case !openRead:
			n = NoCount
		case !open.more():
			ids := idsOf(inboxes, out[i].Channel)
			for _, c := range open.chats {
				if slices.Contains(ids, c.InboxID) {
					n++
				}
			}
		case i < len(opened) && opened[i].Channel == out[i].Channel:
			n = opened[i].N
		default: // connected since the open ones were counted
			n = NoCount
		}
		if n == NoCount || out[i].N == NoCount {
			out[i].N = NoCount
		} else {
			out[i].N += n
		}
	}
	return out, nil
}

// counted counts the chats of one state in each channel. A count that Chatwoot
// refuses is the last one it gave; it is not asked again before the minute is
// over, since what it refuses counts against the limit too.
func (s *Service) counted(ctx context.Context, acct int64, status string, inboxes []Inbox) ([]ChannelCount, error) {
	k := countKey{acct, status}
	return s.counts.get(ctx, k, s.now(), func(ctx context.Context) ([]ChannelCount, error) {
		var out []ChannelCount
		for _, ch := range channelOrder {
			if slices.ContainsFunc(inboxes, func(i Inbox) bool { return i.Channel == ch }) {
				out = append(out, ChannelCount{Channel: ch})
			}
		}
		asking, cancel := context.WithTimeout(ctx, countTimeout)
		defer cancel()
		errs := make([]error, len(out))
		var wg sync.WaitGroup
		for i, c := range out {
			wg.Go(func() { out[i].N, errs[i] = s.src.Count(asking, acct, status, idsOf(inboxes, c.Channel)) })
		}
		wg.Wait()
		if err := ctx.Err(); err != nil { // nobody waits for it any more
			return nil, err
		}
		if err := cmp.Or(errs...); err != nil && s.Logger != nil {
			s.Logger.Warn("inbox: chats of a channel not counted", "account_id", acct, "status", status, "error", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, c := range out {
			last := lastKey{k, c.Channel}
			if errs[i] == nil {
				s.last[last] = c.N
			} else if n, ok := s.last[last]; ok {
				out[i].N = n
			} else {
				out[i].N = NoCount
			}
		}
		return out, nil
	})
}

func (s *Service) allInboxes(ctx context.Context, acct int64) ([]Inbox, error) {
	return s.inboxes.get(ctx, acct, s.now(), func(ctx context.Context) ([]Inbox, error) { return s.src.Inboxes(ctx, acct) })
}

// inboxesOf is the ids behind a channel; nothing is asked for every channel.
func (s *Service) inboxesOf(ctx context.Context, acct int64, ch Channel) ([]int64, error) {
	if ch == "" {
		return nil, nil
	}
	all, err := s.allInboxes(ctx, acct)
	return idsOf(all, ch), err
}

func idsOf(inboxes []Inbox, ch Channel) (ids []int64) {
	for _, i := range inboxes {
		if i.Channel == ch {
			ids = append(ids, i.ID)
		}
	}
	slices.SortFunc(ids, cmp.Compare)
	return ids
}

// Chat returns one chat of the business, or ErrNotFound.
func (s *Service) Chat(ctx context.Context, acct, id int64) (Chat, error) {
	return s.chats.get(ctx, chatKey{acct, id, 0}, s.now(), func(ctx context.Context) (Chat, error) {
		c, err := s.src.Chat(ctx, acct, id)
		return s.pastNotes(ctx, acct, []Chat{c})[0], err
	})
}

// Thread returns the newest messages of a chat, or those before one. The
// caller has asked for the Chat first, and so knows it is the business's.
func (s *Service) Thread(ctx context.Context, acct, chat, before int64) (Thread, error) {
	return s.threads.get(ctx, chatKey{acct, chat, max(before, 0)}, s.now(), func(ctx context.Context) (Thread, error) {
		return s.src.Messages(ctx, acct, chat, max(before, 0))
	})
}

// File returns a file and its message in a chat, or ErrNotFound. It is asked
// afresh: Chatwoot's addresses run out. The caller decides who may see that
// message (Message.By).
func (s *Service) File(ctx context.Context, acct, chat, message, file int64) (Message, File, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	m, err := s.src.Message(ctx, acct, chat, message)
	if err != nil {
		return Message{}, File{}, err
	}
	for _, f := range m.Files {
		if f.ID == file {
			return m, f, nil
		}
	}
	return Message{}, File{}, ErrNotFound
}
