package audit

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgres_RecordAndRecentMergesAITools(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	// Arrange
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS kb_chunks, kb_documents, business_profiles, kb_audit, mcp_tokens, oauth_codes, oauth_grants, oauth_clients, team_members, admin_events, web_sources, chatwoot_inboxes, ai_pending_changes, fb_comments, bot_schedules, kb_schema_version"); err != nil {
		t.Fatal(err)
	}
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	db := &Postgres{Pool: pool}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_audit (account_id, document_id, source_key, action, actor, before, at)
		VALUES (1, 5, 'product-017', 'update', 'mcp:Claude', '{"title":"ราคา"}', now() - interval '1 minute')`); err != nil {
		t.Fatal(err)
	}

	// Act
	e1 := db.Record(ctx, Event{AccountID: 1, Actor: "john@example.com", Action: "token created", Summary: "Codex"})
	e2 := db.Record(ctx, Event{Actor: "admin password", Action: "providers saved", Summary: "chat api.openai.com"})
	e3 := db.Record(ctx, Event{AccountID: 2, Actor: "x", Action: "token created", Summary: "other account"})
	e4 := db.Record(ctx, Event{AccountID: 1, Actor: "john@example.com", Action: "knowledge deleted", Summary: "promo", Before: map[string]any{"content": "2,900"}})
	recent, err := db.Recent(ctx, 1, 10)

	// Assert
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || err != nil {
		t.Fatalf("record %v %v %v %v recent %v", e1, e2, e3, e4, err)
	}
	if len(recent) != 4 || recent[3].Action != "knowledge edited" || recent[3].Actor != "Claude (AI tool)" || recent[3].Summary != "ราคา" {
		t.Fatalf("recent = %+v, want 3 admin events (incl. service-wide) then the AI tool change", recent)
	}
	for _, r := range recent {
		if r.Summary == "other account" {
			t.Fatal("another account's change leaked into the list")
		}
		if r.Global != (r.Action == "providers saved") {
			t.Fatalf("Global = %v for %q; only the service-wide change is global", r.Global, r.Action)
		}
	}
	two, err := db.Recent(ctx, 1, 2)
	if err != nil || len(two) != 2 {
		t.Fatalf("limit 2 across the union: %d rows, %v", len(two), err)
	}
	// Retention: an entry older than the limit disappears on the next write.
	if _, err := pool.Exec(ctx, `INSERT INTO admin_events (account_id, actor, action, summary, at) VALUES (1, 'x', 'old', 'old', now() - interval '400 days')`); err != nil {
		t.Fatal(err)
	}
	pruning := &Postgres{Pool: pool, RetentionDays: 180}
	if err := pruning.Record(ctx, Event{AccountID: 1, Actor: "x", Action: "new", Summary: "new"}); err != nil {
		t.Fatal(err)
	}
	var old int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_events WHERE action = 'old'`).Scan(&old); err != nil || old != 0 {
		t.Fatalf("old entry kept: %d %v", old, err)
	}
	var kept string
	if err := pool.QueryRow(ctx, `SELECT before->>'content' FROM admin_events WHERE action = 'knowledge deleted'`).Scan(&kept); err != nil || kept != "2,900" {
		t.Fatalf("old text not kept: %q %v", kept, err)
	}
}

// History lists one account's changes from the admin pages and AI tools with
// the copies kept before each change; Entry reads one back, never another
// account's (QA F-C-03).
func TestPostgres_HistoryAndEntryAreAccountScoped(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	// Arrange
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const acct, other = 880001, 880002
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_events WHERE account_id IN (880001, 880002);
			DELETE FROM kb_audit WHERE account_id IN (880001, 880002)`)
	})
	db := &Postgres{Pool: pool}
	if _, err := pool.Exec(ctx, `INSERT INTO kb_audit (account_id, document_id, source_key, action, actor, before, at)
		VALUES (880001, 5, 'product-017', 'delete', 'mcp:Claude', '{"title":"ราคา","content":"2,900"}', now() - interval '1 minute')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Record(ctx, Event{AccountID: acct, Actor: "john@example.com", Action: "knowledge edited", Summary: "promo", Before: map[string]any{"id": 7, "content": "old"}})
	_ = db.Record(ctx, Event{AccountID: other, Actor: "x", Action: "knowledge deleted", Summary: "other", Before: map[string]any{"id": 9}})
	_ = db.Record(ctx, Event{Actor: "admin password", Action: "providers saved", Summary: "service-wide"})

	// Act
	list, err := db.History(ctx, acct, 50)
	var admin, ai Entry
	for _, e := range list {
		if e.Source == SourceAdmin {
			admin = e
		} else {
			ai = e
		}
	}
	one, oneErr := db.Entry(ctx, acct, SourceAI, ai.ID)
	_, crossErr := db.Entry(ctx, other, SourceAdmin, admin.ID)
	_, badSrc := db.Entry(ctx, acct, "nope", admin.ID)

	// Assert
	if err != nil || len(list) != 2 || list[0].Source != SourceAdmin {
		t.Fatalf("history %+v err %v: want the admin edit then the AI delete, nothing else", list, err)
	}
	if admin.Action != "knowledge edited" || string(admin.Before) == "" || admin.Actor != "john@example.com" {
		t.Fatalf("admin entry %+v", admin)
	}
	if ai.Action != "knowledge deleted" || ai.Actor != "Claude (AI tool)" || ai.DocumentID != 5 || ai.SourceKey != "product-017" || ai.Summary != "ราคา" {
		t.Fatalf("ai entry %+v", ai)
	}
	if oneErr != nil || one.ID != ai.ID || string(one.Before) != string(ai.Before) {
		t.Fatalf("entry %+v err %v", one, oneErr)
	}
	if !errors.Is(crossErr, ErrNotFound) || !errors.Is(badSrc, ErrNotFound) {
		t.Fatalf("cross-account %v, bad source %v: want ErrNotFound", crossErr, badSrc)
	}
}

// What people do with single chats is kept, but would push everything else off
// the short lists of changes.
func TestPostgres_ChatActionsAreKeptButNotListed(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	// Arrange
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	const acct = 880003
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_events WHERE account_id = 880003`)
	})
	db := &Postgres{Pool: pool}
	_ = db.Record(ctx, Event{AccountID: acct, Actor: "x@example.com", Action: "knowledge edited", Summary: "promo"})
	for range 5 {
		_ = db.Record(ctx, Event{AccountID: acct, Actor: "x@example.com", Action: "chat reply sent", Summary: "chat #41"})
	}

	// Act
	recent, err1 := db.Recent(ctx, acct, 3)
	history, err2 := db.History(ctx, acct, 3)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	for _, e := range recent {
		if e.Action == "chat reply sent" {
			t.Errorf("recent has %+v", e)
		}
	}
	if len(history) != 1 || history[0].Action != "knowledge edited" {
		t.Errorf("history %+v", history)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_events WHERE account_id = 880003`).Scan(&n); err != nil || n != 6 {
		t.Errorf("%d kept, %v", n, err)
	}
}
