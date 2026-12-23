// Package inbox is what the Inbox page shows: the chats of one business, sorted
// into views by who has to act next, read from Chatwoot (chatwoot.InboxReader).
//
// Nothing here is stored. Every read is of one business and is shared by
// everybody who looks at it within a few seconds, so an open page that asks for
// news often costs Chatwoot little.
// Issue: DEV-Johnstocker/chatwoot#1
package inbox

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is a chat, message or file the business does not have.
var ErrNotFound = errors.New("not in this business")

// ErrNotConnected is a business Pronto's reader may not see in Chatwoot.
var ErrNotConnected = errors.New("business not connected")

// ErrReaderRefused is Chatwoot not accepting the reader's token at all. It is an
// outage for every business, not something about one of them.
var ErrReaderRefused = errors.New("chatwoot does not accept the reader's token")

// ErrBusy is a question that was not asked, so that Chatwoot's limits are left
// to the bot (chatwoot.InboxReader).
var ErrBusy = errors.New("too many questions to chatwoot in this minute")

// ErrTooLong is an answer over the reader's limit. Asking again does not help.
var ErrTooLong = errors.New("chatwoot's answer is too long")

// The states of a chat in Chatwoot. Pending means the bot has it.
const (
	Open     = "open"
	Pending  = "pending"
	Resolved = "resolved"
	Snoozed  = "snoozed"
)

// Channel is where a customer writes from.
type Channel string

// The channels that have a name and a colour of their own.
const (
	Messenger Channel = "messenger"
	Instagram Channel = "instagram"
	LINE      Channel = "line"
	TikTok    Channel = "tiktok"
	WhatsApp  Channel = "whatsapp"
	Website   Channel = "website"
	Email     Channel = "email"
	Other     Channel = "other"
)

// channelOrder is the order they are listed in.
var channelOrder = []Channel{Messenger, Instagram, LINE, TikTok, WhatsApp, Website, Email, Other}

// Inbox is one connected channel; a business can have two of a kind.
type Inbox struct {
	ID      int64
	Channel Channel
}

// Chat is one conversation. Its texts were written by a customer.
type Chat struct {
	AccountID, ID, InboxID int64
	Status                 string
	Channel                Channel
	Name, Phone            string
	AssigneeID             int64 // a person's Chatwoot user, 0 for nobody or the bot
	Assignee               string
	WaitingSince           time.Time // zero: nobody waits, or Chatwoot does not know
	LastActivity, Created  time.Time
	LastText               string // the last message customers can see
	LastIncoming           bool   // the customer wrote it
	LastFile               string // the kind of its first file, when it has one
	LastSender             Sender
	TooLate                bool // the channel takes no reply any more until the customer writes
	// NoteID and NotedAt are of a private note that came after the last words
	// customers can see. Then the chat says nothing of those words, and its
	// LastActivity can be the note's. A Service reads them and clears this.
	NoteID  int64
	NotedAt time.Time
}

// NeedsPerson reports a customer waiting for staff. The waiting time decides:
// the bot writes a last message as it hands a chat over, so the last words are
// ours while the customer waits. A chat that was opened again may have no
// waiting time; then whoever wrote last tells.
func (c Chat) NeedsPerson() bool {
	return c.Status == Open && (!c.WaitingSince.IsZero() || c.LastIncoming)
}

// since is when the wait began, as well as is known.
func (c Chat) since() time.Time {
	if c.WaitingSince.IsZero() {
		return c.LastActivity
	}
	return c.WaitingSince
}

// Sender is whose words a message is.
type Sender int

// The senders. An Event is not a message: it is what happened to the chat.
const (
	Customer Sender = iota
	BotSender
	Staff
	Automatic // Chatwoot or the page answered by itself
	Event
	Note // a staff member's private note: only the team sees it
)

// EventKind is what happened.
type EventKind string

// The events the page has words for. Any other is left out.
const (
	Handoff  EventKind = "handoff" // the bot passed the chat on
	Opened   EventKind = "open"
	ToBot    EventKind = "pending"
	Closed   EventKind = "resolved"
	Paused   EventKind = "snoozed"
	noEvent  EventKind = ""
	MaxFiles           = 20 // files read of one message
)

// Message is one line of a chat.
type Message struct {
	ID      int64
	From    Sender
	Who     string // the staff member's name; "" when Chatwoot gives none
	By      int64  // a Note's Chatwoot user, 0 for the bot
	Answers int64  // the Note that this one of the bot answers
	Text    string
	Cut     bool // Text is only the beginning of a very long message
	At      time.Time
	Deleted bool
	Failed  bool // it did not reach the customer
	// Undelivered is why, when that is known: TooLate, Away or Disconnected.
	Undelivered string
	Files       []File
	Event       EventKind
	Reason      string // why the bot passed the chat on: its code, "customer-request"
	Because     string // the same in the bot's own words
	Wants       string // what the customer wants, by the bot's note
}

// Why a channel did not deliver a message.
const (
	TooLate      = "late"       // the customer's last message is too long ago
	Away         = "away"       // the customer cannot be reached, or has blocked the page
	Disconnected = "connection" // the channel does not know the business any more
)

// File is something attached to a message. URL and Small are Chatwoot's
// addresses and are never shown: the browser asks Pronto (chatwoot.FileStore).
type File struct {
	ID    int64
	Kind  string // Chatwoot's word: image, audio, video, file, location, ...
	Name  string
	Size  int64
	URL   string `json:"-"`
	Small string `json:"-"`
}

// Thread is one page of a chat, oldest first.
type Thread struct {
	Messages []Message
	Earlier  int64 // read the page before this message; 0 when there is none
	// Last is when something last happened here, private notes aside. What has
	// no words on the page, such as an assignment, counts too.
	Last time.Time `json:"-"`
}

// Query asks Chatwoot for chats of one business.
type Query struct {
	Statuses []string // none is any
	Inboxes  []int64  // none is every one
	Assignee int64
	IDs      []int64
	Longest  bool // longest wait first; otherwise newest activity first
	Page     int  // from 1
}

// Page is PageSize chats at most, and how many match in all.
type Page struct {
	Chats []Chat
	Total int
}

const (
	// PageSize is Chatwoot's.
	PageSize = 25
	// ThreadSize is how many messages Chatwoot gives of a chat.
	ThreadSize = 20
)

// Found is what a search came upon.
type Found struct {
	IDs    []int64
	More   bool  // Chatwoot gave a full page: there may be others
	Missed error // why the messages were not searched, so names only
}

// Source reads chats (chatwoot.InboxReader). Everything it returns is of the
// business that was asked for.
type Source interface {
	List(ctx context.Context, acct int64, q Query) (Page, error)
	Count(ctx context.Context, acct int64, status string, inboxes []int64) (int, error)
	Chat(ctx context.Context, acct, id int64) (Chat, error)
	Messages(ctx context.Context, acct, chat, before int64) (Thread, error)
	Message(ctx context.Context, acct, chat, id int64) (Message, error)
	// Find looks at names and numbers, and with words also in messages. The latter
	// finds chats by private notes too, and does not say so.
	Find(ctx context.Context, acct int64, text string, words bool) (Found, error)
	Inboxes(ctx context.Context, acct int64) ([]Inbox, error)
}
