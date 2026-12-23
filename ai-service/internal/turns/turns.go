// Package turns shares Chatwoot's few web threads between the people on the
// Inbox page and leaves the rest to the bot, whose calls do not come here.
//
// Chatwoot answers as many requests at once as it has threads (5 in PRODUCTION,
// 3 on STAGING); the next one waits, the bot's too. So everything the Inbox asks
// takes a place in one Pool first. One place is kept for replies and the other
// quick actions, and only one thing that lasts long runs at a time.
//
// Who waits longest is not next: a person or business that asks for very much
// would then slow down everybody. The turn goes to the business, and in it to
// the person, that has had the least.
// Issue: DEV-Johnstocker/chatwoot#1
package turns

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Class is what a turn is for, the most urgent first.
type Class int

// The classes.
const (
	Reply  Class = iota // a person's action: a text, a note, taking a chat over
	Upload              // a message with a file, one at a time
	Read                // a page's questions and small pictures
	Slow                // a search or a large file, one at a time together
	classes
)

// ErrBusy is no turn within the time allowed.
var ErrBusy = errors.New("chatwoot has no turn free")

// answerLimit is how long a request that nobody waits for any more may keep its
// place. Chatwoot itself gives one up after 15 seconds (rack-timeout).
const answerLimit = 20 * time.Second

// patience is how long pages let a file go first, and a search lets pages. Who
// has waited longer is as urgent as anything but a reply; else one that never
// ends, such as file after file, would keep the others from ever beginning.
const patience = 2 * time.Second

// Pool hands out the turns. A nil Pool has no limit.
type Pool struct {
	most int

	mu     sync.Mutex
	held   [classes]int
	by     map[int64]int // places held by each business
	queue  []*waiter
	served map[asker]int // when each business and person last had a turn
	clock  int
}

type asker struct{ business, person int64 }

type waiter struct {
	asker
	class Class
	since time.Time
	turn  chan struct{} // closed when it is their turn
}

// New shares the threads Chatwoot has: with 5 or more it leaves 2 to the bot,
// with fewer 1. Below 3 there would be no place for both replies and pages.
func New(threads int) *Pool {
	free := 1
	if threads >= 5 {
		free = 2
	}
	return &Pool{most: max(threads-free, 2), by: map[int64]int{}, served: map[asker]int{}}
}

type (
	askerKey struct{}
	turnKey  struct{}
)

func askerOf(ctx context.Context) asker { a, _ := ctx.Value(askerKey{}).(asker); return a }

// InBusiness says for which business the questions of ctx are.
func InBusiness(ctx context.Context, business int64) context.Context {
	a := askerOf(ctx)
	a.business = business
	return context.WithValue(ctx, askerKey{}, a)
}

// WithPerson says who asks.
func WithPerson(ctx context.Context, person int64) context.Context {
	a := askerOf(ctx)
	a.person = person
	return context.WithValue(ctx, askerKey{}, a)
}

// turn is one place. It is given back when the last who uses it is done.
type turn struct {
	give func()
	mu   sync.Mutex
	uses int
}

// join uses the turn ctx has, if it is not over yet. done may be called twice.
func join(ctx context.Context) (done func(), ok bool) {
	t, _ := ctx.Value(turnKey{}).(*turn)
	if t == nil {
		return nil, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.uses == 0 {
		return nil, false
	}
	t.uses++
	return sync.OnceFunc(t.end), true
}

func (t *turn) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.uses--; t.uses == 0 {
		t.give()
	}
}

// Enter waits for a turn, at most for wait. Requests made with the returned
// context one after the other use this turn, and so does Enter with it: a turn
// that waited for another one could wait for itself. leave may be called twice.
func (p *Pool) Enter(ctx context.Context, c Class, wait time.Duration) (in context.Context, leave func(), err error) {
	if p == nil {
		return ctx, func() {}, nil
	}
	if done, ok := join(ctx); ok {
		return ctx, done, nil
	}
	w := &waiter{asker: askerOf(ctx), class: c, since: time.Now(), turn: make(chan struct{})}
	p.mu.Lock()
	p.queue = append(p.queue, w)
	p.next()
	p.mu.Unlock()
	late := time.NewTimer(wait)
	defer late.Stop()
	select {
	case <-w.turn:
	case <-ctx.Done():
		err = ctx.Err()
	case <-late.C:
		err = ErrBusy
	}
	if err != nil {
		p.gone(w)
		return ctx, func() {}, err
	}
	t := &turn{give: func() { p.give(w) }, uses: 1}
	return context.WithValue(ctx, turnKey{}, t), sync.OnceFunc(t.end), nil
}

