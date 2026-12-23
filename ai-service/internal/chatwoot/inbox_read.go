// How the Inbox's questions reach Chatwoot: few at once, bounded in number, and
// read piece by piece.
//
// Chatwoot counts the requests of one address, 3000 a minute, and ai-service is
// one address: the Inbox and the bot share them. It also answers only a few
// requests at a time (internal/turns). So a crowd in the Inbox waits, or is
// told "not now", before the bot is, and one business before the others are.
// Issue: DEV-Johnstocker/chatwoot#1
package chatwoot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

const (
	// inboxBudget is the requests of one minute, files included. Our minute
	// and Chatwoot's do not begin together, so two of ours can fall into one
	// of its: 2400 of the 3000.
	inboxBudget = 1200
	// businessBudget is one business's part of it, so that whatever its people
	// do, the others still have the rest.
	businessBudget = 800
	// turnWait is how long a question waits for its turn, if its asker does.
	turnWait = 15 * time.Second
	// maxAnswer bounds one answer, and maxPiece one chat or message of it. The
	// longest message is 150,000 letters, 450 KB in Thai, and a list holds the
	// last one of 25 chats several times.
	maxAnswer = 64 << 20
	maxPiece  = 8 << 20
	// What is kept of a message: more than a list or a person reads.
	maxText        = 10_000
	maxPreviewText = 1_000
)

// spend takes n requests out of this minute's, first of the business's own: a
// business that has none left costs the others nothing.
func (r *InboxReader) spend(acct int64, n int) error {
	for range n {
		if _, err := r.spent.Reserve(strconv.FormatInt(acct, 10), r.share); err != nil {
			return inbox.ErrBusy
		}
		if _, err := r.spent.Reserve("all", r.budget); err != nil {
			return inbox.ErrBusy
		}
	}
	return nil
}

// read asks for path and gives the answer's fields to those who want them.
func (r *InboxReader) read(ctx context.Context, acct int64, class turns.Class, path string, body any, want fields) error {
	ctx, leave, err := r.turns.Enter(turns.InBusiness(ctx, acct), class, turnWait)
	if errors.Is(err, turns.ErrBusy) {
		return inbox.ErrBusy
	}
	if err != nil {
		return err
	}
	defer leave()
	if err := r.spend(acct, 1); err != nil {
		return err
	}
	path = fmt.Sprintf("/api/v1/accounts/%d/%s", acct, path)
	return r.r.ask(ctx, path, body, func(answer io.Reader) error {
		in := &capped{from: answer, left: maxAnswer, piece: maxPiece}
		return object(&pieces{json.NewDecoder(in), in}, want)
	})
}

// capped fails with ErrTooLong when the answer, or one piece of it, is.
type capped struct {
	from        io.Reader
	left, piece int64
}

func (c *capped) Read(p []byte) (int, error) {
	most := min(c.left, c.piece)
	if most <= 0 {
		return 0, inbox.ErrTooLong
	}
	n, err := c.from.Read(p[:min(int64(len(p)), most)])
	c.left -= int64(n)
	c.piece -= int64(n)
	return n, err
}

// pieces reads an answer so that only one chat or message is in memory.
type pieces struct {
	*json.Decoder
	in *capped
}

type fields map[string]func(*pieces) error

// object reads {...}, or null, and passes over the fields nobody wants.
func object(p *pieces, want fields) error {
	open, err := p.Token()
	if err != nil || open == nil {
		return err
	}
	if open != json.Delim('{') {
		return errors.New("not an object")
	}
	for p.More() {
		key, err := p.Token()
		if err != nil {
			return err
		}
		name, _ := key.(string)
		if read := want[name]; read != nil {
			err = read(p)
		} else {
			err = pass(p)
		}
		if err != nil {
			return err
		}
	}
	_, err = p.Token()
	return err
}

// pass goes over one value.
func pass(p *pieces) error {
	for depth := 0; ; {
		p.in.piece = maxPiece
		t, err := p.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

// value reads a field into v.
func value(v any) func(*pieces) error { return func(p *pieces) error { return p.decode(v) } }

// decode reads one value. A field of another kind than expected is left empty:
// one odd chat must not hide the others.
func (p *pieces) decode(v any) error {
	p.in.piece = maxPiece
	err := p.Decode(v)
	if odd := (*json.UnmarshalTypeError)(nil); errors.As(err, &odd) {
		return nil
	}
	return err
}

// each reads [...], or null, and keeps what take makes of every piece.
func each[T any](take func(T)) func(*pieces) error {
	return func(p *pieces) error {
		open, err := p.Token()
		if err != nil || open == nil {
			return err
		}
		if open != json.Delim('[') {
			return errors.New("not a list")
		}
		for p.More() {
			var one T
			if err := p.decode(&one); err != nil {
				return err
			}
			take(one)
		}
		_, err = p.Token()
		return err
	}
}

// begin is the first n letters of text, in memory of its own: the rest of a
// long message is not kept.
func begin(text string, n int) (short string, cut bool) {
	for i := range text {
		if n == 0 {
			return strings.Clone(text[:i]), true
		}
		n--
	}
	return text, false
}

// tokenRefused tells Chatwoot not knowing the reader's token from Chatwoot not
// letting the reader see something. Both are 401. Only the second is
// {"error": "..."} with a reason of its own; without the token at all the
// answer is another one.
func tokenRefused(body string) bool {
	var said struct {
		Error string `json:"error"`
	}
	return json.Unmarshal([]byte(body), &said) != nil || said.Error == "" || said.Error == "Invalid Access Token"
}
