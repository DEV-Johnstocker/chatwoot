package inbox

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// SendState is what is known about one message somebody sends (schema v32).
type SendState string

// The states. Only ToSend may be sent, by whoever got it.
const (
	ToSend    SendState = "send"
	Sending   SendState = "sending" // another request is at it, or died at it
	Sent      SendState = "sent"
	MaybeSent SendState = "unsure" // no answer came: Chatwoot may have it
	NotSent   SendState = "refused"
)

const (
	keepSends = 90 * 24 * time.Hour
	tidyTime  = 2 * time.Second
)

// SendKey names one message: who sends it where, the random part of the form
// it was written in, and what it says. The same form with other words is
// another message; with the same words it is a second click, Back or a reload.
func SendKey(person, acct, chat int64, parts ...string) [32]byte {
	h := sha256.New()
	for _, n := range []int64{person, acct, chat} {
		_ = binary.Write(h, binary.BigEndian, n) // a hash does not fail
	}
	for _, p := range parts {
		_ = binary.Write(h, binary.BigEndian, int64(len(p)))
		h.Write([]byte(p))
	}
	return [32]byte(h.Sum(nil))
}

// BeginSend is ToSend for the first who asks. Everybody after them learns how it
// went.
func (p *Postgres) BeginSend(ctx context.Context, key [32]byte) (SendState, error) {
	p.forgetOldSends(ctx)
	var state SendState
	err := p.Pool.QueryRow(ctx, `INSERT INTO pronto_inbox_sends (key, state) VALUES ($1, 'sending')
		ON CONFLICT (key) DO NOTHING RETURNING 'send'`, key[:]).Scan(&state)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return state, err
	}
	if state, err = p.SendStateOf(ctx, key); state == ToSend { // refused just now: the person sees that, and may try again
		return Sending, err
	}
	return state, err
}

// forgetOldSends only tidies up, so it neither stops a message nor holds one up
// for long.
func (p *Postgres) forgetOldSends(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, tidyTime)
	defer cancel()
	if _, err := p.Pool.Exec(ctx, "DELETE FROM pronto_inbox_sends WHERE created_at < now() - make_interval(secs => $1)", keepSends.Seconds()); err != nil {
		cmp.Or(p.Logger, slog.Default()).Warn("inbox: old sends not cleaned up", "error", err)
	}
}

// SendStateOf is BeginSend without beginning: ToSend when nobody has.
func (p *Postgres) SendStateOf(ctx context.Context, key [32]byte) (SendState, error) {
	var state SendState
	err := p.Pool.QueryRow(ctx, "SELECT state FROM pronto_inbox_sends WHERE key = $1", key[:]).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ToSend, nil
	}
	return state, err
}

// EndSend notes how it went. What was not sent is forgotten, so that the same
// form can send it.
func (p *Postgres) EndSend(ctx context.Context, key [32]byte, state SendState) error {
	if state == NotSent {
		_, err := p.Pool.Exec(ctx, "DELETE FROM pronto_inbox_sends WHERE key = $1", key[:])
		return err
	}
	_, err := p.Pool.Exec(ctx, "UPDATE pronto_inbox_sends SET state = $2 WHERE key = $1", key[:], string(state))
	return err
}
