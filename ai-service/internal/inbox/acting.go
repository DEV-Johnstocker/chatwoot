package inbox

import (
	"context"
	"strconv"
	"unicode/utf16"
)

// The rule for acting is one: whoever has the chat writes to its customer.
// The bot, or a colleague, keeps it until somebody takes it, which everybody
// can see. Two people, or a person and the bot, who answer one customer side by
// side contradict each other. A private note is for the team, so everybody who
// may see the chat may write one.

// Holder is who has the chat, as a form says it to tell what the person saw:
// "bot", "closed", "hold", "nobody" or a person's Chatwoot user. It is "" for a
// state this code does not know.
func (c Chat) Holder() string {
	switch {
	case c.Status == Pending:
		return "bot"
	case c.Status == Resolved:
		return "closed"
	case c.Status == Snoozed:
		return "hold"
	case c.Status == Open && c.AssigneeID == 0:
		return "nobody"
	case c.Status == Open:
		return strconv.FormatInt(c.AssigneeID, 10)
	}
	return ""
}

// Has reports whether the person with this Chatwoot user has the chat.
func (c Chat) Has(me int64) bool { return me != 0 && c.Status == Open && c.AssigneeID == me }

// MayReply is the rule above.
func (c Chat) MayReply(me int64) bool { return c.Has(me) }

// MayGive: only whoever has a chat hands it to the bot.
func (c Chat) MayGive(me int64) bool { return c.Has(me) }

// MayClose: anybody closes a chat the bot has or nobody has, for example one
// that needs no answer, but not under a colleague's hands.
func (c Chat) MayClose(me int64) bool {
	switch c.Status {
	case Pending:
		return true
	case Open, Snoozed:
		return c.AssigneeID == 0 || me != 0 && c.AssigneeID == me
	}
	return false
}

const (
	// maxNote is what the team needs at most; Chatwoot takes 150,000.
	maxNote = 10_000
	// maxFile is Messenger's limit. Chatwoot itself takes 40 MB.
	maxFile = 25 << 20
	// TikTok takes only pictures, below 3 MB.
	maxTikTokFile = 3<<20 - 1
)

// maxTexts are the channels' own limits for one message, as Chatwoot's reply
// box has them (app/javascript/shared/helpers/MessageTypeHelper.js). WhatsApp's
// is the lower one: Chatwoot does not say which provider an inbox has.
var maxTexts = map[Channel]int{Messenger: 2000, Instagram: 1000, LINE: 2000, TikTok: 6000, WhatsApp: 1600}

// MaxTextFor is how long a reply through a channel may be (TextLength).
func MaxTextFor(ch Channel) int {
	if n, ok := maxTexts[ch]; ok {
		return n
	}
	return maxNote
}

// MaxNote is how long a private note may be.
func MaxNote() int { return maxNote }

// MaxFileFor is how many bytes a file through a channel may have.
func MaxFileFor(ch Channel) int64 {
	if ch == TikTok {
		return maxTikTokFile
	}
	return maxFile
}

// MaxFile is the most any channel takes.
const MaxFile = maxFile

// TextLength counts as the channels and browsers do, in UTF-16.
func TextLength(text string) int { return len(utf16.Encode([]rune(text))) }

// Now is a chat as Chatwoot has it at this moment, or ErrNotFound. What
// somebody is about to do is decided by it, never by a kept answer.
func (s *Service) Now(ctx context.Context, acct, id int64) (Chat, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()
	return s.src.Chat(ctx, acct, id)
}

// Forget drops what is kept of a chat and of its business's lists, after
// somebody did something: the next page shows it.
func (s *Service) Forget(acct, chat int64) {
	s.chats.forget(func(k chatKey) bool { return k.acct == acct && k.chat == chat })
	s.threads.forget(func(k chatKey) bool { return k.acct == acct && k.chat == chat })
	s.lists.forget(func(k listKey) bool { return k.acct == acct })
	s.open.forget(func(k int64) bool { return k == acct })
}
