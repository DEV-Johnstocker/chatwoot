package inbox

import (
	"cmp"
	"context"
	"fmt"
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
	// inboxesFresh: channels are connected rarely.
	inboxesFresh = 5 * time.Minute
	// loadTimeout bounds one question to Chatwoot, all its pages together.
	loadTimeout = 8 * time.Second
	maxSearch   = 100 // letters
	maxPage     = 400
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
}

// ChannelCount is how many open and pending chats came through a channel.
type ChannelCount struct {
	Channel Channel
	N       int
}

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

type chatKey struct{ acct, chat, before int64 }

// Service answers the Inbox page.
type Service struct {
	src     Source
	now     func() time.Time
	open    cache[int64, openChats]
	pending cache[int64, []ChannelCount]
	opened  cache[int64, []ChannelCount] // asked only when not all open chats were read
	lists   cache[listKey, Page]
	finds   cache[listKey, []int64]
	chats   cache[chatKey, Chat]
	threads cache[chatKey, Thread]
	inboxes cache[int64, []Inbox]
}

// NewService returns a Service that reads from src.
func NewService(src Source) *Service {
	return &Service{src: src, now: time.Now,
		open: cache[int64, openChats]{keep: Fresh}, pending: cache[int64, []ChannelCount]{keep: Fresh}, opened: cache[int64, []ChannelCount]{keep: Fresh},
		lists: cache[listKey, Page]{keep: Fresh}, finds: cache[listKey, []int64]{keep: 30 * time.Second},
		chats: cache[chatKey, Chat]{keep: Fresh}, threads: cache[chatKey, Thread]{keep: Fresh},
		inboxes: cache[int64, []Inbox]{keep: inboxesFresh}}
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

func (s *Service) search(ctx context.Context, acct int64, f Filter, text string) (List, error) {
	ids, err := s.finds.get(ctx, listKey{acct, text}, s.now(), func(ctx context.Context) ([]int64, error) {
		return s.src.Find(ctx, acct, text)
	})
	if err != nil || len(ids) == 0 { // no ids would ask for every chat
		return List{Page: 1}, err
	}
	if len(ids) > PageSize {
		ids = ids[:PageSize]
	}
	out, err := s.page(ctx, acct, Query{IDs: ids, Page: 1})
	if f.Limited {
		out.Chats = slices.DeleteFunc(slices.Clone(out.Chats), func(c Chat) bool { return !c.MaySee(f.Me) })
		out.Total = len(out.Chats)
	}
	return out, err
}

func (s *Service) page(ctx context.Context, acct int64, q Query) (List, error) {
	p, err := s.lists.get(ctx, listKey{acct, fmt.Sprintf("%+v", q)}, s.now(), func(ctx context.Context) (Page, error) {
		return s.src.List(ctx, acct, q)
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

// Counts counts every view for a person whose Chatwoot user is me.
func (s *Service) Counts(ctx context.Context, acct, me int64) (Counts, error) {
	var open openChats
	var pending []ChannelCount
	var mine List
	err := together(
		func() (err error) { open, err = s.openChats(ctx, acct); return },
		func() (err error) { pending, err = s.pendingByChannel(ctx, acct); return },
		func() (err error) { mine, err = s.List(ctx, acct, Filter{View: Mine, Me: me}); return },
	)
	if err != nil {
		return Counts{}, err
	}
	out := Counts{Mine: mine.Total, All: open.total, More: open.more()}
	for _, c := range open.chats {
		if c.NeedsPerson() {
			out.Needs++
		} else {
			out.Waiting++
		}
	}
	for _, p := range pending {
		out.Bot += p.N
	}
	out.All += out.Bot
	out.Channels, err = s.addOpen(ctx, acct, open, pending)
	return out, err
}

// pendingByChannel lists every connected channel with the chats the bot has.
func (s *Service) pendingByChannel(ctx context.Context, acct int64) ([]ChannelCount, error) {
	inboxes, err := s.allInboxes(ctx, acct)
	if err != nil {
		return nil, err
	}
	return s.pending.get(ctx, acct, s.now(), func(ctx context.Context) ([]ChannelCount, error) {
		return s.countByChannel(ctx, acct, Pending, inboxes)
	})
}

func (s *Service) countByChannel(ctx context.Context, acct int64, status string, inboxes []Inbox) ([]ChannelCount, error) {
	var out []ChannelCount
	for _, ch := range channelOrder {
		if slices.ContainsFunc(inboxes, func(i Inbox) bool { return i.Channel == ch }) {
			out = append(out, ChannelCount{Channel: ch})
		}
	}
	var tasks []func() error
	for i := range out {
		tasks = append(tasks, func() (err error) {
			out[i].N, err = s.src.Count(ctx, acct, status, idsOf(inboxes, out[i].Channel))
			return
		})
	}
	return out, together(tasks...)
}

// addOpen adds the open chats to the pending ones of each channel. They are
// counted here when all were read; Chatwoot is asked only for a very busy business.
func (s *Service) addOpen(ctx context.Context, acct int64, open openChats, pending []ChannelCount) ([]ChannelCount, error) {
	inboxes, err := s.allInboxes(ctx, acct)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(pending)
	if open.more() {
		counted, err := s.opened.get(ctx, acct, s.now(), func(ctx context.Context) ([]ChannelCount, error) {
			return s.countByChannel(ctx, acct, Open, inboxes)
		})
		for i := range min(len(out), len(counted)) {
			out[i].N += counted[i].N
		}
		return out, err
	}
	for i := range out {
		ids := idsOf(inboxes, out[i].Channel)
		for _, c := range open.chats {
			if slices.Contains(ids, c.InboxID) {
				out[i].N++
			}
		}
	}
	return out, nil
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
	return s.chats.get(ctx, chatKey{acct, id, 0}, s.now(), func(ctx context.Context) (Chat, error) { return s.src.Chat(ctx, acct, id) })
}

// Thread returns the newest messages of a chat, or those before one. The
// caller has asked for the Chat first, and so knows it is the business's.
func (s *Service) Thread(ctx context.Context, acct, chat, before int64) (Thread, error) {
	return s.threads.get(ctx, chatKey{acct, chat, max(before, 0)}, s.now(), func(ctx context.Context) (Thread, error) {
		return s.src.Messages(ctx, acct, chat, max(before, 0))
	})
}

// File returns a file of a message of a chat, or ErrNotFound. It is asked
// afresh: Chatwoot's addresses run out.
func (s *Service) File(ctx context.Context, acct, chat, message, file int64) (File, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	m, err := s.src.Message(ctx, acct, chat, message)
	if err != nil {
		return File{}, err
	}
	for _, f := range m.Files {
		if f.ID == file {
			return f, nil
		}
	}
	return File{}, ErrNotFound
}

// together runs the tasks side by side and returns the first error in order.
func together(tasks ...func() error) error {
	errs := make([]error, len(tasks))
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Go(func() { errs[i] = task() })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