// gone is somebody who waits no longer, also when their turn came just then.
func (p *Pool) gone(w *waiter) {
	p.mu.Lock()
	i := slices.Index(p.queue, w)
	if i >= 0 {
		p.queue = slices.Delete(p.queue, i, i+1)
	}
	p.mu.Unlock()
	if i < 0 {
		p.give(w)
	}
}

func (p *Pool) give(w *waiter) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held[w.class]--
	if p.by[w.business]--; p.by[w.business] == 0 {
		delete(p.by, w.business)
	}
	p.next()
}

// next gives turns while there are places. The lock is held.
func (p *Pool) next() {
	for {
		var first *waiter
		for _, w := range p.queue { // the oldest wins when nothing else decides
			if p.room(w.class) && (first == nil || p.before(w, first)) {
				first = w
			}
		}
		if first == nil {
			return
		}
		p.queue = slices.DeleteFunc(p.queue, func(w *waiter) bool { return w == first })
		p.held[first.class]++
		p.by[first.business]++
		p.clock++
		p.served[asker{business: first.business}] = p.clock
		p.served[first.asker] = p.clock
		close(first.turn)
	}
}

func (p *Pool) room(c Class) bool {
	all := 0
	for _, n := range p.held {
		all += n
	}
	if all >= p.most {
		return false
	}
	if c == Reply {
		return true
	}
	return all-p.held[Reply] < p.most-1 && (c == Read || p.held[c] == 0)
}

func (w *waiter) urgency() Class {
	if w.class != Reply && time.Since(w.since) >= patience {
		return Upload
	}
	return w.class
}

func (p *Pool) before(a, b *waiter) bool {
	return cmp.Or(
		cmp.Compare(a.urgency(), b.urgency()),
		cmp.Compare(p.by[a.business], p.by[b.business]),
		cmp.Compare(p.served[asker{business: a.business}], p.served[asker{business: b.business}]),
		cmp.Compare(p.served[a.asker], p.served[b.asker]),
	) < 0
}

// Through makes every request take a turn, or use the one its context has. The
// place is held until Chatwoot has answered, also when nobody waits for the
// answer any more: Chatwoot does not notice, and its thread is still at work.
func (p *Pool) Through(next http.RoundTripper) http.RoundTripper {
	if p == nil {
		return next
	}
	return &through{pool: p, next: next}
}

type through struct {
	pool *Pool
	next http.RoundTripper
}

func (h *through) RoundTrip(req *http.Request) (*http.Response, error) {
	_, done, err := h.pool.Enter(req.Context(), Read, time.Minute) // the caller's own limit is shorter
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	if req.Method == http.MethodGet {
		return h.read(req, done)
	}
	return h.change(req, done)
}

// change sends what may change something. It is never sent on behind the back
// of a caller who gave up, who then says that it was not sent. When Chatwoot
// stops working on it is not known, so the place is held as long as it may.
func (h *through) change(req *http.Request, done func()) (*http.Response, error) {
	res, err := h.next.RoundTrip(req)
	if err != nil && req.Context().Err() != nil {
		time.AfterFunc(answerLimit, done)
		return nil, err
	}
	return held(res, err, done)
}

type answer struct {
	res *http.Response
	err error
}

// read goes on without the caller until the answer begins.
func (h *through) read(req *http.Request, done func()) (*http.Response, error) {
	ctx, stop := context.WithCancel(context.WithoutCancel(req.Context()))
	late := time.AfterFunc(answerLimit, stop)
	answers := make(chan answer, 1)
	go func() {
		res, err := h.next.RoundTrip(req.WithContext(ctx))
		late.Stop()
		answers <- answer{res, err}
	}()
	select {
	case a := <-answers:
		stay := context.AfterFunc(req.Context(), stop) // the rest is for the caller, or for nobody
		return held(a.res, a.err, func() { stay(); stop(); done() })
	case <-req.Context().Done():
		go func() {
			if a := <-answers; a.err == nil {
				_ = a.res.Body.Close()
			}
			stop()
			done()
		}()
		return nil, req.Context().Err()
	}
}

// held keeps the place until the answer is read.
func held(res *http.Response, err error, done func()) (*http.Response, error) {
	if err != nil {
		done()
		return nil, err
	}
	res.Body = &body{ReadCloser: res.Body, end: done}
	return res, nil
}

type body struct {
	io.ReadCloser
	end func()
}

func (b *body) Close() error {
	defer b.end()
	return b.ReadCloser.Close()
}
