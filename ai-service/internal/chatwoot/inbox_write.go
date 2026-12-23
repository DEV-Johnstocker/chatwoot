// What a person does with a chat on the Inbox page: take it, give it to the
// bot, close it, and write in it. The Client is that person's own
// (internal/identity), so Chatwoot shows and checks who did it.
//
// These answers can repeat what somebody wrote, so an error has the path, the
// status and at most one of the refusals in kept.
// Issue: DEV-Johnstocker/chatwoot#1
package chatwoot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/liquid"
)

// InboxChat is a chat as the person sees it now, or inbox.ErrNotFound.
func (c *Client) InboxChat(ctx context.Context, accountID, chatID int64) (inbox.Chat, error) {
	var out inboxChat
	err := c.call(ctx, http.MethodGet, c.convPath(accountID, chatID, ""), nil, &out)
	if NotFound(err) {
		return inbox.Chat{}, inbox.ErrNotFound
	}
	if err != nil {
		return inbox.Chat{}, err
	}
	return out.of(accountID, chatID)
}

// OpenChat opens a chat that the bot has, or that is closed or on hold. For a
// person Chatwoot also makes them its assignee and takes it from the bot.
func (c *Client) OpenChat(ctx context.Context, accountID, chatID int64) error {
	return c.call(ctx, http.MethodPost, c.convPath(accountID, chatID, "/toggle_status"), map[string]any{"status": "open"}, nil)
}

// CloseChat resolves a chat.
func (c *Client) CloseChat(ctx context.Context, accountID, chatID int64) error {
	return c.call(ctx, http.MethodPost, c.convPath(accountID, chatID, "/toggle_status"), map[string]any{"status": "resolved"}, nil)
}

// TakeChat makes the user the assignee of an open chat.
func (c *Client) TakeChat(ctx context.Context, accountID, chatID, userID int64) error {
	return c.call(ctx, http.MethodPost, c.convPath(accountID, chatID, "/assignments"), map[string]any{"assignee_id": userID}, nil)
}

// GiveToBot makes the bot the assignee, which also makes the chat pending. A
// bot Chatwoot does not know is no error there, so look at the chat afterwards.
func (c *Client) GiveToBot(ctx context.Context, accountID, chatID, botID int64) error {
	return c.call(ctx, http.MethodPost, c.convPath(accountID, chatID, "/assignments"), map[string]any{"assignee_id": botID, "assignee_type": "AgentBot"}, nil)
}

// InboxBot is the bot that answers in an inbox, 0 for none.
func (c *Client) InboxBot(ctx context.Context, accountID, inboxID int64) (int64, error) {
	var out struct {
		Bot struct {
			ID int64 `json:"id"`
		} `json:"agent_bot"`
	}
	err := c.call(ctx, http.MethodGet, fmt.Sprintf("/api/v1/accounts/%d/inboxes/%d/agent_bot", accountID, inboxID), nil, &out)
	return out.Bot.ID, err
}

// Outgoing is what a person writes. Private is a note only the team sees.
type Outgoing struct {
	Text    string
	Private bool
	File    *OutgoingFile // nil for none
}

// OutgoingFile is read once, as it is sent.
type OutgoingFile struct {
	Name, Type string
	Size       int64
	Body       io.Reader
}

// Post writes in a chat. It is asked once and never repeated here: Unsure says
// whether Chatwoot may have the message although this failed. ctx bounds it.
func (c *Client) Post(ctx context.Context, accountID, chatID int64, m Outgoing) error {
	path, text := c.convPath(accountID, chatID, "/messages"), liquid.Plain(m.Text)
	if m.File == nil {
		return c.call(ctx, http.MethodPost, path, map[string]any{"content": text, "message_type": "outgoing", "private": m.Private}, nil)
	}
	// The file is not held in memory: it is read between the two ends of the form.
	var ends bytes.Buffer
	form := multipart.NewWriter(&ends)
	_ = form.WriteField("content", text) // a Buffer does not fail
	_ = form.WriteField("message_type", "outgoing")
	_ = form.WriteField("private", strconv.FormatBool(m.Private))
	_, _ = form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("attachments[]", m.File.Name)}, "Content-Type": {m.File.Type}})
	head := ends.Len()
	_ = form.Close()
	all := ends.Bytes()
	hc := *c.http
	hc.Timeout = 0 // a large file takes longer; ctx decides
	return ask(ctx, &hc, c.baseURL, c.token, http.MethodPost, path, &payload{kind: form.FormDataContentType(),
		size: int64(len(all)) + m.File.Size,
		body: io.MultiReader(bytes.NewReader(all[:head]), io.LimitReader(m.File.Body, m.File.Size), bytes.NewReader(all[head:]))}, nil)
}

// errNotSent is a request that never left, so asking again repeats nothing.
var errNotSent = errors.New("not sent")

// Unsure reports whether Chatwoot may have done what was asked although the
// answer is an error: none came, or it failed on the way. Chatwoot answers 422
// for every failure of a message, also for one after it was saved, so that is a
// refusal only in the words of one that comes before (notTaken).
func Unsure(err error) bool {
	if err == nil || errors.Is(err, errNotSent) {
		return false
	}
	var refused *APIError
	if errors.As(err, &refused) {
		return refused.Status >= http.StatusInternalServerError || refused.Status == http.StatusRequestTimeout ||
			refused.Status == http.StatusUnprocessableEntity && !slices.Contains(refusedMessages, refused.Body)
	}
	return true
}

// Refusal is why Chatwoot did not take something, as far as people can act on it.
type Refusal int

// The refusals.
const (
	OtherRefusal Refusal = iota
	TooMany              // messages in one chat, or requests, in this minute
	FileRefused          // its type or its size
	NotAllowed           // the token is not known any more, or not for this inbox
)

const (
	tooManyMessages = "Too many messages"
	wrongFileType   = "Attachments file type not supported"
	fileTooBig      = "Attachments file size is too big"
)

var (
	refusedMessages = []string{tooManyMessages, wrongFileType, fileTooBig}
	// Chatwoot puts "Validation failed:" before them in the account's language
	// and leaves the rest in English. A language that writes it without a colon
	// is not known here, which makes the message uncertain, not lost.
	validation = regexp.MustCompile(`^[^:：]{1,60}[:：] ?(` + strings.Join(refusedMessages, "|") + `)$`)
)

// notTaken is why Chatwoot refused a message before saving it, "" when these are
// other words.
func notTaken(said string) string {
	if m := validation.FindStringSubmatch(said); m != nil {
		return m[1]
	}
	return ""
}

// Why reads a refusal.
func Why(err error) Refusal {
	var refused *APIError
	switch {
	case !errors.As(err, &refused):
	case refused.Status == http.StatusTooManyRequests || refused.Body == tooManyMessages:
		return TooMany
	case refused.Status == http.StatusRequestEntityTooLarge || refused.Body == wrongFileType || refused.Body == fileTooBig:
		return FileRefused
	case refused.Status == http.StatusUnauthorized:
		return NotAllowed
	}
	return OtherRefusal
}
