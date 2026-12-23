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
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/media"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// fileCSP keeps a file opened by itself from doing anything.
const fileCSP = "default-src 'none'; sandbox; frame-ancestors 'none'"

const downloadType = "application/octet-stream"

// shownPictures are the types a browser may draw. SVG is not one: it can hold
// scripts and links.
var shownPictures = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

const (
	// readAhead is what is kept in memory. A larger file goes to disk, and
	// waits for a turn among the slow things (turns.Slow): one at a time.
	readAhead = 1 << 20
	// fileWait is how long a file waits for its turn, and for a place on disk.
	fileWait = 15 * time.Second
	// fetchTime is how long Chatwoot may take to give a whole file.
	fetchTime = time.Minute
	// A phone has chunkTime for each fileChunk, so one that has left does not
	// hold the file for long.
	chunkTime = time.Minute
	fileChunk = 256 << 10
	// sendTime is how long a phone may take for a whole file: the largest one
	// needs 70 KB a second. Its place on disk is for somebody else after that.
	sendTime = 10 * time.Minute
	// Files on disk on their way to people: in all, of one business and of one
	// person. Each is up to media.Fetcher.MaxBytes.
	maxKept         = 6
	maxBusinessKept = 4
	maxOwnKept      = 2
)

// errLarger is a file that is more than readAhead and has no place on disk yet.
var errLarger = errors.New("a larger file than expected")

// fileSlots bounds the files on disk. The zero value is ready.
type fileSlots struct {
	mu    sync.Mutex
	all   int
	by    map[string]int
	in    map[int64]int // by business
	ended chan struct{} // closed when a place is free again
}

func (s *fileSlots) take(acct int64, who string) (ok bool, ended chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by == nil {
		s.by, s.in, s.ended = map[string]int{}, map[int64]int{}, make(chan struct{})
	}
	if s.all >= maxKept || s.in[acct] >= maxBusinessKept || s.by[who] >= maxOwnKept {
		return false, s.ended
	}
	s.all++
	s.by[who]++
	s.in[acct]++
	return true, nil
}

// enter waits for a place; done gives it back, once.
func (s *fileSlots) enter(ctx context.Context, acct int64, who string) (done func(), err error) {
	for {
		ok, ended := s.take(acct, who)
		if ok {
			return sync.OnceFunc(func() { s.leave(acct, who) }), nil
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *fileSlots) leave(acct int64, who string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all--
	if s.by[who]--; s.by[who] == 0 {
		delete(s.by, who)
	}
	if s.in[acct]--; s.in[acct] == 0 {
		delete(s.in, acct)
	}
	close(s.ended)
	s.ended = make(chan struct{})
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
	patient(w)
	got, err := h.fetchFile(h.asking(r.Context(), r, a), a.acct, asker(r), r.URL.Query().Get("size"), f)
	switch {
	case errors.Is(err, turns.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		h.filesBusy(w, a, err)
		return
	case err != nil:
		h.fileFailed(w, a, err)
		return
	}
	defer got.done()
	head := make([]byte, 512)
	n, _ := io.ReadFull(got, head) // shorter files are files too
	head = head[:n]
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
	if err := sendSlowly(w, io.MultiReader(bytes.NewReader(head), got), time.Now().Add(sendTime)); err != nil {
		if r.Context().Err() == nil {
			h.inboxFailed(a, err)
		}
		panic(http.ErrAbortHandler) // half a file must not look like a whole one
	}
}

// patient gives a file the time to wait for its turn and to be read. The server
// watches the connection while it answers, and would take its limit for reading
// a request as the visitor leaving. Tests' recorders have no limits to change.
func patient(w http.ResponseWriter) {
	conn := http.NewResponseController(w)
	_ = conn.SetReadDeadline(time.Time{})
	_ = conn.SetWriteDeadline(time.Now().Add(2*(2*fileWait+fetchTime) + chunkTime))
}

// sendSlowly copies the file with a time limit for each piece in place of the
// server's limit for a whole answer, and until end at the latest.
func sendSlowly(w http.ResponseWriter, body io.Reader, end time.Time) error {
	conn := http.NewResponseController(w)
	for {
		piece := time.Now().Add(chunkTime)
		if end.Before(piece) {
			piece = end
		}
		_ = conn.SetWriteDeadline(piece)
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
	ctx, cancel := context.WithTimeout(h.asking(ctx, r, a), inboxTimeout)
	defer cancel()
	if _, err := h.openChat(ctx, a, h.chatUser(ctx, r)); err != nil {
		return inbox.File{}, err
	}
	m, f, err := h.Inbox.Chats.File(ctx, a.acct, a.chat, message, file)
	if err == nil && (len(h.shownTo(ctx, r, a, []inbox.Message{m})) == 0 || !h.Inbox.Files.Stored(f.URL)) {
		return inbox.File{}, inbox.ErrNotFound
	}
	return f, err
}

// fetched is a whole file, in memory or on disk.
type fetched struct {
	io.Reader
	done func()
}

// fetchFile reads the small picture when that is asked for and there is one,
// else the file. Chatwoot is done with it before the phone gets any of it, so a
// slow phone holds none of Chatwoot's threads.
func (h *Handler) fetchFile(ctx context.Context, acct int64, who, size string, f inbox.File) (fetched, error) {
	if size == "small" && h.Inbox.Files.Stored(f.Small) {
		got, err := h.fetch(ctx, acct, who, f.Small, turns.Read)
		if err == nil || errors.Is(err, turns.ErrBusy) || ctx.Err() != nil {
			return got, err
		}
	}
	if f.Size > 0 && f.Size <= readAhead {
		if got, err := h.fetch(ctx, acct, who, f.URL, turns.Read); !errors.Is(err, errLarger) {
			return got, err
		}
	}
	return h.fetch(ctx, acct, who, f.URL, turns.Slow)
}

func (h *Handler) fetch(ctx context.Context, acct int64, who, address string, class turns.Class) (got fetched, err error) {
	got.done = func() {}
	if class == turns.Slow {
		waiting, cancel := context.WithTimeout(ctx, fileWait)
		defer cancel()
		if got.done, err = h.Inbox.files.enter(waiting, acct, who); err != nil {
			return fetched{}, err
		}
	}
	defer func() {
		if err != nil {
			got.done()
		}
	}()
	ctx, leave, err := h.Inbox.Turns.Enter(ctx, class, fileWait)
	if err != nil {
		return got, err
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	body, err := h.Inbox.Files.Open(ctx, address)
	if err != nil {
		return got, err
	}
	defer body.Close()
	var begin bytes.Buffer
	if _, err = io.CopyN(&begin, body, readAhead+1); errors.Is(err, io.EOF) { // that was all of it
		got.Reader = &begin
		return got, nil
	}
	if err != nil {
		return got, err
	}
	if class != turns.Slow {
		return got, errLarger
	}
	file, err := unnamedFile()
	if err != nil {
		return got, err
	}
	place := got.done
	got.Reader, got.done = file, func() { _ = file.Close(); place() }
	if _, err = io.Copy(file, io.MultiReader(&begin, body)); err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	return got, err
}

// unnamedFile is a temporary file that is gone when it is closed, whatever
// happens to us. Its errors do not carry the path.
func unnamedFile() (*os.File, error) {
	file, err := os.CreateTemp("", "pronto-inbox-")
	if err == nil {
		if err = os.Remove(file.Name()); err == nil {
			return file, nil
		}
		_ = file.Close()
	}
	var path *os.PathError
	if errors.As(err, &path) {
		err = path.Err
	}
	return nil, err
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
