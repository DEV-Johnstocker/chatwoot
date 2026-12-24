// The form of the Inbox's reply box: a kind, the form's id, a text and perhaps
// one file. It is read part by part. The file goes to a temporary file that has
// no name any more, never into memory, and is received whole before Chatwoot
// hears of it: a slow phone keeps none of Chatwoot's threads.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
)

const (
	// maxTextPart is far more than any channel takes; a longer text is cut and
	// refused, so that the page can still show it.
	maxTextPart = 256 << 10
	maxWordPart = 64
	// maxDrain is how much of what is refused is still taken in: a small file
	// comes to its end and the connection lives on. The rest is not read.
	maxDrain = 1 << 20
	// maxSendBody is the largest file and everything around it.
	maxSendBody = inbox.MaxFile + 1<<20
	// maxStranger is what is taken in from somebody without a session.
	maxStranger = 256 << 10
	// uploadTime is how long a phone may take to send a file.
	uploadTime = 5 * time.Minute
	// Files being received or passed on. Each is up to inbox.MaxFile on disk.
	maxUploads         = 6
	maxBusinessUploads = 4
	maxOwnUploads      = 2
	// maxOwnSends is how many messages one person may have on their way.
	maxOwnSends = 3
	// Refused messages whose text is still read, to show it again. Each may
	// hold maxTextPart in memory.
	maxRefused    = 8
	maxOwnRefused = 2
	// refusedTime is how long a phone may take for one, and maxRefusedBody how
	// much of it is taken in.
	refusedTime    = 10 * time.Second
	maxRefusedBody = maxTextPart + maxDrain

	emptyFile = "This file is empty. Nothing was sent."
)

// slots counts what is going on, by names of our choice. The zero value is
// ready.
type slots struct {
	mu    sync.Mutex
	taken map[string]int
	ended chan struct{} // closed when places are free again; nil: nobody waits
}

// limit is how much may go on under one name.
type limit struct {
	name string
	most int
}

// start takes a place under every name, or none when one is full. done gives
// them back, once.
func (s *slots) start(limits ...limit) (done func(), ok bool) {
	done, _ = s.take(limits)
	return done, done != nil
}

