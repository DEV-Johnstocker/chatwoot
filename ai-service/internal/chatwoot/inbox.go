// Reading chats for the Inbox page (internal/inbox). It uses the reader's
// token, which belongs to several businesses: every call names the business,
// and whatever comes back for another one is dropped.
// Issue: DEV-Johnstocker/chatwoot#1
package chatwoot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratelimit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// InboxReader implements inbox.Source.
type InboxReader struct {
	r      *Reader
	turns  *turns.Pool
	budget int // requests a minute for all businesses
	share  int // and for one of them
	spent  *ratelimit.Limiter
}

// NewInboxReader returns an InboxReader whose questions take turns in pool.
// baseURL has no trailing slash.
func NewInboxReader(baseURL, token string, pool *turns.Pool) *InboxReader {
	client := noRedirects()
	client.Transport = pool.Through(http.DefaultTransport)
	return &InboxReader{r: NewReader(baseURL, token, client), turns: pool, budget: inboxBudget, share: businessBudget, spent: &ratelimit.Limiter{}}
}

var channelNames = map[string]inbox.Channel{
	"Channel::FacebookPage": inbox.Messenger, "Channel::Instagram": inbox.Instagram, "Channel::Line": inbox.LINE,
	"Channel::Tiktok": inbox.TikTok, "Channel::Whatsapp": inbox.WhatsApp, "Channel::WebWidget": inbox.Website, "Channel::Email": inbox.Email,
}

func channelOf(kind string) inbox.Channel {
	if c, ok := channelNames[kind]; ok {
		return c
	}
	return inbox.Other
}

type inboxChat struct {
	ID           int64  `json:"id"`
	AccountID    int64  `json:"account_id"`
	InboxID      int64  `json:"inbox_id"`
	Status       string `json:"status"`
	WaitingSince int64  `json:"waiting_since"`
	LastActivity int64  `json:"last_activity_at"`
	CreatedAt    int64  `json:"created_at"`
	CanReply     *bool  `json:"can_reply"` // Chatwoot's rule for the channel's time limit
	Meta         struct {
		Channel string `json:"channel"`
		Sender  struct {
			Name  string `json:"name"`
			Phone string `json:"phone_number"`
		} `json:"sender"`
		Assignee *struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"assignee"`
		AssigneeType string `json:"assignee_type"`
	} `json:"meta"`
	Last *inboxMessage `json:"last_non_activity_message"`
}

type inboxMessage struct {
	ID             int64  `json:"id"`
	ConversationID int64  `json:"conversation_id"`
	MessageType    int    `json:"message_type"` // 0 incoming, 1 outgoing, 2 activity, 3 template
	Private        bool   `json:"private"`
	Content        string `json:"content"`
	Status         string `json:"status"`
	CreatedAt      int64  `json:"created_at"`
	Sender         *struct {
		ID            int64  `json:"id"`
		Type          string `json:"type"`
		Name          string `json:"name"`
		AvailableName string `json:"available_name"`
	} `json:"sender"`
	Attachments []inboxFile `json:"attachments"`
	Attributes  struct {
		Deleted bool `json:"deleted"`
		// ReplyTo is a message's number. Anything else there must not make the
		// whole chat unreadable.
		ReplyTo  json.RawMessage `json:"in_reply_to"`
		Error    string          `json:"external_error"`
		Activity struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"activity"`
	} `json:"content_attributes"`
}

type inboxFile struct {
	ID       int64  `json:"id"`
	FileType string `json:"file_type"`
	DataURL  string `json:"data_url"`
	ThumbURL string `json:"thumb_url"`
	FileSize int64  `json:"file_size"`
}

func unixTime(s int64) time.Time {
	if s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0)
}

func (c inboxChat) chat() inbox.Chat {
	out := inbox.Chat{AccountID: c.AccountID, ID: c.ID, InboxID: c.InboxID, Status: c.Status, Channel: channelOf(c.Meta.Channel),
		Name: c.Meta.Sender.Name, Phone: c.Meta.Sender.Phone, WaitingSince: unixTime(c.WaitingSince),
		LastActivity: unixTime(c.LastActivity), Created: unixTime(c.CreatedAt), TooLate: c.CanReply != nil && !*c.CanReply}
	// While the bot has the chat it is the assignee, and a bot's id can equal a person's.
	if a := c.Meta.Assignee; a != nil && c.Meta.AssigneeType == "User" {
		out.AssigneeID, out.Assignee = a.ID, a.Name
	}
	if c.Last == nil {
		return out
	}
	m := c.Last.message()
	out.LastSender = m.From
	if c.Last.Private { // a note to staff is no preview, but the bot's says what the customer wants
		if out.LastSender, out.LastText = inbox.Event, m.Wants; m.Event != inbox.Handoff {
			out.NoteID, out.NotedAt = m.ID, m.At
		}
		return out
	}
	out.LastText, _ = begin(m.Text, maxPreviewText)
	out.LastIncoming = c.Last.MessageType == 0
	if len(m.Files) > 0 {
		out.LastFile = m.Files[0].Kind
	}
	return out
}

