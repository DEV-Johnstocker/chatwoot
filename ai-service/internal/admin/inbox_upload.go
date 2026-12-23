// The form of the Inbox's reply box: a kind, the form's id, a text and perhaps
// one file. It is read part by part. The file goes to a temporary file that has
// no name any more, never into memory, and is received whole before Chatwoot
// hears of it: a slow phone keeps none of Chatwoot's threads.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"cmp"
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
	// maxDrain is how much of a file that is refused is still taken in: a
	// browser shows no answer before it has sent everything.
	maxDrain = 100 << 20
	// uploadTime is how long a phone may take to send a file.
	uploadTime = 5 * time.Minute
	// Files being received or passed on. Each is up to inbox.MaxFile on disk.
	maxUploads    = 6
	maxOwnUploads = 2

	emptyFile = "This file is empty. Nothing was sent."
)

// uploadSlots bounds the files on disk. The zero value is ready.
type uploadSlots struct {
	mu  sync.Mutex
	all int
	by  map[string]int
}

func (s *uploadSlots) start(who string) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.all >= maxUploads || s.by[who] >= maxOwnUploads {
		return nil, false
	}
	if s.by == nil {
		s.by = map[string]int{}
	}
	s.all++
	s.by[who]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.all--
		if s.by[who]--; s.by[who] == 0 {
			delete(s.by, who)
		}
	}, true
}

// posted is what was sent. problem is why it cannot be, in words for T.
type posted struct {
	desk.Message
	problem string
	args    []any
	status  int
	hadFile bool // one was chosen, also when it was not received
	// aboutFile: problem already says what to do about it.
	aboutFile bool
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
func (h *Handler) readSendForm(w http.ResponseWriter, r *http.Request) (f *posted, status int) {
	f = &posted{}
	parts, err := r.MultipartReader()
	if err != nil {
		return f, http.StatusUnsupportedMediaType
	}
	until := http.NewResponseController(w) // not every writer has deadlines; the server's own hold then
	_ = until.SetReadDeadline(time.Now().Add(uploadTime))
	_ = until.SetWriteDeadline(time.Now().Add(uploadTime + 2*fileActTime))
	for {
		part, err := parts.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil || !h.readPart(f, part, asker(r)) {
			return f, http.StatusBadRequest
		}
	}
	if !f.complete() {
		return f, http.StatusBadRequest
	}
	return f, 0
}

func (h *Handler) readPart(f *posted, part *multipart.Part, who string) bool {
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
		h.readFile(f, part, who)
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
func (h *Handler) readFile(f *posted, part *multipart.Part, who string) {
	defer drain(part)
	if part.FileName() == "" {
		return
	}
	f.hadFile = true
	done, ok := h.Inbox.uploads.start(who)
	if !ok {
		f.refuse(http.StatusServiceUnavailable, "Other files are being sent right now. Nothing was sent. Try again in a moment.")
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
