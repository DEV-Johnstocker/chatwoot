package inbox

import (
	"cmp"
	"context"
	"maps"
	"sync"
	"time"
)

// maxKept bounds a cache; when it is full, everything goes.
const maxKept = 256

// cache keeps answers for a moment and lets everybody who asks the same thing
// at the same time wait for one answer, however long that takes. Failures are
// not kept, and an answer leaves memory when it has run out: it may hold what
// customers wrote.
type cache[K comparable, V any] struct {
	keep time.Duration
	long func(V) time.Duration // overrides keep for some answers; may be nil
	most int                   // answers, when not maxKept
	mu   sync.Mutex
	m    map[K]*entry[V]
}

type entry[V any] struct {
	began  time.Time // by the clock of who asked
	until  time.Time // zero while it is being loaded
	done   chan struct{}
	v      V
	err    error
	asking int // who still waits for it
	stop   context.CancelFunc
}

// get returns the kept answer for k or loads it. The load goes on when the one
// who asked first leaves, and stops when nobody waits for it any more.
func (c *cache[K, V]) get(ctx context.Context, k K, now time.Time, load func(context.Context) (V, error)) (V, error) {
	c.mu.Lock()
	e := c.m[k]
	if e == nil || !e.until.IsZero() && !now.Before(e.until) {
		e = &entry[V]{began: now, done: make(chan struct{})}
		if c.m == nil {
			c.m = map[K]*entry[V]{}
		}
		if len(c.m) >= cmp.Or(c.most, maxKept) {
			clear(c.m)
		}
		c.m[k] = e
		var its context.Context
		its, e.stop = context.WithTimeout(context.WithoutCancel(ctx), loadTimeout)
		go c.load(its, k, e, load)
	}
	e.asking++
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.v, e.err
	case <-ctx.Done():
		c.left(k, e)
		var none V
		return none, ctx.Err()
	}
}

// kept is the answer for k if there is one. It asks nothing.
func (c *cache[K, V]) kept(k K, now time.Time) (v V, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.m[k]; e != nil && !e.until.IsZero() && now.Before(e.until) {
		return e.v, true
	}
	return v, false
}

// left is one who waited for e no longer waiting.
func (c *cache[K, V]) left(k K, e *entry[V]) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.asking--; e.asking == 0 && e.until.IsZero() {
		c.drop(k, e) // the next one to ask begins again
		e.stop()
	}
}

func (c *cache[K, V]) load(ctx context.Context, k K, e *entry[V], load func(context.Context) (V, error)) {
	defer e.stop()
	began := time.Now()
	v, err := load(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(e.done)
	if e.v, e.err = v, err; err != nil {
		c.drop(k, e)
		return
	}
	keep := c.keep
	if c.long != nil {
		keep = max(keep, c.long(v))
	}
	e.until = e.began.Add(keep)
	time.AfterFunc(keep-time.Since(began), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.drop(k, e)
	})
}

// drop is called with the lock held; k may hold a newer answer by now.
func (c *cache[K, V]) drop(k K, e *entry[V]) {
	if c.m[k] == e {
		delete(c.m, k)
	}
}

// forget drops the answers for the keys that match, also those still being
// loaded: they may have been asked before the change.
func (c *cache[K, V]) forget(match func(K) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maps.DeleteFunc(c.m, func(k K, _ *entry[V]) bool { return match(k) })
}
