// What a chat's last words are when a private note came after them.
//
// Chatwoot gives a list the newest message of each chat, and its time as the
// chat's. When that is a note, the list would show that one was written, also to
// those who may not know. A note is no word to the customer either, so for
// everybody a chat stands where it stood before the note.
// Issue: DEV-Johnstocker/chatwoot#1
package inbox

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// saidFresh: what was said before a note changes only when it is deleted.
	saidFresh = 5 * time.Minute
	// maxBehind is how many chats are read for one list, a question each. The
	// others say nothing of their last words until the next lists have read them.
	maxBehind = 25
	// notePages is how far back is looked: past 60 messages, notes most of them.
	notePages = 3
	// maxSaid is more letters than a list shows.
	maxSaid = 1000
)

type lastSaid struct {
	at     time.Time // of the last thing that happened, private notes aside
	text   string
	file   string
	sender Sender
}

// newestFirst is the order Chatwoot was asked for, by the times as they are now.
func newestFirst(chats []Chat) {
	slices.SortStableFunc(chats, func(a, b Chat) int { return b.LastActivity.Compare(a.LastActivity) })
}

// pastNotes returns the chats as they stood before their last private notes.
func (s *Service) pastNotes(ctx context.Context, acct int64, chats []Chat) []Chat {
	ctx, cancel := context.WithTimeout(ctx, countTimeout) // a page waits for it
	defer cancel()
	out := slices.Clone(chats)
	var wg sync.WaitGroup
	defer wg.Wait()
	asked := 0
	for i := range out {
		c := &out[i]
		if c.NoteID == 0 {
			continue
		}
		k := chatKey{acct, c.ID, c.NoteID}
		if said, ok := s.said.kept(k, s.now()); ok {
			c.standAt(said)
			continue
		}
		if asked++; asked > maxBehind {
			c.standAt(lastSaid{sender: Event})
			continue
		}
		wg.Go(func() {
			said, err := s.said.get(ctx, k, s.now(), func(ctx context.Context) (lastSaid, error) { return s.before(ctx, k) })
			if err != nil {
				said = lastSaid{sender: Event}
				if s.Logger != nil && ctx.Err() == nil {
					s.Logger.Warn("inbox: words before a note not read", "account_id", acct, "conversation_id", k.chat, "error", err)
				}
			}
			c.standAt(said)
		})
	}
	return out
}

// before reads what was last said before the note k names.
func (s *Service) before(ctx context.Context, k chatKey) (lastSaid, error) {
	out := lastSaid{sender: Event}
	for range notePages {
		th, err := s.src.Messages(ctx, k.acct, k.chat, k.before)
		if err != nil {
			return lastSaid{}, err
		}
		if out.at.IsZero() {
			out.at = th.Last
		}
		for _, m := range slices.Backward(th.Messages) {
			if m.From == Note || m.From == Event && m.Event != Handoff {
				continue
			}
			out.sender, out.text = m.From, short(cmp.Or(m.Wants, m.Text))
			if len(m.Files) > 0 {
				out.file = m.Files[0].Kind
			}
			return out, nil
		}
		if k.before = th.Earlier; k.before == 0 {
			break
		}
	}
	return out, nil
}

// short is the beginning of a text, without keeping the rest in memory.
func short(text string) string {
	if r := []rune(text); len(r) > maxSaid {
		return string(r[:maxSaid])
	}
	return strings.Clone(text)
}

// standAt puts the chat where it stood. When that is not known, its time is
// one that is no trace of the note.
func (c *Chat) standAt(said lastSaid) {
	if !c.LastActivity.After(c.NotedAt) { // else something came after the note
		if c.LastActivity = said.at; said.at.IsZero() {
			c.LastActivity = c.WaitingSince
		}
		if c.LastActivity.IsZero() {
			c.LastActivity = c.Created
		}
	}
	c.LastText, c.LastFile, c.LastSender, c.LastIncoming = said.text, said.file, said.sender, said.sender == Customer
	c.NoteID, c.NotedAt = 0, time.Time{}
}
