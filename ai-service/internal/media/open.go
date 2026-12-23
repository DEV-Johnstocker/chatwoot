package media

// Opening a file a customer or staff sent, for a person to see on the Inbox
// page. Only Chatwoot's file store is read, and nothing says who is asking: the
// address itself is the key, so it is never logged either.
//
// Chatwoot writes addresses that lead to where the file is kept
// (/redirect/...): its own disk, or a cloud storage on another host. The same
// address with /proxy/ has Chatwoot read the file and pass it on, so no other
// host is ever asked, whatever storage it uses.
// Issue: DEV-Johnstocker/chatwoot#1

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// fileStore is where Chatwoot (Active Storage) serves files.
const fileStore = "/rails/active_storage/"

// ErrTooBig is a file over MaxBytes.
var ErrTooBig = errors.New("file is too big")

var errStopped = errors.New("the file store stopped sending")

// openTransport has a limit for each step and none for the whole: a large file
// on a slow phone takes minutes.
var openTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 5 * time.Second
	return t
}()

// Open starts reading a stored file. Unlike Fetch it takes only addresses of
// the file store, follows no redirect, does not keep the file in memory and
// does not ask twice. It gives up when nothing arrives for Idle; how long the
// caller takes between reads does not count. The reader fails with ErrTooBig
// once MaxBytes are read and more follows.
func (f *Fetcher) Open(ctx context.Context, raw string) (io.ReadCloser, error) {
	link, err := f.stored(raw)
	if err != nil {
		return nil, err
	}
	idle := f.Idle
	if idle <= 0 {
		idle = 20 * time.Second
	}
	ctx, stop := context.WithCancelCause(ctx)
	b := &stream{ctx: ctx, stop: stop, idle: idle, left: f.MaxBytes}
	b.timer = time.AfterFunc(idle, func() { stop(errStopped) })
	res, err := f.ask(ctx, link)
	b.timer.Stop()
	if err != nil {
		stop(nil)
		return nil, err
	}
	b.body = res.Body
	switch {
	case res.StatusCode != http.StatusOK:
		err = errors.New("file store answered " + http.StatusText(res.StatusCode))
	case res.ContentLength > f.MaxBytes:
		err = ErrTooBig
	}
	if err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func (f *Fetcher) ask(ctx context.Context, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.internal(link), nil)
	if err != nil {
		return nil, errors.New("bad file address")
	}
	client := http.Client{Transport: openTransport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if f.Client != nil && f.Client.Transport != nil {
		client.Transport = f.Client.Transport
	}
	if f.Through != nil {
		client.Transport = f.Through(client.Transport)
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("file could not be read") // the raw error carries the address
	}
	return res, nil
}

// Stored reports whether Open would ask for this address. Pictures of some
// channels stay with the channel (Instagram) and cannot be opened here.
func (f *Fetcher) Stored(raw string) bool { _, err := f.stored(raw); return err == nil }

// stored is the address that Chatwoot answers with the file itself.
func (f *Fetcher) stored(raw string) (string, error) {
	if err := f.allowed(raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	// The decoded path is checked too, so that %2e%2e is no way out.
	if err == nil && path.Clean(u.Path) == u.Path {
		for _, kind := range []string{"blobs", "representations"} {
			for _, how := range []string{"redirect", "proxy"} {
				if key, ok := strings.CutPrefix(u.EscapedPath(), fileStore+kind+"/"+how+"/"); ok && key != "" {
					link := u.Scheme + "://" + u.Host + fileStore + kind + "/proxy/" + key
					if u.RawQuery != "" {
						link += "?" + u.RawQuery
					}
					return link, nil
				}
			}
		}
	}
	return "", errors.New("not an address of the file store")
}

// stream reads at most left bytes and fails when there are more, or when none
// come for a while.
type stream struct {
	body  io.ReadCloser
	ctx   context.Context
	stop  context.CancelCauseFunc
	timer *time.Timer
	idle  time.Duration
	left  int64
}

func (s *stream) Close() error {
	s.timer.Stop()
	s.stop(nil)
	return s.body.Close()
}

func (s *stream) Read(p []byte) (int, error) {
	if s.left <= 0 {
		var one [1]byte
		if n, err := s.read(one[:]); n == 0 {
			return 0, err
		}
		return 0, ErrTooBig
	}
	n, err := s.read(p[:min(int64(len(p)), s.left)])
	s.left -= int64(n)
	return n, err
}

func (s *stream) read(p []byte) (int, error) {
	s.timer.Reset(s.idle)
	n, err := s.body.Read(p)
	s.timer.Stop()
	if err != nil && errors.Is(context.Cause(s.ctx), errStopped) {
		err = errStopped
	}
	return n, err
}