// enter is start that waits for the places.
func (s *slots) enter(ctx context.Context, limits ...limit) (done func(), err error) {
	for {
		done, ended := s.take(limits)
		if done != nil {
			return done, nil
		}
		select {
		case <-ended:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *slots) take(limits []limit) (done func(), ended chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(limits, func(l limit) bool { return s.taken[l.name] >= l.most }) {
		if s.ended == nil {
			s.ended = make(chan struct{})
		}
		return nil, s.ended
	}
	if s.taken == nil {
		s.taken = map[string]int{}
	}
	for _, l := range limits {
		s.taken[l.name]++
	}
	return sync.OnceFunc(func() { s.leave(limits) }), nil
}

func (s *slots) leave(limits []limit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range limits {
		if s.taken[l.name]--; s.taken[l.name] == 0 {
			delete(s.taken, l.name)
		}
	}
	if s.ended != nil {
		close(s.ended)
		s.ended = nil
	}
}

// shares are the limits of what everybody shares: one business leaves room for
// the others, and one person for their colleagues.
func shares(who string, acct int64, all, business, own int) []limit {
	return []limit{{"all", all}, {"business " + strconv.FormatInt(acct, 10), business}, {"person " + who, own}}
}

func uploadLimits(who string, acct int64) []limit {
	return shares(who, acct, maxUploads, maxBusinessUploads, maxOwnUploads)
}

// refusedLimits has none for a business: with no place the refusal is still said.
func refusedLimits(who string) []limit {
	return []limit{{"all", maxRefused}, {"person " + who, maxOwnRefused}}
}

func sendLimit(who string) limit { return limit{who, maxOwnSends} }

// posted is what was sent. problem is why it cannot be, in words for T.
type posted struct {
	desk.Message
	problem string
	args    []any
	status  int
	hadFile bool // one was chosen, also when it was not received
	// aboutFile: problem already says what to do about it.
	aboutFile bool
	over      bool // the rest is not read
	late      bool // the time was up before all of it came
	seen      []string
	closers   []func()
}

func (f *posted) close() {
	for _, c := range slices.Backward(f.closers) {
		c()
	}
}

func (f *posted) refuse(status int, problem string, args ...any) {
	f.status, f.problem, f.args = status, problem, args
}

var formIDRE = regexp.MustCompile(`^[A-Z2-7]{26}$`) // rand.Text

// readSendForm reads the form. status is what a form that this page never sends
// is answered with, else 0. Nothing is taken for granted: a field that is
// missing, unknown or there twice could make a note a reply.
//
// Without keep the message is refused already: only its text is read, to show it
// again. Nothing is read after a refusal, so the form's text comes before its file.
func (h *Handler) readSendForm(w http.ResponseWriter, r *http.Request, acct int64, keep bool) (f *posted, status int) {
	f = &posted{}
	most, given, answer := int64(maxSendBody), uploadTime, uploadTime+2*fileActTime
	if !keep {
		most, given, answer = maxRefusedBody, refusedTime, refusedTime+2*inboxTimeout
	}
	r.Body = http.MaxBytesReader(w, timedBody{r.Body, &f.late}, most)
	parts, err := r.MultipartReader()
	if err != nil {
		return f, http.StatusUnsupportedMediaType
	}
	until := http.NewResponseController(w) // not every writer has deadlines; the server's own hold then
	_ = until.SetReadDeadline(time.Now().Add(given))
	_ = until.SetWriteDeadline(time.Now().Add(answer))
	for f.problem == "" && !f.over {
		part, err := parts.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || !h.readPart(f, part, asker(r), acct, keep) {
			return f, http.StatusBadRequest
		}
	}
	if !f.complete() {
		return f, http.StatusBadRequest
	}
	return f, 0
}

// timedBody notes when a body did not come in time.
type timedBody struct {
	io.ReadCloser
	late *bool
}

func (b timedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	*b.late = *b.late || errors.Is(err, os.ErrDeadlineExceeded)
	return n, err
}

func (h *Handler) readPart(f *posted, part *multipart.Part, who string, acct int64, keep bool) bool {
	name := part.FormName()
	if slices.Contains(f.seen, name) || slices.Contains(f.seen, "file") { // the file is the last one
		return false
	}
	f.seen = append(f.seen, name)
	switch name {
	case "kind":
		word, ok := readWord(part)
		f.Kind = desk.Kind(word)
		return ok
	case "id":
		word, ok := readWord(part)
		f.Form = word
		return ok
	case "text":
		return f.readText(part)
	case "file":
		if f.hadFile = part.FileName() != ""; keep {
			h.readFile(f, part, who, acct)
		} else {
			f.over = true
			drain(part)
		}
		return true
	}
	return false
}

func (f *posted) complete() bool {
	for _, name := range []string{"kind", "id", "text"} {
		if !slices.Contains(f.seen, name) {
			return false
		}
	}
	return (f.Kind == desk.Reply || f.Kind == desk.Note) && formIDRE.MatchString(f.Form)
}

func readWord(part io.Reader) (string, bool) {
	b, err := io.ReadAll(io.LimitReader(part, maxWordPart+1))
	return string(b), err == nil && len(b) <= maxWordPart
}

func (f *posted) readText(part io.Reader) bool {
	b, err := io.ReadAll(io.LimitReader(part, maxTextPart))
	if err != nil {
		return false
	}
	if left, _ := io.Copy(io.Discard, io.LimitReader(part, maxDrain)); left > 0 {
		f.refuse(http.StatusRequestEntityTooLarge, "This message is much too long. It was not sent.")
		for len(b) > 0 && !utf8.Valid(b) { // cut inside a letter
			b = b[:len(b)-1]
		}
	}
	f.Text = strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n"))
	return utf8.ValidString(f.Text) && !strings.ContainsRune(f.Text, 0)
}

// readFile keeps the file for as long as the request lasts. A box without a
// file chosen sends a part without a name.
func (h *Handler) readFile(f *posted, part *multipart.Part, who string, acct int64) {
	defer drain(part)
	if part.FileName() == "" {
		return
	}
	done, ok := h.Inbox.uploads.start(uploadLimits(who, acct)...)
	if !ok {
		f.refuse(http.StatusServiceUnavailable, "Other files are being sent right now. This try was not sent. Look in the chat before you send it again.")
		return
	}
	f.closers = append(f.closers, done)
	file, err := unnamedFile()
	if err != nil {
		h.fileNotKept(f, err)
		return
	}
	f.closers = append(f.closers, func() { _ = file.Close() })
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, sum), io.LimitReader(part, inbox.MaxFile+1))
	switch {
	case err != nil:
		h.fileNotKept(f, err)
	case n > inbox.MaxFile:
		f.refuse(http.StatusRequestEntityTooLarge, "Files can have up to %s. Nothing was sent.", fileSize(inbox.MaxFile))
		f.aboutFile = true
	case n == 0:
		f.refuse(http.StatusUnprocessableEntity, emptyFile)
		f.aboutFile = true
	default:
		h.attach(f, part, file, n, hex.EncodeToString(sum.Sum(nil)))
	}
}

