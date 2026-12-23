package inbox

import (
	"context"
	"os"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testDB(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return &Postgres{Pool: pool}
}

// Whose chats are "mine": the Chatwoot user Pronto made for a person.
// Issue: DEV-Johnstocker/chatwoot#1
func TestPostgres_ChatUserIsOnlyRead(t *testing.T) {
	// Arrange
	ctx, db := context.Background(), testDB(t)
	pool := db.Pool
	clean := func() {
		_, _ = pool.Exec(ctx, "DELETE FROM pronto_chatwoot_users WHERE address LIKE 'inboxtest-%'")
		_, _ = pool.Exec(ctx, "DELETE FROM pronto_users WHERE email LIKE 'inboxtest-%'")
	}
	clean()
	t.Cleanup(clean)
	person := func(name string) (id int64) {
		if err := pool.QueryRow(ctx, "INSERT INTO pronto_users (email, role) VALUES ($1, 'team') RETURNING id", "inboxtest-"+name+"@example.com").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ready, halfway, none := person("ready"), person("halfway"), person("none")
	for id, user := range map[int64]any{ready: 987654, halfway: nil} {
		if _, err := pool.Exec(ctx, "INSERT INTO pronto_chatwoot_users (user_id, address, chatwoot_user_id) VALUES ($1, 'inboxtest-' || $1::bigint || '@inbox.invalid', $2)", id, user); err != nil {
			t.Fatal(err)
		}
	}

	for id, want := range map[int64]int64{ready: 987654, halfway: 0, none: 0} {
		// Act
		got, err := db.ChatUser(ctx, id)

		// Assert
		if err != nil || got != want {
			t.Errorf("person %d: user %d err %v, want %d", id, got, err, want)
		}
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM pronto_chatwoot_users WHERE user_id = $1", none).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("reading made %d rows (%v)", rows, err)
	}
}
