package inbox

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres reads who a person is in Chatwoot, whose row internal/identity makes
// when they first act; looking at the Inbox never makes one. It also remembers
// which messages were sent (sends.go).
type Postgres struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger // nil for the default one
}

// ChatUser is the person's Chatwoot user, or 0 when they have none yet.
func (p *Postgres) ChatUser(ctx context.Context, person int64) (int64, error) {
	var id *int64
	err := p.Pool.QueryRow(ctx, "SELECT chatwoot_user_id FROM pronto_chatwoot_users WHERE user_id = $1", person).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && id == nil {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return *id, nil
}

// Ours are those of the Chatwoot users that are a person of Pronto. The service
// user of a business is not one.
func (p *Postgres) Ours(ctx context.Context, users []int64) ([]int64, error) {
	rows, err := p.Pool.Query(ctx, "SELECT chatwoot_user_id FROM pronto_chatwoot_users WHERE user_id IS NOT NULL AND chatwoot_user_id = ANY($1)", users)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}