func (h *Handler) attach(f *posted, part *multipart.Part, file *os.File, size int64, sum string) {
	begin := make([]byte, 512)
	n, err := file.ReadAt(begin, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		h.fileNotKept(f, err)
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		h.fileNotKept(f, err)
		return
	}
	f.File = &desk.File{Name: cmp.Or(chatwoot.CleanFileName(rawFileName(part)), "file"), Type: fileType(begin[:n], part.Header.Get("Content-Type")), Size: size, Sum: sum, Body: file}
}

// rawFileName is the name as it was sent: Part.FileName cuts it at a slash
// only, and CleanFileName knows the other systems' too.
func rawFileName(part *multipart.Part) string {
	_, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
	if err != nil {
		return ""
	}
	return params["filename"]
}

func (h *Handler) fileNotKept(f *posted, err error) {
	var path *os.PathError
	if errors.As(err, &path) { // the path is ours, but says nothing
		err = path.Err
	}
	h.Logger.Warn("inbox: file not received", "error", err)
	f.refuse(http.StatusBadGateway, "The file could not be received. Nothing was sent. Choose it again.")
	f.aboutFile = true
}

// vague are the types that say little about a file; then what the browser says
// counts, for example for a Word document, which is a zip.
var vague = []string{"application/octet-stream", "application/zip", "text/plain"}

// fileType is what a file's bytes say it is. Chatwoot decides by it whether a
// customer gets a picture or a file.
func fileType(begin []byte, claimed string) string {
	kind, _, _ := mime.ParseMediaType(http.DetectContentType(begin))
	if !slices.Contains(vague, kind) {
		return kind
	}
	if said, _, err := mime.ParseMediaType(claimed); err == nil && strings.Contains(said, "/") {
		return said
	}
	return kind
}

// drain takes in the rest of what somebody sends, within limits.
func drain(r io.Reader) { _, _ = io.Copy(io.Discard, io.LimitReader(r, maxDrain)) }

func newInboxBox(lang string, c inbox.Chat, kind desk.Kind) *inboxBox {
	b := &inboxBox{Kind: kind, ID: rand.Text(), MaxFile: inbox.MaxFileFor(c.Channel)}
	if kind == desk.Note {
		b.Label, b.Hint, b.Button, b.Busy = tr(lang, "Private note"), tr(lang, "Only your team sees this note"), tr(lang, "Add note"), tr(lang, "Adding…")
	} else {
		b.Label, b.Button, b.Busy = tr(lang, "Reply"), tr(lang, "Send"), tr(lang, "Sending…")
		b.Hint = tr(lang, "Write a reply to %s", customerName(lang, c.Name))
	}
	b.TooBig = tr(lang, "%s takes files up to %s. Choose a smaller one.", tr(lang, channelLooks[c.Channel].name), fileSize(b.MaxFile))
	return b
}
