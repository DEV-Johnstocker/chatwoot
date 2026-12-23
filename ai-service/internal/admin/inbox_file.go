// Pictures and files of a chat. The browser asks Pronto, which finds the file
// through its message in that chat, reads it from Chatwoot's file store and
// passes it on: customers' files need no address of Chatwoot, and an address
// from outside never says what to read.
//
// The bytes come from strangers. Only four kinds of picture, known by their
// first bytes, are shown; everything else is a download, whatever it is called.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/media"
)

// fileCSP keeps a file opened by itself from doing anything.
const fileCSP = "default-src 'none'; sandbox; frame-ancestors 'none'"

const downloadType = "application/octet-stream"

// shownPictures are the types a browser may draw. SVG is not one: it can hold
// scripts and links.
var shownPictures = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

const (
	// readAhead is read before the browser gets anything. Most pictures end
	// within it, and Chatwoot is done with them however slow the phone is.
	readAhead = 1 << 20
	// Files read at once. Chatwoot answers five requests at a time in
	// PRODUCTION, and one file occupies one of them.
	maxOpening = 2 // up to readAhead; the others wait
	maxLarge   = 2 // beyond it, one of them for one person; the others are told
	// openingWait is how long a file waits for its turn.
	openingWait = 15 * time.Second
	// A large file has fileTime in all, and chunkTime for each fileChunk: a
	// phone that takes 5 KB a second still gets it, one that has left does not
	// hold it.
	fileTime  = 15 * time.Minute
	chunkTime = time.Minute
	fileChunk = 256 << 10
)

// fileQueue keeps files from taking all of Chatwoot. The zero value is ready.
type fileQueue struct {
	once    sync.Once
	opening chan struct{}
	mu      sync.Mutex
	large   map[string]bool // by who loads it
}

// open waits for a turn; done ends it and may be called twice.
func (q *fileQueue) open(ctx context.Context) (done func(), err error) {
	q.once.Do(func() { q.opening = make(chan struct{}, maxOpening) })
	ctx, cancel := context.WithTimeout(ctx, openingWait)
	defer cancel()
	select {
	case q.opening <- struct{}{}:
		return sync.OnceFunc(func() { <-q.opening }), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// startLarge reports whether who may load a large file now.
func (q *fileQueue) startLarge(who string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.large[who] || len(q.large) >= maxLarge {
		return false
	}
	if q.large == nil {
		q.large = map[string]bool{}
	}
	q.large[who] = true
	return true
}

func (q *fileQueue) endLarge(who string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.large, who)
}

func (q *fileQueue) loading() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.large)
}

// asker names who sent the request, for limits: the person, or everybody who
// signs in without one.
func asker(r *http.Request) string {
	p, _ := personOf(r)
	return strconv.FormatInt(p.ID, 10)
}

func (h *Handler) inboxFile(w http.ResponseWriter, r *http.Request) {
	a, ok := h.readAsk(r)
	message, okMessage := formAccount(r.PathValue("message"))
	file, okFile := formAccount(r.PathValue("file"))
	if !ok || !okMessage || !okFile || h.Inbox == nil || h.Inbox.Files == nil {
		http.NotFound(w, r)
		return
	}
	f, err := h.findFile(r.Context(), r, a, message, file)
	switch {
	case errors.Is(err, inbox.ErrNotFound), errors.Is(err, inbox.ErrNotConnected):
		http.NotFound(w, r)
		return
	case err != nil:
		h.inboxFailed(a, err)
		http.Error(w, "the file cannot be reached right now", http.StatusServiceUnavailable)
		return
	}
	opened, err := h.Inbox.files.open(r.Context())
	if err != nil {
		h.filesBusy(w, a, err)
		return
	}
	defer opened()
	ctx, cancel := context.WithTimeout(r.Context(), fileTime)
	defer cancel()
	size := r.URL.Query().Get("size")
	body, err := h.openFile(ctx, size, f)
	if err != nil {
		h.fileFailed(w, a, err)
		return
	}
	defer body.Close()
	// Read before anything is sent, so that a file that fails here is an error.
	var start bytes.Buffer
	_, err = io.CopyN(&start, body, readAhead)
	switch {
	case errors.Is(err, io.EOF): // that was all of it
		body.Close()
		body = http.NoBody
	case err != nil:
		h.fileFailed(w, a, err)
		return
	case !h.Inbox.files.startLarge(asker(r)):
		h.filesBusy(w, a, nil)
		return
	default:
		defer h.Inbox.files.endLarge(asker(r))
	}
	opened()
	head := start.Bytes()[:min(start.Len(), 512)]
	kind, how := http.DetectContentType(head), "inline"
	if !slices.Contains(shownPictures, kind) {
		kind, how = downloadType, "attachment"
	}
	name := f.Name
	if name == "" {
		name = "file"
	}
	hd := w.Header()
	hd.Set("Content-Type", kind)
	hd.Set("Content-Disposition", mime.FormatMediaType(how, map[string]string{"filename": name}))
	hd.Set("Content-Security-Policy", fileCSP)
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	if err := sendSlowly(w, io.MultiReader(&start, body)); err != nil {
		if r.Context().Err() == nil {
			h.inboxFailed(a, err)
		}
		panic(http.ErrAbortHandler) // half a file must not look like a whole one
	}
}

// sendSlowly copies the file with a time limit for each piece in place of the
// server's limit for a whole answer.
func sendSlowly(w http.ResponseWriter, body io.Reader) error {
	conn := http.NewResponseController(w)
	// The server watches the connection while it answers, and would take the
	// limit for reading a request as the visitor leaving. Tests' recorders have
	// no limits to change.
	_ = conn.SetReadDeadline(time.Time{})
	for {
		_ = conn.SetWriteDeadline(time.Now().Add(chunkTime))
		if _, err := io.CopyN(w, body, fileChunk); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// findFile is the file if it is in that message of a chat this person may see.
func (h *Handler) findFile(ctx context.Context, r *http.Request, a inboxAsk, message, file int64) (inbox.File, error) {
	ctx, cancel := context.WithTimeout(ctx, inboxTimeout)
	defer cancel()
	if _, err := h.openChat(ctx, a, h.chatUser(ctx, r)); err != nil {
		return inbox.File{}, err
	}
	f, err := h.Inbox.Chats.File(ctx, a.acct, a.chat, message, file)
	if err == nil && !h.Inbox.Files.Stored(f.URL) {
		return inbox.File{}, inbox.ErrNotFound
	}
	return f, err
}

// openFile opens the small picture when that is asked for and there is one.
func (h *Handler) openFile(ctx context.Context, size string, f inbox.File) (io.ReadCloser, error) {
	if size == "small" && h.Inbox.Files.Stored(f.Small) {
		if body, err := h.Inbox.Files.Open(ctx, f.Small); err == nil {
			return body, nil
		}
	}
	return h.Inbox.Files.Open(ctx, f.URL)
}

func (h *Handler) fileFailed(w http.ResponseWriter, a inboxAsk, err error) {
	h.inboxFailed(a, err)
	if errors.Is(err, media.ErrTooBig) {
		http.Error(w, "the file is too big to open here", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "the file could not be opened", http.StatusBadGateway)
}

// filesBusy answers a file whose turn did not come.
func (h *Handler) filesBusy(w http.ResponseWriter, a inboxAsk, err error) {
	if !errors.Is(err, context.Canceled) {
		h.Logger.Warn("inbox: too many files at once", "account_id", a.acct, "conversation_id", a.chat)
	}
	w.Header().Set("Retry-After", "30")
	http.Error(w, "other files are being loaded; try again in a moment", http.StatusServiceUnavailable)
}
