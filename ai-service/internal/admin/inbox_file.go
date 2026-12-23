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
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/media"
)

// fileCSP keeps a file opened by itself from doing anything.
const fileCSP = "default-src 'none'; sandbox; frame-ancestors 'none'"

const downloadType = "application/octet-stream"

// shownPictures are the types a browser may draw. SVG is not one: it can hold
// scripts and links.
var shownPictures = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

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
	body, err := h.openFile(r, f)
	if err != nil {
		h.fileFailed(w, a, err)
		return
	}
	defer body.Close()
	// Read before anything is sent, so that a file that fails here is an error.
	head := make([]byte, 512)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		h.fileFailed(w, a, err)
		return
	}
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
	if _, err := w.Write(head); err != nil {
		return
	}
	if _, err := io.Copy(w, body); err != nil && r.Context().Err() == nil {
		h.inboxFailed(a, err)
		panic(http.ErrAbortHandler) // half a file must not look like a whole one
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
func (h *Handler) openFile(r *http.Request, f inbox.File) (io.ReadCloser, error) {
	if r.URL.Query().Get("size") == "small" && h.Inbox.Files.Stored(f.Small) {
		if body, err := h.Inbox.Files.Open(r.Context(), f.Small); err == nil {
			return body, nil
		}
	}
	return h.Inbox.Files.Open(r.Context(), f.URL)
}

func (h *Handler) fileFailed(w http.ResponseWriter, a inboxAsk, err error) {
	h.inboxFailed(a, err)
	if errors.Is(err, media.ErrTooBig) {
		http.Error(w, "the file is too big to open here", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "the file could not be opened", http.StatusBadGateway)
}
