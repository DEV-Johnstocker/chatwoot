package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// SendState is what is known about one message somebody sends (schema v32).
type SendState string

// The states. Only ToSend may be sent, by whoever got it.
const (
	ToSend    SendState = "send"
	Sending   SendState = "sending" // another request is at it
	Sent      SendState = "sent"
	MaybeSent SendState = "unsure" // no answer came: Chatwoot may have it
	NotSent   SendState = "refused"
)

const (
	// abandoned is longer than any send takes: who began it is gone, and
	// nobody knows how far it came.
	abandoned = 5 * time.Minute
	keepSends = 90 * 24 * time.Hour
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
	if _, err := p.Pool.Exec(ctx, "DELETE FROM pronto_inbox_sends WHERE created_at < now() - make_interval(secs => $1)", keepSends.Seconds()); err != nil {
		return "", err
	}
	var state SendState
	err := p.Pool.QueryRow(ctx, `INSERT INTO pronto_inbox_sends (key, state) VALUES ($1, 'sending')
		ON CONFLICT (key) DO NOTHING RETURNING 'send'`, key[:]).Scan(&state)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return state, err
	}
	err = p.Pool.QueryRow(ctx, `SELECT CASE WHEN state = 'sending' AND created_at < now() - make_interval(secs => $2) THEN 'unsure' ELSE state END
		FROM pronto_inbox_sends WHERE key = $1`, key[:], abandoned.Seconds()).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) { // refused just now: the person sees that, and may try again
		return Sending, nil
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
