package inbox

import (
	"context"
	"sync"
	"time"
)

// maxKept bounds each cache; when it is full, what is no longer fresh goes,
// and then everything.
const maxKept = 256

// cache keeps answers for a moment and lets everybody who asks the same thing
// at the same time wait for one answer. Failures are not kept.
type cache[K comparable, V any] struct {
	keep time.Duration
	mu   sync.Mutex
	m    map[K]*entry[V]
}

type entry[V any] struct {
	at   time.Time
	done chan struct{} // closed once v and err are set
	v    V
	err  error
}

// get returns the kept answer for k or loads it. The load goes on when the one
// who asked first leaves, since others may be waiting for it.
func (c *cache[K, V]) get(ctx context.Context, k K, now time.Time, load func(context.Context) (V, error)) (V, error) {
	c.mu.Lock()
	e := c.m[k]
	if e == nil || now.Sub(e.at) >= c.keep {
		e = &entry[V]{at: now, done: make(chan struct{})}
		c.makeRoom(now)
		c.m[k] = e
		go c.load(context.WithoutCancel(ctx), k, e, load)
	}
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.v, e.err
	case <-ctx.Done():
		var none V
		return none, ctx.Err()
	}
}

func (c *cache[K, V]) load(ctx context.Context, k K, e *entry[V], load func(context.Context) (V, error)) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	v, err := load(ctx)
	c.mu.Lock()
	if e.v, e.err = v, err; err != nil && c.m[k] == e {
		delete(c.m, k)
	}
	c.mu.Unlock()
	close(e.done)
}

// makeRoom is called with the lock held.
func (c *cache[K, V]) makeRoom(now time.Time) {
	if c.m == nil {
		c.m = map[K]*entry[V]{}
	}
	if len(c.m) < maxKept {
		return
	}
	for k, e := range c.m {
		if now.Sub(e.at) >= c.keep {
			delete(c.m, k)
		}
	}
	if len(c.m) >= maxKept {
		clear(c.m)
	}
}
