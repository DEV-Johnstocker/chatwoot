package media

// Opening a file a customer or staff sent, for a person to see on the Inbox
// page. Only Chatwoot's file store is read, and nothing says who is asking: the
// address itself is the key, so it is never logged either.
// Issue: DEV-Johnstocker/chatwoot#1

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// fileStore is where Chatwoot (Active Storage) serves files.
const fileStore = "/rails/active_storage/"

// ErrTooBig is a file over MaxBytes.
var ErrTooBig = errors.New("file is too big")

// Open starts reading a stored file. Unlike Fetch it takes only addresses of
// the file store, on every redirect too, does not keep the file in memory, and
// does not ask twice. The reader fails with ErrTooBig once MaxBytes are read
// and more follows.
func (f *Fetcher) Open(ctx context.Context, raw string) (io.ReadCloser, error) {
	if err := f.stored(raw); err != nil {
		return nil, err
	}
	client := f.client()
	follow := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !inFileStore(req.URL) {
			return errors.New("redirect out of the file store")
		}
		return follow(req, via)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.internal(raw), nil)
	if err != nil {
		return nil, errors.New("bad file address")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("file could not be read") // the raw error carries the address
	}
	switch {
	case res.StatusCode != http.StatusOK:
		err = errors.New("file store answered " + http.StatusText(res.StatusCode))
	case res.ContentLength > f.MaxBytes:
		err = ErrTooBig
	}
	if err != nil {
		res.Body.Close()
		return nil, err
	}
	return &bounded{ReadCloser: res.Body, left: f.MaxBytes}, nil
}

// Stored reports whether Open would ask for this address. Pictures of some
// channels stay with the channel (Instagram) and cannot be opened here.
func (f *Fetcher) Stored(raw string) bool { return f.stored(raw) == nil }

func (f *Fetcher) stored(raw string) error {
	if err := f.allowed(raw); err != nil {
		return err
	}
	if u, err := url.Parse(raw); err != nil || !inFileStore(u) {
		return errors.New("not an address of the file store")
	}
	return nil
}

// inFileStore checks the decoded path, so that %2e%2e is no way out.
func inFileStore(u *url.URL) bool {
	return strings.HasPrefix(u.Path, fileStore) && path.Clean(u.Path) == u.Path
}

// bounded reads at most left bytes and fails when there are more.
type bounded struct {
	io.ReadCloser
	left int64
}

func (b *bounded) Read(p []byte) (int, error) {
	if b.left <= 0 {
		var one [1]byte
		if n, err := b.ReadCloser.Read(one[:]); n == 0 {
			return 0, err
		}
		return 0, ErrTooBig
	}
	n, err := b.ReadCloser.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	return n, err
}