// handoffCode is the last line of the bot's note when it passes a chat on
// (internal/bot, note.go).
var handoffCode = regexp.MustCompile(`(?m)^ai-handoff:([a-z-]{1,40})\s*$`)

// mention is how Chatwoot writes a colleague's name into a note.
var mention = regexp.MustCompile(`\[(@[^\]\n]{1,200})\]\(mention://[^)\s]{1,400}\)`)

// noteLine is one labelled line of that note.
func noteLine(note, label string) string {
	_, rest, ok := strings.Cut(note, "**"+label+":**")
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(rest, "\n")
	return strings.TrimSpace(line)
}

// message is m as the page tells it. From an Event without a kind there is
// nothing to show: a technical note of the bot, or Chatwoot's own housekeeping.
func (m inboxMessage) message() inbox.Message {
	out := inbox.Message{ID: m.ID, At: unixTime(m.CreatedAt)}
	kind := ""
	if m.Sender != nil {
		kind = m.Sender.Type
	}
	answers, _ := strconv.ParseInt(string(m.Attributes.ReplyTo), 10, 64)
	switch {
	case m.Private && kind == "user" && m.MessageType != 2:
		out.From = inbox.Note
	case m.Private && kind == "agent_bot" && answers > 0: // to a "#fix" note
		out.From, out.Answers = inbox.Note, answers
	case m.Private: // the bot's technical notes
		out.From = inbox.Event
		if code := handoffCode.FindStringSubmatch(m.Content); code != nil && kind == "agent_bot" {
			out.Event, out.Reason = inbox.Handoff, code[1]
			out.Because, _ = begin(noteLine(m.Content, "เหตุผล"), maxPreviewText)
			out.Wants, _ = begin(noteLine(m.Content, "ลูกค้าต้องการ"), maxPreviewText)
		}
		return out
	case m.MessageType == 2:
		out.From = inbox.Event
		if m.Attributes.Activity.Type == "conversation_status_changed" {
			switch k := inbox.EventKind(m.Attributes.Activity.Status); k {
			case inbox.Opened, inbox.ToBot, inbox.Closed, inbox.Paused:
				out.Event = k
			}
		}
		return out
	case m.MessageType == 0:
		out.From = inbox.Customer
	case m.MessageType == 3:
		out.From = inbox.Automatic
	case kind == "agent_bot":
		out.From = inbox.BotSender
	default: // staff in Chatwoot, or on the page itself (no sender)
		out.From = inbox.Staff
	}
	if m.Sender != nil && (out.From == inbox.Customer || out.From == inbox.Staff || out.From == inbox.Note && out.Answers == 0) {
		if out.Who = m.Sender.AvailableName; out.Who == "" {
			out.Who = m.Sender.Name
		}
	}
	if out.From == inbox.Note && out.Answers == 0 { // a bot's id can equal a person's
		out.By = m.Sender.ID
	}
	if out.Deleted = m.Attributes.Deleted; out.Deleted {
		return out
	}
	out.Text, out.Cut = begin(m.Content, maxText)
	if out.Failed = m.Status == "failed"; out.Failed {
		out.Undelivered = undelivered(m.Attributes.Error)
	}
	if out.From == inbox.Note {
		out.Text = mention.ReplaceAllString(out.Text, "$1")
	}
	for _, f := range m.Attachments[:min(len(m.Attachments), inbox.MaxFiles)] {
		out.Files = append(out.Files, inbox.File{ID: f.ID, Kind: f.FileType, Name: fileName(f.DataURL), Size: f.FileSize, URL: f.DataURL, Small: f.ThumbURL})
	}
	return out
}

// channelCode is the number Meta gives an error: "(#10) …" or "10 - …".
var channelCode = regexp.MustCompile(`^(?:\(#(\d+)\)|(\d+) - )`)

// undelivered is what is known about why a channel refused a message. Its own
// words are left out: they can hold ids.
func undelivered(said string) string {
	code := channelCode.FindStringSubmatch(said)
	switch {
	case strings.Contains(said, "outside") && strings.Contains(said, "window"):
		return inbox.TooLate
	case code == nil:
	case code[1]+code[2] == "551":
		return inbox.Away
	case code[1]+code[2] == "190":
		return inbox.Disconnected
	}
	return ""
}

// fileName is the name at the end of a file's address, in letters that are
// safe to show and to save under.
func fileName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Path == "" {
		return ""
	}
	return CleanFileName(u.Path)
}

// CleanFileName is the last part of a file's name or path without signs that
// are not letters to people or that some system reads as something else. It is
// "" when nothing is left.
func CleanFileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return -1
		}
		return r
	}, path.Base(strings.ReplaceAll(name, `\`, "/")))
	if name = strings.Trim(name, ". "); len([]rune(name)) > 80 { // keep the ending
		r := []rune(name)
		name = string(r[:40]) + "…" + string(r[len(r)-39:])
	}
	return name
}

// refused turns Chatwoot's answer into what it means here. Its text is left
// out: it may repeat what a customer wrote.
func refused(err error, missing error) error {
	var api *APIError
	if !errors.As(err, &api) {
		return err
	}
	switch api.Status {
	case http.StatusUnauthorized:
		if tokenRefused(api.Body) {
			return inbox.ErrReaderRefused
		}
		return missing
	case http.StatusNotFound, http.StatusForbidden:
		return missing
	}
	return fmt.Errorf("chatwoot %s: status %d", api.Path, api.Status)
}

func condition(key string, values any) map[string]any {
	return map[string]any{"attribute_key": key, "filter_operator": "equal_to", "values": values, "query_operator": "and"}
}

// List implements inbox.Source.
func (r *InboxReader) List(ctx context.Context, acct int64, q inbox.Query) (inbox.Page, error) {
	filters := []map[string]any{}
	if len(q.Statuses) > 0 {
		filters = append(filters, condition("status", q.Statuses))
	}
	if len(q.Inboxes) > 0 {
		filters = append(filters, condition("inbox_id", q.Inboxes))
	}
	if q.Assignee != 0 {
		filters = append(filters, condition("assignee_id", []int64{q.Assignee}))
	}
	if len(q.IDs) > 0 {
		filters = append(filters, condition("display_id", q.IDs))
	}
	if len(filters) > 0 { // the last one joins nothing
		filters[len(filters)-1]["query_operator"] = nil
	}
	sort := "last_activity_at_desc"
	if q.Longest {
		sort = "waiting_since_asc"
	}
	path := fmt.Sprintf("conversations/filter?page=%d&sort_by=%s", max(q.Page, 1), sort)
	var meta listMeta
	var out inbox.Page
	err := r.read(ctx, acct, turns.Read, path, map[string]any{"payload": filters}, fields{"meta": value(&meta), "payload": each(func(c inboxChat) {
		if c.AccountID == acct {
			out.Chats = append(out.Chats, c.chat())
		}
	})})
	if err != nil {
		return inbox.Page{}, refused(err, inbox.ErrNotConnected)
	}
	out.Total = meta.AllCount
	return out, nil
}

type listMeta struct {
	AllCount int `json:"all_count"`
}

// Count implements inbox.Source.
func (r *InboxReader) Count(ctx context.Context, acct int64, status string, inboxes []int64) (int, error) {
	q := url.Values{"status": {status}, "assignee_type": {"all"}}
	for _, id := range inboxes {
		q.Add("inbox_id[]", strconv.FormatInt(id, 10))
	}
	var meta listMeta
	err := r.read(ctx, acct, turns.Read, "conversations/meta?"+q.Encode(), nil, fields{"meta": value(&meta)})
	return meta.AllCount, refused(err, inbox.ErrNotConnected)
}

// Chat implements inbox.Source. Chatwoot refuses a chat of an inbox the reader
// is not in; here that chat does not exist.
func (r *InboxReader) Chat(ctx context.Context, acct, id int64) (inbox.Chat, error) {
	var c inboxChat
	want := fields{"id": value(&c.ID), "account_id": value(&c.AccountID), "inbox_id": value(&c.InboxID), "status": value(&c.Status),
		"waiting_since": value(&c.WaitingSince), "last_activity_at": value(&c.LastActivity), "created_at": value(&c.CreatedAt),
		"can_reply": value(&c.CanReply), "meta": value(&c.Meta), "last_non_activity_message": value(&c.Last)}
	if err := r.read(ctx, acct, turns.Read, fmt.Sprintf("conversations/%d", id), nil, want); err != nil {
		return inbox.Chat{}, refused(err, inbox.ErrNotFound)
	}
	return c.of(acct, id)
}

// of is the chat when it is the one that was asked for.
func (c inboxChat) of(acct, id int64) (inbox.Chat, error) {
	if c.AccountID != acct || c.ID != id {
		return inbox.Chat{}, inbox.ErrNotFound
	}
	return c.chat(), nil
}

// messages reads one page of a chat and gives each message to take.
func (r *InboxReader) messages(ctx context.Context, acct, chat int64, query string, take func(inboxMessage)) error {
	err := r.read(ctx, acct, turns.Read, fmt.Sprintf("conversations/%d/messages%s", chat, query), nil, fields{"payload": each(take)})
	return refused(err, inbox.ErrNotFound)
}

// openedBy is how long after the bot's note Chatwoot may tell the same thing
// again as "marked open".
const openedBy = 2 * time.Minute

// Messages implements inbox.Source.
func (r *InboxReader) Messages(ctx context.Context, acct, chat, before int64) (inbox.Thread, error) {
	query := ""
	if before > 0 {
		query = "?before=" + strconv.FormatInt(before, 10)
	}
	var out inbox.Thread
	var handed time.Time
	var first int64
	read := 0
	err := r.messages(ctx, acct, chat, query, func(raw inboxMessage) {
		if read++; read == 1 {
			first = raw.ID
		}
		m := raw.message()
		if raw.ConversationID == chat && (!raw.Private || m.Event == inbox.Handoff) {
			out.Last = m.At // the newest comes last
		}
		if raw.ConversationID != chat || m.From == inbox.Event && m.Event == "" {
			return
		}
		if m.Event == inbox.Handoff {
			handed = m.At
		}
		if m.Event == inbox.Opened && !handed.IsZero() && m.At.Sub(handed) < openedBy {
			return
		}
		out.Messages = append(out.Messages, m)
	})
	if err != nil {
		return inbox.Thread{}, err
	}
	if read >= messagesPerPage {
		out.Earlier = first
	}
	return out, nil
}

// Message implements inbox.Source: one message of that chat, for a file of it.
// The files that are asked for next come out of the budget here, the small
// picture and the whole one, since they are requests to Chatwoot too.
func (r *InboxReader) Message(ctx context.Context, acct, chat, id int64) (inbox.Message, error) {
	if err := r.spend(acct, 2); err != nil {
		return inbox.Message{}, err
	}
	out, err := inbox.Message{}, inbox.ErrNotFound
	errRead := r.messages(ctx, acct, chat, fmt.Sprintf("?after=%d&before=%d", id, id+1), func(raw inboxMessage) {
		if m := raw.message(); raw.ID == id && raw.ConversationID == chat && m.From != inbox.Event && !m.Deleted {
			out, err = m, nil
		}
	})
	if errRead != nil {
		return inbox.Message{}, errRead
	}
	return out, err
}

type foundChat struct {
	ID        int64 `json:"id"`
	AccountID int64 `json:"account_id"`
}

// A full page of each search; behind it there may be more.
const (
	namesPerPage = 15
	wordsPerPage = 25
)

// Find implements inbox.Source: chats by the customer's name, phone or the
// chat's number, then by words in their messages. The second is the slower
// search; without it the first still helps. They are asked one after the other,
// and each waits for its own turn: they are the most work for Chatwoot. The
// second looks in private notes as well and does not say which message it
// found, so it is not asked for people who do not see every note.
func (r *InboxReader) Find(ctx context.Context, acct int64, text string, words bool) (inbox.Found, error) {
	var names, texts []foundChat
	keep := func(list *[]foundChat) func(*pieces) error {
		return each(func(c foundChat) { *list = append(*list, c) })
	}
	q := "?q=" + url.QueryEscape(text)
	errNames := r.read(ctx, acct, turns.Slow, "search/conversations"+q, nil,
		fields{"payload": func(p *pieces) error { return object(p, fields{"conversations": keep(&names)}) }})
	if errNames != nil {
		return inbox.Found{}, refused(errNames, inbox.ErrNotConnected)
	}
	if !words {
		return found(acct, names, nil, nil), nil
	}
	errWords := r.read(ctx, acct, turns.Slow, "conversations/search"+q, nil, fields{"payload": keep(&texts)})
	return found(acct, names, texts, refused(errWords, inbox.ErrNotConnected)), nil
}

func found(acct int64, names, texts []foundChat, missed error) inbox.Found {
	out := inbox.Found{More: len(names) >= namesPerPage || len(texts) >= wordsPerPage, Missed: missed}
	for _, c := range append(names, texts...) {
		if c.AccountID == acct && !slices.Contains(out.IDs, c.ID) {
			out.IDs = append(out.IDs, c.ID)
		}
	}
	return out
}

// Inboxes implements inbox.Source.
func (r *InboxReader) Inboxes(ctx context.Context, acct int64) ([]inbox.Inbox, error) {
	type box struct {
		ID   int64  `json:"id"`
		Kind string `json:"channel_type"`
	}
	out := []inbox.Inbox{}
	err := r.read(ctx, acct, turns.Read, "inboxes", nil, fields{"payload": each(func(i box) {
		out = append(out, inbox.Inbox{ID: i.ID, Channel: channelOf(i.Kind)})
	})})
	if err != nil {
		return nil, refused(err, inbox.ErrNotConnected)
	}
	return out, nil
}
