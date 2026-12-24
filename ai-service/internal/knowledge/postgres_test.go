package knowledge

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/embed"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration test: set TEST_DATABASE_URL to an empty scratch database with
// pgvector available, e.g. postgres://postgres:...@localhost:5432/ai_service_test.
// The test drops and recreates the kb_* and business_profiles tables.
func openTestDB(t *testing.T) *Postgres {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS kb_chunks, kb_documents, business_profiles, kb_audit, mcp_tokens, oauth_codes, oauth_grants, oauth_clients, team_members, admin_events, web_sources, chatwoot_inboxes, ai_pending_changes, fb_comments, bot_schedules, bot_images, reply_ratings, sales, bot_images_removed, pronto_inbox_sends, pronto_chatwoot_members, pronto_chatwoot_users, pronto_backup_codes, pronto_links, pronto_sessions, pronto_user_accounts, pronto_users, kb_schema_version"); err != nil {
		t.Fatal(err)
	}
	p := &Postgres{Pool: pool}
	if err := p.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Migrate(ctx); err != nil { // second run must be a no-op
		t.Fatalf("re-migrate: %v", err)
	}
	return p
}

// axis returns a unit vector along dimension i, so similarity is exact.
func axis(i int) []float32 {
	v := make([]float32, embed.Dimensions)
	v[i] = 1
	return v
}

func TestPostgres_InsertSearchScopesAndDelete(t *testing.T) {
	// Arrange
	p := openTestDB(t)
	ctx := context.Background()
	add := func(acct, inbox int64, title string, dim int, model string) int64 {
		id, err := p.Insert(ctx, Document{AccountID: acct, InboxID: inbox, Kind: KindText, Title: title, Content: "c"},
			model, []Chunk{{Ord: 0, Content: title, Embedding: axis(dim)}})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	shared := add(1, 0, "all inboxes", 0, "m1")
	add(1, 5, "inbox 5", 0, "m1")
	add(1, 6, "inbox 6", 0, "m1")
	add(2, 0, "other account", 0, "m1")
	add(1, 0, "old model", 0, "m0")
	add(1, 0, "unrelated", 1, "m1")

	// Act
	hits, err := p.Search(ctx, Query{AccountID: 1, InboxID: 5, Model: "m1", Vector: axis(0), Limit: 10})

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, h := range hits {
		got[h.Title] = h.Score
	}
	if len(got) != 3 || got["all inboxes"] < 0.99 || got["inbox 5"] < 0.99 || got["unrelated"] > 0.01 {
		t.Errorf("hits = %v", got)
	}
	if hits[len(hits)-1].Title != "unrelated" {
		t.Errorf("not ordered by similarity: %+v", hits)
	}

	// Act: list shows stale chunks for the old model; delete is account-scoped.
	docs, errList := p.List(ctx, 1, "m1")
	errOther := p.Delete(ctx, 2, shared)
	errOwn := p.Delete(ctx, 1, shared)

	// Assert
	if errList != nil || len(docs) != 5 {
		t.Fatalf("list: %d docs, err=%v", len(docs), errList)
	}
	stale := 0
	for _, d := range docs {
		stale += d.StaleChunks
	}
	if stale != 1 {
		t.Errorf("stale chunks = %d, want 1", stale)
	}
	if !errors.Is(errOther, ErrNotFound) || errOwn != nil {
		t.Errorf("delete other=%v own=%v", errOther, errOwn)
	}
}

func TestPostgres_ReplaceChunks(t *testing.T) {
	// Arrange
	p := openTestDB(t)
	ctx := context.Background()
	id, err := p.Insert(ctx, Document{AccountID: 1, Kind: KindText, Title: "t", Content: "c"},
		"m0", []Chunk{{Content: "a", Embedding: axis(0)}, {Ord: 1, Content: "b", Embedding: axis(1)}})
	if err != nil {
		t.Fatal(err)
	}

	read, _ := p.Get(ctx, 1, id)

	// Act
	err = p.ReplaceChunks(ctx, read, "m1", []Chunk{{Content: "new", Embedding: axis(2)}})
	missing := p.ReplaceChunks(ctx, Document{ID: id + 999, AccountID: 1}, "m1", nil)
	otherAcct := p.ReplaceChunks(ctx, Document{ID: id, AccountID: 2, UpdatedAt: read.UpdatedAt}, "m1", nil)

	// Assert
	if err != nil || !errors.Is(missing, ErrNotFound) || !errors.Is(otherAcct, ErrNotFound) {
		t.Fatalf("err=%v missing=%v otherAcct=%v", err, missing, otherAcct)
	}
	docs, _ := p.List(ctx, 1, "m1")
	if len(docs) != 1 || docs[0].Chunks != 1 || docs[0].StaleChunks != 0 {
		t.Errorf("docs = %+v", docs)
	}
}

// Schema v2 creates business_profiles; the profile store reads and writes it.
func TestPostgres_BusinessProfileRoundTrip(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	store := &profile.Postgres{Pool: db.Pool}
	ctx := context.Background()

	// Act: an unknown account reads as empty, then save twice (upsert).
	empty, errEmpty := store.Get(ctx, 7)
	errFirst := store.Save(ctx, profile.Profile{AccountID: 7, BusinessName: "First", Rules: "ห้ามให้ส่วนลด", Features: profile.Features{Voice: true, Stickers: true}})
	errSecond := store.Save(ctx, profile.Profile{AccountID: 7, BusinessName: "Johnstocker AI Studio", About: "คอร์สออนไลน์", BankTransfer: "ไทยพาณิชย์ 9952310945"})
	errInvalid := store.Save(ctx, profile.Profile{AccountID: 0, BusinessName: "x"})
	got, errGet := store.Get(ctx, 7)
	other, _ := store.Get(ctx, 8)

	// Assert
	for _, err := range []error{errEmpty, errFirst, errSecond, errGet} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if !empty.Empty() || empty.AccountID != 7 {
		t.Errorf("unknown account = %+v, want an empty profile for account 7", empty)
	}
	if errInvalid == nil {
		t.Error("saving account 0 succeeded, want a validation error")
	}
	if got.BusinessName != "Johnstocker AI Studio" || got.About != "คอร์สออนไลน์" || got.BankTransfer != "ไทยพาณิชย์ 9952310945" || got.Rules != "" || got.UpdatedAt.IsZero() ||
		got.Features != (profile.Features{}) {
		t.Errorf("after upsert = %+v", got)
	}
	if !other.Empty() {
		t.Errorf("account 8 = %+v, want empty (profiles are per account)", other)
	}
}

// Schema v24 adds the typing-time switch; it is stored and read like the others.
func TestPostgres_TypingSwitchRoundTrip(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	store := &profile.Postgres{Pool: db.Pool}

	// Act
	errOn := store.Save(ctx, profile.Profile{AccountID: 9, BusinessName: "Shop", Features: profile.Features{Typing: true}})
	on, errGetOn := store.Get(ctx, 9)
	errOff := store.Save(ctx, profile.Profile{AccountID: 9, BusinessName: "Shop"})
	off, errGetOff := store.Get(ctx, 9)

	// Assert
	for _, err := range []error{errOn, errGetOn, errOff, errGetOff} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if !on.Features.Typing || off.Features.Typing {
		t.Errorf("typing after on = %v, after off = %v", on.Features.Typing, off.Features.Typing)
	}
}

// Production databases are at schema v1; Migrate must add business_profiles
// without touching existing knowledge.
func TestPostgres_MigratesV1ToV2(t *testing.T) {
	// Arrange: a v1 database holding one document.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DROP TABLE business_profiles;
		UPDATE kb_schema_version SET version = 1;
		INSERT INTO kb_documents (account_id, kind, title, content) VALUES (1, 'faq', 'q', 'a');`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var version, docs int
	var table *string
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version), (SELECT count(*) FROM kb_documents),
		to_regclass('business_profiles')::text`).Scan(&version, &docs, &table); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || docs != 1 || table == nil {
		t.Errorf("version=%d docs=%d business_profiles=%v, want %d, 1, present", version, docs, table, SchemaVersion)
	}
	var rls bool
	if err := db.Pool.QueryRow(ctx, "SELECT relrowsecurity FROM pg_class WHERE relname = 'business_profiles'").Scan(&rls); err != nil {
		t.Fatal(err)
	}
	if !rls {
		t.Error("row level security is off on business_profiles")
	}
	// Supabase API roles exist only on Supabase; elsewhere there is nothing to revoke.
	var exposed bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
		AND has_table_privilege(r.rolname, 'business_profiles', 'SELECT'))`).Scan(&exposed); err != nil {
		t.Fatal(err)
	}
	if exposed {
		t.Error("anon or authenticated can read business_profiles")
	}
}

// Production is at schema v2 with saved profiles; v3 adds feature switches,
// all off, without touching the saved text.
func TestPostgres_MigratesV2ToV3FeaturesOff(t *testing.T) {
	// Arrange: a v2 database holding one profile.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE business_profiles DROP COLUMN voice_enabled, DROP COLUMN images_enabled, DROP COLUMN stickers_enabled;
		UPDATE kb_schema_version SET version = 2;
		INSERT INTO business_profiles (account_id, business_name) VALUES (1, 'Johnstocker AI Studio');`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)
	got, getErr := (&profile.Postgres{Pool: db.Pool}).Get(ctx, 1)

	// Assert
	if err != nil || getErr != nil {
		t.Fatalf("migrate %v, get %v", err, getErr)
	}
	if got.BusinessName != "Johnstocker AI Studio" || got.Features != (profile.Features{}) {
		t.Errorf("after v3 = %+v, want the saved name and every feature off", got)
	}
	var rls, exposed bool
	if err := db.Pool.QueryRow(ctx, `SELECT relrowsecurity FROM pg_class WHERE relname = 'business_profiles'`).Scan(&rls); err != nil || !rls {
		t.Errorf("row level security must stay on after v3 (err %v)", err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
		AND has_table_privilege(r.rolname, 'business_profiles', 'SELECT'))`).Scan(&exposed); err != nil || exposed {
		t.Errorf("anon/authenticated must not read business_profiles after v3 (err %v)", err)
	}
}

// Rolling back to the v2 binary must not clear switches the v3 binary saved:
// its upsert (copied from develop 9a4b1f3) does not touch the new columns.
func TestPostgres_OldBinarySaveKeepsFeatureSwitches(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	store := &profile.Postgres{Pool: db.Pool}
	if err := store.Save(ctx, profile.Profile{AccountID: 1, BusinessName: "A", Features: profile.Features{Voice: true}}); err != nil {
		t.Fatal(err)
	}

	// Act: the v2 binary's Save statement.
	_, err := db.Pool.Exec(ctx, `INSERT INTO business_profiles
		(account_id, business_name, about, tone, contact, rules, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (account_id) DO UPDATE SET business_name = EXCLUDED.business_name,
		about = EXCLUDED.about, tone = EXCLUDED.tone, contact = EXCLUDED.contact,
		rules = EXCLUDED.rules, updated_at = now()`, 1, "B", "", "", "", "")
	got, getErr := store.Get(ctx, 1)

	// Assert
	if err != nil || getErr != nil || got.BusinessName != "B" || !got.Features.Voice {
		t.Errorf("after an old-binary save: %+v (err %v / %v), want name B and voice still on", got, err, getErr)
	}
}

// Production will be at schema v3 with documents; v4 adds validity dates and
// usage counters without changing what the bot finds.
func TestPostgres_MigratesV3ToV4KeepsDocumentsActive(t *testing.T) {
	// Arrange: a v3 database holding one document with a chunk.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE kb_documents DROP COLUMN valid_from, DROP COLUMN valid_until,
		DROP COLUMN use_count, DROP COLUMN last_used_at;
		UPDATE kb_schema_version SET version = 3;`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO kb_documents (account_id, kind, title, content) VALUES (1, 'faq', 'q', 'a')`); err != nil {
		t.Fatal(err)
	}
	var docID int64
	if err := db.Pool.QueryRow(ctx, "SELECT id FROM kb_documents").Scan(&docID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO kb_chunks (document_id, account_id, ord, content, embedding_model, embedding)
		VALUES ($1, 1, 0, 'q a', 'm', $2::vector)`, docID, vectorLiteral(axis(0))); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)
	hits, searchErr := db.Search(ctx, Query{AccountID: 1, Model: "m", Vector: axis(0), Limit: 3})
	docs, listErr := db.List(ctx, 1, "m")

	// Assert
	if err != nil || searchErr != nil || listErr != nil {
		t.Fatalf("migrate %v, search %v, list %v", err, searchErr, listErr)
	}
	var version int
	if err := db.Pool.QueryRow(ctx, "SELECT version FROM kb_schema_version").Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("version = %d (err %v), want %d", version, err, SchemaVersion)
	}
	if len(hits) != 1 || len(docs) != 1 || docs[0].UseCount != 0 || !docs[0].ValidUntil.IsZero() || !docs[0].LastUsedAt.IsZero() {
		t.Errorf("after v4: hits=%d docs=%+v", len(hits), docs)
	}
}

func TestPostgres_ValidityWindowHidesDocumentsFromTheBot(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Now()
	add := func(title string, from, until time.Time, dim int) {
		t.Helper()
		d := Document{AccountID: 1, Kind: KindFAQ, Title: title, Content: "x", ValidFrom: from, ValidUntil: until}
		if _, err := db.Insert(ctx, d, "m", []Chunk{{Content: title, Embedding: axis(dim)}}); err != nil {
			t.Fatal(err)
		}
	}
	add("open", time.Time{}, time.Time{}, 0)
	add("expired", now.Add(-48*time.Hour), now.Add(-time.Hour), 1)
	add("scheduled", now.Add(time.Hour), time.Time{}, 2)
	add("current", now.Add(-time.Hour), now.Add(time.Hour), 3)
	titles := func(inactive bool) map[string]bool {
		got := map[string]bool{}
		for dim := 0; dim < 4; dim++ {
			hits, err := db.Search(ctx, Query{AccountID: 1, Model: "m", Vector: axis(dim), Limit: 1, IncludeInactive: inactive})
			if err != nil {
				t.Fatal(err)
			}
			for _, h := range hits {
				if h.Score > 0.99 {
					got[h.Title] = true
				}
			}
		}
		return got
	}

	// Act
	bot, all := titles(false), titles(true)

	// Assert
	if !bot["open"] || !bot["current"] || bot["expired"] || bot["scheduled"] {
		t.Errorf("bot sees %v, want only open and current", bot)
	}
	if len(all) != 4 {
		t.Errorf("duplicate check sees %v, want all four", all)
	}
}

func TestPostgres_UpdateGetAndMarkUsed(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	id, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "old", Content: "a"}, "m",
		[]Chunk{{Content: "old", Embedding: axis(0)}})
	if err != nil {
		t.Fatal(err)
	}
	until := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	// Act
	upErr := db.Update(ctx, Document{ID: id, AccountID: 1, InboxID: 5, Kind: KindFAQ, Title: "new", Content: "b", ValidUntil: until},
		"m", []Chunk{{Content: "new", Embedding: axis(1)}, {Ord: 1, Content: "new 2", Embedding: axis(2)}})
	wrongAcct := db.Update(ctx, Document{ID: id, AccountID: 2, Kind: KindFAQ, Title: "hijack", Content: "c"}, "m", nil)
	usedErr := db.MarkUsed(ctx, 1, []int64{id})
	_ = db.MarkUsed(ctx, 2, []int64{id}) // other account: no effect
	got, getErr := db.Get(ctx, 1, id)
	_, otherErr := db.Get(ctx, 2, id)
	hits, _ := db.Search(ctx, Query{AccountID: 1, InboxID: 5, Model: "m", Vector: axis(1), Limit: 5})

	// Assert
	if upErr != nil || usedErr != nil || getErr != nil {
		t.Fatalf("update %v, used %v, get %v", upErr, usedErr, getErr)
	}
	if !errors.Is(wrongAcct, ErrNotFound) || !errors.Is(otherErr, ErrNotFound) {
		t.Errorf("other account: update %v, get %v, want ErrNotFound", wrongAcct, otherErr)
	}
	if got.Title != "new" || got.InboxID != 5 || !got.ValidUntil.Equal(until) || got.UseCount != 1 || got.LastUsedAt.IsZero() {
		t.Errorf("after update = %+v", got)
	}
	if len(hits) != 2 || hits[0].Title != "new" {
		t.Errorf("chunks not replaced: %+v", hits)
	}
}

// A re-index that read a document before an admin edited it must not write
// chunks of the old text over the edit.
func TestPostgres_ReplaceChunksSkipsEditedDocument(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	id, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "old", Content: "a"}, "m",
		[]Chunk{{Content: "old", Embedding: axis(0)}})
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := db.Get(ctx, 1, id) // re-index reads here...
	if err := db.Update(ctx, Document{ID: id, AccountID: 1, Kind: KindFAQ, Title: "new", Content: "b"}, "m",
		[]Chunk{{Content: "new", Embedding: axis(1)}}); err != nil { // ...admin edits...
		t.Fatal(err)
	}

	// Act: ...then re-index writes chunks of the old text.
	err = db.ReplaceChunks(ctx, stale, "m", []Chunk{{Content: "old", Embedding: axis(0)}})
	hits, _ := db.Search(ctx, Query{AccountID: 1, Model: "m", Vector: axis(1), Limit: 5})

	// Assert
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v, want ErrChanged", err)
	}
	if len(hits) != 1 || hits[0].Content != "new" {
		t.Errorf("chunks after = %+v, want only the edited text", hits)
	}
}

// The validity filter must hold when the planner uses the HNSW index with
// iterative scans (small tables otherwise get a sequential scan): expired
// documents nearest to the query must be skipped, not returned or starve
// the result.
func TestPostgres_ValidityFilterThroughHNSWIndex(t *testing.T) {
	// Arrange: 30 expired documents right next to the query, 1 active further away.
	db := openTestDB(t)
	ctx := context.Background()
	past := time.Now().Add(-time.Hour)
	near := func(i int) []float32 {
		v := axis(0)
		v[1+i] = 0.01
		return v
	}
	for i := 0; i < 30; i++ {
		if _, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "expired", Content: "x", ValidUntil: past},
			"m", []Chunk{{Content: "expired", Embedding: near(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	active := axis(0)
	active[100] = 0.5
	if _, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "active", Content: "x"},
		"m", []Chunk{{Content: "active", Embedding: active}}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, "SET LOCAL enable_seqscan = off; SET LOCAL enable_sort = off; SET LOCAL hnsw.iterative_scan = relaxed_order"); err != nil {
		t.Fatal(err)
	}
	const q = `SELECT d.title FROM kb_chunks c JOIN kb_documents d ON d.id = c.document_id
		WHERE c.account_id = $2 AND (c.inbox_id IS NULL OR c.inbox_id = $3) AND c.embedding_model = $4
		  AND ($6 OR ((d.valid_from IS NULL OR d.valid_from <= now()) AND (d.valid_until IS NULL OR d.valid_until > now())))
		ORDER BY c.embedding <=> $1::vector LIMIT $5`
	args := []any{vectorLiteral(axis(0)), int64(1), int64(0), "m", 3, false}

	// Act
	var plan strings.Builder
	rows, err := tx.Query(ctx, "EXPLAIN "+q, args...)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		_ = rows.Scan(&line)
		plan.WriteString(line + "\n")
	}
	rows.Close()
	var titles []string
	rows, err = tx.Query(ctx, q, args...)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var title string
		_ = rows.Scan(&title)
		titles = append(titles, title)
	}
	rows.Close()

	// Assert
	if !strings.Contains(plan.String(), "kb_chunks_embedding") {
		t.Fatalf("plan does not use the HNSW index:\n%s", plan.String())
	}
	if len(titles) != 1 || titles[0] != "active" {
		t.Errorf("titles = %v, want only the active document", titles)
	}
}

// Production may jump from v2 to v4 in one Migrate call.
func TestPostgres_MigratesV2ToLatestInOneStep(t *testing.T) {
	// Arrange: a v2 database with a document and a profile.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DROP TABLE chatwoot_inboxes, web_sources, admin_events, team_members, oauth_codes, oauth_grants, oauth_clients, mcp_tokens, kb_audit;
		DROP INDEX kb_documents_source_key_idx;
		ALTER TABLE kb_documents DROP CONSTRAINT kb_documents_source_key_check, DROP COLUMN source_key;
		ALTER TABLE business_profiles DROP COLUMN voice_enabled, DROP COLUMN images_enabled, DROP COLUMN stickers_enabled;
		ALTER TABLE kb_documents DROP COLUMN valid_from, DROP COLUMN valid_until, DROP COLUMN use_count, DROP COLUMN last_used_at;
		UPDATE kb_schema_version SET version = 2;
		INSERT INTO business_profiles (account_id, business_name) VALUES (1, 'A');
		INSERT INTO kb_documents (account_id, kind, title, content) VALUES (1, 'faq', 'q', 'a');`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)

	// Assert
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var version, cols int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM information_schema.columns WHERE
		  (table_name = 'business_profiles' AND column_name IN ('voice_enabled', 'images_enabled', 'stickers_enabled')) OR
		  (table_name = 'kb_documents' AND column_name IN ('valid_from', 'valid_until', 'use_count', 'last_used_at')))`).Scan(&version, &cols); err != nil {
		t.Fatal(err)
	}
	var objects int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('kb_audit') IS NOT NULL)::int + (to_regclass('mcp_tokens') IS NOT NULL)::int
		+ (to_regclass('kb_documents_source_key_idx') IS NOT NULL)::int
		+ (SELECT count(*) FROM information_schema.columns WHERE table_name = 'kb_documents' AND column_name = 'source_key')::int`).Scan(&objects); err != nil {
		t.Fatal(err)
	}
	if objects != 4 {
		t.Errorf("v5 objects present = %d, want 4 (kb_audit, mcp_tokens, key index, source_key)", objects)
	}
	var v6 int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('oauth_clients') IS NOT NULL)::int + (to_regclass('oauth_codes') IS NOT NULL)::int
		+ (to_regclass('oauth_grants') IS NOT NULL)::int + (to_regclass('mcp_tokens_grant_idx') IS NOT NULL)::int
		+ (SELECT count(*) FROM pg_constraint WHERE conrelid = 'mcp_tokens'::regclass AND contype = 'f' AND confdeltype = 'c')::int
		+ (SELECT count(*) FROM pg_class WHERE relname IN ('oauth_clients', 'oauth_codes', 'oauth_grants') AND relrowsecurity)::int`).Scan(&v6); err != nil {
		t.Fatal(err)
	}
	if v6 != 8 {
		t.Errorf("v6 objects present = %d, want 8 (3 tables, grant index, cascade FK, RLS on 3)", v6)
	}
	var v7 int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('team_members') IS NOT NULL)::int
		+ (SELECT count(*) FROM information_schema.columns WHERE column_name = 'approved_by' AND table_name IN ('oauth_grants', 'oauth_codes') AND table_schema = current_schema())::int
		+ (SELECT count(*) FROM pg_class WHERE relname = 'team_members' AND relrowsecurity)::int`).Scan(&v7); err != nil {
		t.Fatal(err)
	}
	if v7 != 4 {
		t.Errorf("v7 objects present = %d, want 4 (team_members, 2 approved_by, RLS)", v7)
	}
	var v8 int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('admin_events') IS NOT NULL)::int
		+ (to_regclass('admin_events_account_idx') IS NOT NULL)::int
		+ (SELECT count(*) FROM pg_class WHERE relname = 'admin_events' AND relrowsecurity)::int`).Scan(&v8); err != nil {
		t.Fatal(err)
	}
	if v8 != 3 {
		t.Errorf("v8 objects present = %d, want 3 (admin_events, index, RLS)", v8)
	}
	var v9 int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('web_sources') IS NOT NULL)::int
		+ (SELECT count(*) FROM pg_class WHERE relname = 'web_sources' AND relrowsecurity)::int`).Scan(&v9); err != nil {
		t.Fatal(err)
	}
	if v9 != 2 {
		t.Errorf("v9 objects present = %d, want 2 (web_sources, RLS)", v9)
	}
	var v10 int
	if err := db.Pool.QueryRow(ctx, `SELECT (to_regclass('chatwoot_inboxes') IS NOT NULL)::int
		+ (SELECT count(*) FROM pg_class WHERE relname = 'chatwoot_inboxes' AND relrowsecurity)::int`).Scan(&v10); err != nil {
		t.Fatal(err)
	}
	if v10 != 2 {
		t.Errorf("v10 objects present = %d, want 2 (chatwoot_inboxes, RLS)", v10)
	}
	var v11 int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'web_sources' AND column_name IN ('kind', 'item_count')`).Scan(&v11); err != nil {
		t.Fatal(err)
	}
	if v11 != 2 {
		t.Errorf("v11 columns present = %d, want 2 (kind, item_count)", v11)
	}
	docs, _ := db.List(ctx, 1, "m")
	if len(docs) == 1 && docs[0].SourceKey != "" {
		t.Errorf("existing document got a key: %q", docs[0].SourceKey)
	}
	if version != SchemaVersion || cols != 7 || len(docs) != 1 || docs[0].Status(time.Now()) != StatusActive {
		t.Errorf("version=%d new columns=%d docs=%+v, want %d, 7, one active document", version, cols, docs, SchemaVersion)
	}
}

func TestPostgres_SourceKeyUniquePerAccount(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	add := func(acct int64, key string) error {
		_, err := db.Insert(ctx, Document{AccountID: acct, Kind: KindFAQ, Title: "q", Content: "a", SourceKey: key}, "m",
			[]Chunk{{Content: "q", Embedding: axis(0)}})
		return err
	}

	// Act
	first, dup, otherAcct, noKey1, noKey2 := add(1, "product-017"), add(1, "product-017"), add(2, "product-017"), add(1, ""), add(1, "")
	got, getErr := db.GetByKey(ctx, 1, "product-017")
	_, missing := db.GetByKey(ctx, 3, "product-017")

	// Assert
	if first != nil || dup == nil || otherAcct != nil || noKey1 != nil || noKey2 != nil {
		t.Fatalf("first=%v dup=%v otherAcct=%v noKey=%v/%v", first, dup, otherAcct, noKey1, noKey2)
	}
	if getErr != nil || got.SourceKey != "product-017" || got.AccountID != 1 || !errors.Is(missing, ErrNotFound) {
		t.Errorf("get=%+v err=%v missing=%v", got, getErr, missing)
	}
}

func TestPostgres_UpdateKeepsSourceKeyAndOldBinaryWorks(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	id, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "q", Content: "a", SourceKey: "product-017"}, "m",
		[]Chunk{{Content: "q", Embedding: axis(0)}})
	if err != nil {
		t.Fatal(err)
	}

	// Act: an admin edit (no key in the form), then the v4 binary's statements.
	upErr := db.Update(ctx, Document{ID: id, AccountID: 1, Kind: KindFAQ, Title: "q2", Content: "b"}, "m",
		[]Chunk{{Content: "q2", Embedding: axis(1)}})
	_, oldInsert := db.Pool.Exec(ctx, `INSERT INTO kb_documents (account_id, inbox_id, kind, title, content, valid_from, valid_until)
		VALUES (1, NULL, 'faq', 'old binary', 'x', NULL, NULL)`)
	rows, oldSelect := db.Pool.Query(ctx, `SELECT d.id, d.account_id, COALESCE(d.inbox_id, 0), d.kind, d.title, d.content, d.updated_at,
		d.valid_from, d.valid_until, d.use_count, d.last_used_at FROM kb_documents d WHERE d.account_id = 1`)
	if oldSelect == nil {
		rows.Close()
	}
	got, _ := db.Get(ctx, 1, id)

	// Assert
	if upErr != nil || oldInsert != nil || oldSelect != nil {
		t.Fatalf("update %v, old insert %v, old select %v", upErr, oldInsert, oldSelect)
	}
	if got.SourceKey != "product-017" || got.Title != "q2" {
		t.Errorf("after edit = %+v, want the key kept", got)
	}
}

func TestPostgres_DatabaseRefusesBadKeys(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	bad := []string{"", "has space", "tab\there", strings.Repeat("k", 501)}

	for _, k := range bad {
		// Act
		_, err := db.Pool.Exec(ctx, `INSERT INTO kb_documents (account_id, kind, title, content, source_key) VALUES (1, 'faq', 'q', 'a', $1)`, k)

		// Assert
		if err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}

func TestPostgres_ConcurrentSameNewKeyBecomesUpdate(t *testing.T) {
	// Arrange: the key appears between the service's lookup and its insert.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "first", Content: "a", SourceKey: "k"}, "m",
		[]Chunk{{Content: "first", Embedding: axis(0)}}); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := db.Insert(ctx, Document{AccountID: 1, Kind: KindFAQ, Title: "second", Content: "b", SourceKey: "k"}, "m",
		[]Chunk{{Content: "second", Embedding: axis(1)}})

	// Assert
	if !errors.Is(err, ErrKeyTaken) {
		t.Fatalf("err = %v, want ErrKeyTaken", err)
	}
}

func TestPostgres_SimilarNeverSeesOtherAccounts(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Insert(ctx, Document{AccountID: 2, Kind: KindFAQ, Title: "secret price", Content: "x"}, "m",
		[]Chunk{{Content: "secret", Embedding: axis(0)}}); err != nil {
		t.Fatal(err)
	}

	// Act
	hits, err := db.Search(ctx, Query{AccountID: 1, Model: "m", Vector: axis(0), Limit: 8, IncludeInactive: true})

	// Assert
	if err != nil || len(hits) != 0 {
		t.Fatalf("hits=%+v err=%v", hits, err)
	}
}

func TestPostgres_ListByKeyPrefixStaysInAccountAndFeed(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	for _, d := range []Document{
		{AccountID: 1, Kind: KindText, Title: "a", Content: "a", SourceKey: "feed:1:a"},
		{AccountID: 1, Kind: KindText, Title: "b", Content: "b", SourceKey: "feed:1:b"},
		{AccountID: 1, Kind: KindText, Title: "c", Content: "c", SourceKey: "feed:10:a"},
		{AccountID: 2, Kind: KindText, Title: "d", Content: "d", SourceKey: "feed:1:a"},
		{AccountID: 1, Kind: KindText, Title: "e", Content: "e", SourceKey: "product-001"},
		{AccountID: 1, Kind: KindText, Title: "f", Content: "f"},
	} {
		if _, err := db.Insert(ctx, d, "m", nil); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	got, err := db.ListByKeyPrefix(ctx, 1, "feed:1:")
	pct, err2 := db.ListByKeyPrefix(ctx, 1, "%") // LIKE wildcards are plain text here

	// Assert
	if err != nil || err2 != nil || len(got) != 2 || got[0].SourceKey != "feed:1:a" || got[1].SourceKey != "feed:1:b" || len(pct) != 0 {
		t.Errorf("got=%+v pct=%d err=%v %v", got, len(pct), err, err2)
	}
}

func TestPostgres_V11ConstraintsAndOldBinaryInsert(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()

	// Act: the v10 binary inserts without kind or item_count.
	var kind string
	var items int
	oldErr := db.Pool.QueryRow(ctx, `INSERT INTO web_sources (account_id, url) VALUES (1, 'https://example.com/a')
		RETURNING kind, item_count`).Scan(&kind, &items)
	_, badKind := db.Pool.Exec(ctx, "INSERT INTO web_sources (account_id, url, kind) VALUES (1, 'https://example.com/b', 'rss')")
	_, negative := db.Pool.Exec(ctx, "INSERT INTO web_sources (account_id, url, item_count) VALUES (1, 'https://example.com/c', -1)")
	_, huge := db.Pool.Exec(ctx, "INSERT INTO web_sources (account_id, url, item_count) VALUES (1, 'https://example.com/d', 100001)")

	// Assert
	if oldErr != nil || kind != "page" || items != 0 {
		t.Errorf("old insert: err=%v kind=%q items=%d, want page and 0", oldErr, kind, items)
	}
	if badKind == nil || negative == nil || huge == nil {
		t.Errorf("constraints: kind=%v negative=%v huge=%v, want all refused", badKind, negative, huge)
	}
}

// v12 on a Supabase-like database: anon and authenticated exist and get every
// new table and sequence by default. The upgrade from v11 must create the
// pending-changes table with row level security on and both roles shut out.
func TestPostgres_V12UpgradeShutsOutAPIRoles(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE ai_pending_changes;
		UPDATE kb_schema_version SET version = 11;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'ai_pending_changes'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'ai_pending_changes', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'ai_pending_changes_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rls, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen || seqOpen {
		t.Fatalf("version=%d rls=%v table open=%v sequence open=%v", version, rls, tableOpen, seqOpen)
	}
}

// v13 on a Supabase-like database: the upgrade from v12 must create the page
// comments table with row level security on and anon/authenticated shut out,
// and refuse an unknown status or a second row for the same comment.
func TestMigrate_V13CommentsTableIsClosedAndChecked(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE fb_comments;
		UPDATE kb_schema_version SET version = 12;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	insert := func(commentID, status string) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO fb_comments (account_id, page_id, comment_id, from_id, created_at, status)
			VALUES (1, 'p', $1, 'u', now(), $2)`, commentID, status)
		return err
	}
	okErr, dupErr, badStatus := insert("c1", "new"), insert("c1", "new"), insert("c2", "posted")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'fb_comments'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'fb_comments', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'fb_comments_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rls, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen || seqOpen {
		t.Fatalf("version=%d rls=%v table open=%v sequence open=%v", version, rls, tableOpen, seqOpen)
	}
	if okErr != nil || dupErr == nil || badStatus == nil {
		t.Fatalf("insert ok=%v duplicate=%v bad status=%v", okErr, dupErr, badStatus)
	}
}

// v18 on a Supabase-like database: the upgrade from v17 must create the bot
// switch table with row level security on and anon/authenticated shut out,
// and refuse an unknown mode or a days list that is not seven days.
func TestMigrate_V18BotSchedulesIsClosedAndChecked(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		DROP TABLE bot_schedules;
		UPDATE kb_schema_version SET version = 17;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;`)
	})
	week := `[{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0},{"on":true,"from":0,"to":0}]`

	// Act
	err := db.Migrate(ctx)
	insert := func(acct int, mode, days string) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO bot_schedules (account_id, mode, days) VALUES ($1, $2, $3::jsonb)`, acct, mode, days)
		return err
	}
	okErr, badMode, shortWeek, badAcct := insert(1, "off", week), insert(2, "sometimes", week), insert(3, "on", "[]"), insert(0, "on", week)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'bot_schedules'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'bot_schedules', 'SELECT,INSERT,UPDATE,DELETE'))`).Scan(&version, &rls, &tableOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen {
		t.Fatalf("version=%d rls=%v table open=%v", version, rls, tableOpen)
	}
	if okErr != nil || badMode == nil || shortWeek == nil || badAcct == nil {
		t.Fatalf("insert ok=%v bad mode=%v short week=%v bad account=%v", okErr, badMode, shortWeek, badAcct)
	}
}

// v19 on a Supabase-like database: the upgrade from v18 must create the
// ratings table with row level security on, anon/authenticated shut out of
// the table and its id sequence, and refuse values the page never sends.
func TestMigrate_V19ReplyRatingsIsClosedAndChecked(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE reply_ratings;
		UPDATE kb_schema_version SET version = 18;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	insert := func(msg, rating int, reason, note string) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO reply_ratings (account_id, conversation_id, message_id, rating, reason, note)
			VALUES (1, 2, $1, $2, $3, $4)`, msg, rating, reason, note)
		return err
	}
	okErr := insert(10, -1, "missed_sale", "ควรเสนอคูปอง")
	zero, unknown, longNote, dup := insert(11, 0, "", ""), insert(12, -1, "rude", ""), insert(13, 1, "", strings.Repeat("ก", 1001)), insert(10, 1, "", "")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'reply_ratings'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'reply_ratings', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'reply_ratings_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rls, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen || seqOpen {
		t.Fatalf("version=%d rls=%v table open=%v sequence open=%v", version, rls, tableOpen, seqOpen)
	}
	if okErr != nil || zero == nil || unknown == nil || longNote == nil || dup == nil {
		t.Fatalf("insert ok=%v zero=%v unknown=%v long note=%v duplicate=%v", okErr, zero, unknown, longNote, dup)
	}
}

func TestMigrate_V20SalesIsClosedAndChecked(t *testing.T) {
	// Arrange: a version-19 database where the API roles get new tables by default.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE sales;
		UPDATE kb_schema_version SET version = 19;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	insert := func(conv int, status, credit string, amount int64) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO sales (account_id, conversation_id, status, credit, amount_satang)
			VALUES (1, $1, $2, $3, $4)`, conv, status, credit, amount)
		return err
	}
	okErr := insert(10, "paid", "bot", 390000)
	badStatus, badCredit, negative, dup := insert(11, "refund", "", 1), insert(12, "paid", "ai", 1), insert(13, "paid", "", -1), insert(10, "slip", "", 1)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'sales'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'sales', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'sales_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rls, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen || seqOpen {
		t.Fatalf("version=%d rls=%v table open=%v sequence open=%v", version, rls, tableOpen, seqOpen)
	}
	if okErr != nil || badStatus == nil || badCredit == nil || negative == nil || dup == nil {
		t.Fatalf("insert ok=%v status=%v credit=%v negative=%v duplicate=%v", okErr, badStatus, badCredit, negative, dup)
	}
}

func TestMigrate_V18ToV20InOneStepTwice(t *testing.T) {
	// Arrange: production's path, a version-18 database where the API roles
	// get new tables by default, migrated to v19 and v20 in one Migrate.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE reply_ratings, sales;
		UPDATE kb_schema_version SET version = 18;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	first, second := db.Migrate(ctx), db.Migrate(ctx)

	// Assert
	if first != nil || second != nil {
		t.Fatalf("migrate: %v / %v", first, second)
	}
	for _, table := range []string{"reply_ratings", "sales"} {
		var rls, open bool
		if err := db.Pool.QueryRow(ctx, `SELECT relrowsecurity,
			EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
				AND (has_table_privilege(r.rolname, $1, 'SELECT,INSERT,UPDATE,DELETE')
				OR has_sequence_privilege(r.rolname, $1 || '_id_seq', 'USAGE,SELECT,UPDATE')))
			FROM pg_class WHERE relname = $1`, table).Scan(&rls, &open); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if !rls || open {
			t.Fatalf("%s: rls=%v open=%v", table, rls, open)
		}
	}
}

func TestMigrate_V14KeepsWhenRepliesWereSent(t *testing.T) {
	// Arrange: a version-13 database with one sent and one dismissed comment
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE fb_comments DROP COLUMN replied_at;
		UPDATE kb_schema_version SET version = 13;
		INSERT INTO fb_comments (account_id, page_id, comment_id, from_id, created_at, status, decided_at) VALUES
			(1, 'p', 'sent', 'u', now(), 'sent', '2026-11-11 10:00:00+00'),
			(1, 'p', 'dismissed', 'u', now(), 'dismissed', '2026-11-11 11:00:00+00');`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)

	// Assert
	if err != nil || again != nil {
		t.Fatalf("migrate %v, again %v", err, again)
	}
	var version int
	var sent, dismissed *time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT replied_at FROM fb_comments WHERE comment_id = 'sent'),
		(SELECT replied_at FROM fb_comments WHERE comment_id = 'dismissed')`).Scan(&version, &sent, &dismissed); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	if version != SchemaVersion || sent == nil || !sent.Equal(want) || dismissed != nil {
		t.Fatalf("version=%d sent=%v dismissed=%v", version, sent, dismissed)
	}
}

func TestMigrate_V15AcceptsSourceProposalsAndKeepsRows(t *testing.T) {
	// Arrange: a v14 database with the old kind rule and a waiting change.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		ALTER TABLE ai_pending_changes DROP CONSTRAINT ai_pending_changes_kind_check;
		ALTER TABLE ai_pending_changes ADD CONSTRAINT ai_pending_changes_kind_check CHECK (kind IN ('profile', 'document'));
		INSERT INTO ai_pending_changes (account_id, kind, target, proposed, actor) VALUES (1, 'document', 'hours', '{}', 'claude');
		UPDATE kb_schema_version SET version = 14;`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)
	_, sourceErr := db.Pool.Exec(ctx, `INSERT INTO ai_pending_changes (account_id, kind, target, proposed, actor)
		VALUES (1, 'source', 'https://example.com/data.csv', '{}', 'claude')`)
	_, badErr := db.Pool.Exec(ctx, `INSERT INTO ai_pending_changes (account_id, kind, target, proposed, actor)
		VALUES (1, 'settings', 'x', '{}', 'claude')`)

	// Assert
	var version, kept int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM ai_pending_changes WHERE kind = 'document' AND target = 'hours')`).Scan(&version, &kept); err != nil {
		t.Fatal(err)
	}
	if err != nil || again != nil || version != SchemaVersion || kept != 1 {
		t.Fatalf("migrate=%v again=%v version=%d kept=%d", err, again, version, kept)
	}
	if sourceErr != nil || badErr == nil {
		t.Fatalf("source insert=%v, unknown kind insert=%v (want accepted, refused)", sourceErr, badErr)
	}
}

func TestMigrate_V15KeepsTheOneProfileRowRule(t *testing.T) {
	// Arrange: a fresh database, migrated from v1 with Postgres's own constraint names.
	db := openTestDB(t)
	ctx := context.Background()

	// Act
	_, profileErr := db.Pool.Exec(ctx, `INSERT INTO ai_pending_changes (account_id, kind, target, proposed, actor)
		VALUES (1, 'profile', 'not-profile', '{}', 'claude')`)
	var kindChecks int
	err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_constraint
		WHERE conrelid = 'ai_pending_changes'::regclass AND contype = 'c'
		AND pg_get_constraintdef(oid) LIKE '%''source''%'`).Scan(&kindChecks)

	// Assert
	if profileErr == nil {
		t.Fatal("the one-profile-row rule was dropped: a profile change with another target was accepted")
	}
	if err != nil || kindChecks != 1 {
		t.Fatalf("kind checks allowing source = %d, %v; want exactly 1", kindChecks, err)
	}
}

func TestMigrate_V16AddsAnEmptyBankTransfer(t *testing.T) {
	// Arrange: a v15 database with a saved profile and no bank column.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE business_profiles DROP COLUMN bank_transfer;
		INSERT INTO business_profiles (account_id, business_name) VALUES (1, 'Shop');
		UPDATE kb_schema_version SET version = 15;`); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)
	got, getErr := (&profile.Postgres{Pool: db.Pool}).Get(ctx, 1)

	// Assert
	if err != nil || again != nil || getErr != nil {
		t.Fatalf("migrate %v, again %v, get %v", err, again, getErr)
	}
	if got.BusinessName != "Shop" || got.BankTransfer != "" {
		t.Errorf("after v16 = %+v, want the profile kept with an empty bank field", got)
	}
}

// v17 on a Supabase-like database: the bot image table must come with row
// level security on and the API roles shut out.
func TestPostgres_V17UpgradeShutsOutAPIRoles(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE bot_images;
		UPDATE kb_schema_version SET version = 16;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, open, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'bot_images'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'bot_images', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'bot_images_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rls, &open, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || open || seqOpen {
		t.Fatalf("version=%d rls=%v open=%v sequence open=%v", version, rls, open, seqOpen)
	}
	_, bad := db.Pool.Exec(ctx, `INSERT INTO bot_images (account_id, name, name_key, content_type, data) VALUES (0, 'x', 'x', 'image/png', '\x01')`)
	if bad == nil {
		t.Error("account 0 must be refused")
	}
}

// v21 on a Supabase-like database: the upgrade from v20 must create the
// removed-pictures table with row level security on, anon/authenticated shut
// out of the table and its id sequence, and refuse rows the store never
// writes; existing pictures are untouched.
func TestMigrate_V21KeepsRemovedPicturesPrivate(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE bot_images_removed;
		UPDATE kb_schema_version SET version = 20;
		INSERT INTO bot_images (account_id, name, name_key, content_type, data) VALUES (987001, 'kept', 'kept', 'image/png', '\x01');`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;
			DELETE FROM bot_images WHERE account_id = 987001;`)
	})

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)
	insert := func(acct int, name, ct string) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO bot_images_removed (account_id, image_id, name, content_type, data)
			VALUES ($1, 1, $2, $3, '\x01')`, acct, name, ct)
		return err
	}
	okErr := insert(987001, "รีวิว", "image/png")
	badAcct, noName, badType := insert(0, "x", "image/png"), insert(987001, "", "image/png"), insert(987001, "x", "image/gif")
	_, _ = db.Pool.Exec(ctx, `DELETE FROM bot_images_removed WHERE account_id = 987001`)

	// Assert
	if err != nil || again != nil {
		t.Fatalf("migrate %v, again %v", err, again)
	}
	var version, kept int
	var rls, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM bot_images WHERE account_id = 987001),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'bot_images_removed'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'bot_images_removed', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'bot_images_removed_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &kept, &rls, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || kept != 1 || !rls || tableOpen || seqOpen {
		t.Fatalf("version=%d kept=%d rls=%v table open=%v sequence open=%v", version, kept, rls, tableOpen, seqOpen)
	}
	if okErr != nil || badAcct == nil || noName == nil || badType == nil {
		t.Fatalf("insert ok=%v bad account=%v no name=%v bad type=%v", okErr, badAcct, noName, badType)
	}
}

// v22 on a Supabase-like database: the upgrade from v21 must create the AI
// spend tables with row level security on, anon/authenticated shut out of the
// tables and the usage id sequence, and refuse values the service never writes.
func TestMigrateV22Spend(t *testing.T) {
	// Arrange
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE ai_usage, ai_spend_caps, ai_spend_alerts;
		UPDATE kb_schema_version SET version = 21;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	exec := func(sql string) error { _, e := db.Pool.Exec(ctx, sql); return e }
	okUsage := exec(`INSERT INTO ai_usage (account_id, purpose, model, input_tokens, output_tokens) VALUES (1, 'reply', 'gpt-6-luna', 10, 2)`)
	negTokens := exec(`INSERT INTO ai_usage (purpose, input_tokens) VALUES ('reply', -1)`)
	noPurpose := exec(`INSERT INTO ai_usage (purpose) VALUES ('')`)
	okCap := exec(`INSERT INTO ai_spend_caps (account_id, daily_micros) VALUES (0, 5000000)`)
	zeroCap := exec(`INSERT INTO ai_spend_caps (account_id, monthly_micros) VALUES (2, 0)`)
	okAlert := exec(`INSERT INTO ai_spend_alerts (account_id, period, period_start, level, cap_micros, spent_micros) VALUES (0, 'day', '2026-11-16', 80, 5000000, 4100000)`)
	badLevel := exec(`INSERT INTO ai_spend_alerts (account_id, period, period_start, level, cap_micros, spent_micros) VALUES (0, 'day', '2026-11-16', 50, 5000000, 1)`)
	dupAlert := exec(`INSERT INTO ai_spend_alerts (account_id, period, period_start, level, cap_micros, spent_micros) VALUES (0, 'day', '2026-11-16', 80, 5000000, 4200000)`)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rlsOff, tableOpen, seqOpen bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		EXISTS (SELECT 1 FROM pg_class WHERE relname IN ('ai_usage', 'ai_spend_caps', 'ai_spend_alerts') AND NOT relrowsecurity),
		EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['ai_usage', 'ai_spend_caps', 'ai_spend_alerts']) tbl
			WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, tbl, 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'ai_usage_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &rlsOff, &tableOpen, &seqOpen); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || rlsOff || tableOpen || seqOpen {
		t.Fatalf("version=%d rls off=%v table open=%v sequence open=%v", version, rlsOff, tableOpen, seqOpen)
	}
	if okUsage != nil || okCap != nil || okAlert != nil || negTokens == nil || noPurpose == nil || zeroCap == nil || badLevel == nil || dupAlert == nil {
		t.Fatalf("usage ok=%v cap ok=%v alert ok=%v neg=%v nopurpose=%v zerocap=%v badlevel=%v dup=%v",
			okUsage, okCap, okAlert, negTokens, noPurpose, zeroCap, badLevel, dupAlert)
	}
}

func TestMigrate_V23AddsLeadsClosedToAPIRoles(t *testing.T) {
	// Arrange: a version-22 database where Supabase's API roles get every new table
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE leads;
		UPDATE kb_schema_version SET version = 22;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	insert := func(conv int, stage, name string) error {
		_, err := db.Pool.Exec(ctx, `INSERT INTO leads (account_id, conversation_id, contact_name, stage)
			VALUES (1, $1, $2, $3)`, conv, name, stage)
		return err
	}
	okErr := insert(10, "asked_price", "สมชาย")
	unknown, dup, longName, zero := insert(11, "won", ""), insert(10, "quoted", ""), insert(12, "quoted", strings.Repeat("ก", 257)), insert(0, "quoted", "")

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version int
	var rls, tableOpen, seqOpen, contactIndex bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'leads'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'leads', 'SELECT,INSERT,UPDATE,DELETE')),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_sequence_privilege(r.rolname, 'leads_id_seq', 'USAGE,SELECT,UPDATE')),
		to_regclass('leads_account_contact') IS NOT NULL`).Scan(&version, &rls, &tableOpen, &seqOpen, &contactIndex); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || !rls || tableOpen || seqOpen || !contactIndex {
		t.Fatalf("version=%d rls=%v table open=%v sequence open=%v contact index=%v", version, rls, tableOpen, seqOpen, contactIndex)
	}
	if okErr != nil || unknown == nil || dup == nil || longName == nil || zero == nil {
		t.Fatalf("insert ok=%v unknown stage=%v duplicate=%v long name=%v zero conversation=%v", okErr, unknown, dup, longName, zero)
	}
}

func TestMigrate_V27AddsChatCustomersClosedAndIndexesReferralsByCustomer(t *testing.T) {
	// Arrange: a version-26 database with a saved referral, where Supabase's
	// API roles get every new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		DROP TABLE IF EXISTS chat_customers;
		DROP INDEX IF EXISTS chat_referrals_psid;
		TRUNCATE chat_referrals;
		INSERT INTO chat_referrals (page_id, psid, source, ad_id, referred_at) VALUES ('111', 'P', 'ADS', '1', now());
		UPDATE kb_schema_version SET version = 26;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	_, okLink := db.Pool.Exec(ctx, `INSERT INTO chat_customers (account_id, conversation_id, psid) VALUES (1, 10, 'P')`)
	_, emptyPSID := db.Pool.Exec(ctx, `INSERT INTO chat_customers (account_id, conversation_id, psid) VALUES (1, 11, '')`)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version, referrals int
	var rls, tableOpen, psidIndex bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM chat_referrals),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'chat_customers'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated')
			AND has_table_privilege(r.rolname, 'chat_customers', 'SELECT,INSERT,UPDATE,DELETE')),
		to_regclass('chat_referrals_psid') IS NOT NULL`).Scan(&version, &referrals, &rls, &tableOpen, &psidIndex); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || referrals != 1 || !rls || tableOpen || !psidIndex {
		t.Fatalf("version=%d referrals=%d rls=%v table open=%v psid index=%v", version, referrals, rls, tableOpen, psidIndex)
	}
	if okLink != nil || emptyPSID == nil {
		t.Fatalf("valid link err=%v, empty psid err=%v (want nil, refused)", okLink, emptyPSID)
	}
}

func TestMigrate_V28AddsPlotTablesClosedToAPIRoles(t *testing.T) {
	// Arrange: a version-27 database with a saved chat customer, where
	// Supabase's API roles get every new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE IF EXISTS conversation_items, inventory_events, inventory_price_proposals, inventory_items, inventory_collections;
		DROP TABLE IF EXISTS conversation_plots, plot_events, price_proposals, plots, plot_projects;
		TRUNCATE chat_customers;
		INSERT INTO chat_customers (account_id, conversation_id, psid) VALUES (1, 10, 'P');
		UPDATE kb_schema_version SET version = 27;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	var plotID int64
	seedErr := db.Pool.QueryRow(ctx, `WITH pr AS (INSERT INTO plot_projects (account_id, name) VALUES (1, 'P') RETURNING id)
		INSERT INTO plots (account_id, project_id, number, size_sq_wah, price_baht) SELECT 1, id, '1', 100, 390000 FROM pr RETURNING id`).Scan(&plotID)
	_, eventErr := db.Pool.Exec(ctx, `INSERT INTO plot_events (account_id, plot_id, kind) VALUES (1, $1, 'added')`, plotID)
	_, otherBusiness := db.Pool.Exec(ctx, `INSERT INTO plot_events (account_id, plot_id, kind) VALUES (2, $1, 'added')`, plotID)
	_, deleteWithHistory := db.Pool.Exec(ctx, `DELETE FROM plots WHERE id = $1`, plotID)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version, customers, rlsOn int
	var open bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM chat_customers),
		(SELECT count(*) FROM pg_class WHERE relrowsecurity AND relname IN ('plot_projects', 'plots', 'price_proposals', 'plot_events', 'conversation_plots')),
		EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['plot_projects', 'plots', 'price_proposals', 'plot_events', 'conversation_plots']) tbl
			WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, tbl, 'SELECT,INSERT,UPDATE,DELETE'))
		OR EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['plot_projects_id_seq', 'plots_id_seq', 'price_proposals_id_seq', 'plot_events_id_seq']) sq
			WHERE r.rolname IN ('anon', 'authenticated') AND has_sequence_privilege(r.rolname, sq, 'USAGE,SELECT,UPDATE'))`).Scan(&version, &customers, &rlsOn, &open); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || customers != 1 || rlsOn != 5 || open {
		t.Fatalf("version=%d customers=%d tables with rls=%d open to api roles=%v", version, customers, rlsOn, open)
	}
	if seedErr != nil || eventErr != nil || otherBusiness == nil || deleteWithHistory == nil {
		t.Fatalf("seed=%v event=%v other business=%v (want refused) delete with history=%v (want refused)", seedErr, eventErr, otherBusiness, deleteWithHistory)
	}
}

func TestMigrate_V29AddsInventoryTablesClosedToAPIRoles(t *testing.T) {
	// Arrange: a version-28 database with a plot from part 1, where
	// Supabase's API roles get every new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE IF EXISTS conversation_items, inventory_events, inventory_price_proposals, inventory_items, inventory_collections;
		TRUNCATE conversation_plots, plot_events, price_proposals, plots, plot_projects;
		WITH pr AS (INSERT INTO plot_projects (account_id, name) VALUES (1, 'P') RETURNING id)
		INSERT INTO plots (account_id, project_id, number, size_sq_wah, price_baht) SELECT 1, id, '1', 100, 390000 FROM pr;
		UPDATE kb_schema_version SET version = 28;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})

	// Act
	err := db.Migrate(ctx)
	var itemID int64
	seedErr := db.Pool.QueryRow(ctx, `WITH c AS (INSERT INTO inventory_collections (account_id, name, kind, size_unit) VALUES (1, 'B', 'car', 'km') RETURNING id)
		INSERT INTO inventory_items (account_id, collection_id, code, size, price_baht, details)
		SELECT 1, id, 'C-1', 85000, 459000, '[{"name": "Year", "value": "2019"}]' FROM c RETURNING id`).Scan(&itemID)
	_, noSize := db.Pool.Exec(ctx, `INSERT INTO inventory_items (account_id, collection_id, code, price_baht)
		SELECT 1, id, 'C-2', 1 FROM inventory_collections WHERE name = 'B'`)
	_, sameCodeOtherCase := db.Pool.Exec(ctx, `INSERT INTO inventory_items (account_id, collection_id, code, price_baht)
		SELECT 1, id, 'c-1', 1 FROM inventory_collections WHERE name = 'B'`)
	_, detailsNotList := db.Pool.Exec(ctx, `INSERT INTO inventory_items (account_id, collection_id, code, price_baht, details)
		SELECT 1, id, 'C-3', 1, '{"Year": "2019"}' FROM inventory_collections WHERE name = 'B'`)
	_, badKind := db.Pool.Exec(ctx, `INSERT INTO inventory_collections (account_id, name, kind) VALUES (1, 'X', 'boat')`)
	_, eventErr := db.Pool.Exec(ctx, `INSERT INTO inventory_events (account_id, item_id, kind) VALUES (1, $1, 'added')`, itemID)
	_, otherBusiness := db.Pool.Exec(ctx, `INSERT INTO inventory_events (account_id, item_id, kind) VALUES (2, $1, 'added')`, itemID)
	_, deleteWithHistory := db.Pool.Exec(ctx, `DELETE FROM inventory_items WHERE id = $1`, itemID)

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	var version, plotsKept, rlsOn int
	var open bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM plots),
		(SELECT count(*) FROM pg_class WHERE relrowsecurity AND relname IN ('inventory_collections', 'inventory_items', 'inventory_price_proposals', 'inventory_events', 'conversation_items')),
		EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['inventory_collections', 'inventory_items', 'inventory_price_proposals', 'inventory_events', 'conversation_items']) tbl
			WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, tbl, 'SELECT,INSERT,UPDATE,DELETE'))
		OR EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['inventory_collections_id_seq', 'inventory_items_id_seq', 'inventory_price_proposals_id_seq', 'inventory_events_id_seq']) sq
			WHERE r.rolname IN ('anon', 'authenticated') AND has_sequence_privilege(r.rolname, sq, 'USAGE,SELECT,UPDATE'))`).Scan(&version, &plotsKept, &rlsOn, &open); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || plotsKept != 1 || rlsOn != 5 || open {
		t.Fatalf("version=%d v28 plots kept=%d tables with rls=%d open to api roles=%v", version, plotsKept, rlsOn, open)
	}
	if seedErr != nil || noSize != nil || eventErr != nil {
		t.Fatalf("seed=%v item without size=%v event=%v", seedErr, noSize, eventErr)
	}
	if sameCodeOtherCase == nil || detailsNotList == nil || badKind == nil || otherBusiness == nil || deleteWithHistory == nil {
		t.Fatalf("want refused: same code other case=%v details not a list=%v unknown kind=%v other business=%v delete with history=%v",
			sameCodeOtherCase, detailsNotList, badKind, otherBusiness, deleteWithHistory)
	}
}

func TestMigrate_V30PeopleTables(t *testing.T) {
	// Arrange: a version-29 database where Supabase's API roles get every
	// new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE IF EXISTS pronto_chatwoot_members, pronto_chatwoot_users, pronto_backup_codes, pronto_links, pronto_sessions, pronto_user_accounts, pronto_users;
		UPDATE kb_schema_version SET version = 29;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})
	code := func(sql string) string {
		_, err := db.Pool.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)
	seed := code(`WITH u AS (INSERT INTO pronto_users (email, role) VALUES ('owner@example.com', 'client_owner') RETURNING id),
		a AS (INSERT INTO pronto_user_accounts (user_id, account_id) SELECT id, 1 FROM u),
		s AS (INSERT INTO pronto_sessions (token_hash, user_id, expires_at) SELECT sha256('s'), id, now() FROM u),
		l AS (INSERT INTO pronto_links (token_hash, user_id, kind, expires_at) SELECT sha256('l'), id, 'invite', now() FROM u)
		INSERT INTO pronto_backup_codes (user_id, code_hash) SELECT id, sha256('c') FROM u`)
	refused := []struct{ name, got, want string }{
		{"unknown role", code(`INSERT INTO pronto_users (email, role) VALUES ('a@example.com', 'admin')`), "23514"},
		{"same email", code(`INSERT INTO pronto_users (email, role) VALUES ('owner@example.com', 'team')`), "23505"},
		{"email not lower case", code(`INSERT INTO pronto_users (email, role) VALUES ('B@example.com', 'team')`), "23514"},
		{"long name", code(`INSERT INTO pronto_users (email, role, name) VALUES ('c@example.com', 'team', repeat('n', 101))`), "23514"},
		{"account zero", code(`INSERT INTO pronto_user_accounts (user_id, account_id) SELECT id, 0 FROM pronto_users`), "23514"},
		{"plain session token", code(`INSERT INTO pronto_sessions (token_hash, user_id, expires_at) SELECT 'plain', id, now() FROM pronto_users`), "23514"},
		{"plain link token", code(`INSERT INTO pronto_links (token_hash, user_id, kind, expires_at) SELECT 'plain', id, 'reset', now() FROM pronto_users`), "23514"},
		{"plain backup code", code(`INSERT INTO pronto_backup_codes (user_id, code_hash) SELECT id, 'plain' FROM pronto_users`), "23514"},
		{"unknown link kind", code(`INSERT INTO pronto_links (token_hash, user_id, kind, expires_at) SELECT sha256('k'), id, 'magic', now() FROM pronto_users`), "23514"},
		{"person with no creator", code(`UPDATE pronto_users SET created_by = NULL`), "23502"},
		{"link with no creator", code(`UPDATE pronto_links SET created_by = NULL`), "23502"},
		{"delete a person with history", code(`DELETE FROM pronto_users`), "23503"},
	}

	// Assert
	if err != nil || again != nil {
		t.Fatalf("migrate=%v again=%v", err, again)
	}
	if seed != "" {
		t.Fatalf("seed: %s", seed)
	}
	for _, r := range refused {
		if r.got != r.want {
			t.Errorf("%s: SQLSTATE %q, want %s", r.name, r.got, r.want)
		}
	}
	var version, people, rlsOn int
	var open, linkIndex bool
	if err := db.Pool.QueryRow(ctx, `SELECT to_regclass('pronto_links_user_id') IS NOT NULL`).Scan(&linkIndex); err != nil {
		t.Fatal(err)
	}
	if !linkIndex {
		t.Error("no index on pronto_links (user_id)")
	}
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version),
		(SELECT count(*) FROM pronto_users),
		(SELECT count(*) FROM pg_class WHERE relrowsecurity AND relname IN ('pronto_users', 'pronto_user_accounts', 'pronto_sessions', 'pronto_links', 'pronto_backup_codes')),
		EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['pronto_users', 'pronto_user_accounts', 'pronto_sessions', 'pronto_links', 'pronto_backup_codes']) tbl
			WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, tbl, 'SELECT,INSERT,UPDATE,DELETE'))
		OR EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated') AND has_sequence_privilege(r.rolname, 'pronto_users_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &people, &rlsOn, &open); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || people != 1 || rlsOn != 5 || open {
		t.Fatalf("version=%d people=%d tables with rls=%d open to api roles=%v", version, people, rlsOn, open)
	}
}

func TestMigrate_V31AddsChatwootUsersClosedToAPIRoles(t *testing.T) {
	// Arrange: a v30 database with a person, whose API roles get every new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO anon, authenticated;
		DROP TABLE pronto_chatwoot_members, pronto_chatwoot_users;
		INSERT INTO pronto_users (email, role) VALUES ('one@example.com', 'team'), ('two@example.com', 'team');
		UPDATE kb_schema_version SET version = 30;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated;
			ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM anon, authenticated;`)
	})
	code := func(sql string) string {
		_, err := db.Pool.Exec(ctx, sql)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}

	// Act
	err := db.Migrate(ctx)
	again := db.Migrate(ctx)
	seed := code(`INSERT INTO pronto_chatwoot_users (user_id, address, chatwoot_user_id) SELECT min(id), 'a@inbox.invalid', 7 FROM pronto_users;
		INSERT INTO pronto_chatwoot_members (user_id, account_id) SELECT min(id), 1 FROM pronto_users;
		INSERT INTO pronto_chatwoot_users (service_account_id, address, lower_after) VALUES (9, 's@inbox.invalid', now())`)
	refused := []struct{ name, got, want string }{
		{"second user of a person", code(`INSERT INTO pronto_chatwoot_users (user_id, address) SELECT min(id), 'b@inbox.invalid' FROM pronto_users`), "23505"},
		{"shared Chatwoot user", code(`INSERT INTO pronto_chatwoot_users (user_id, address, chatwoot_user_id) SELECT max(id), 'b@inbox.invalid', 7 FROM pronto_users`), "23505"},
		{"shared address", code(`INSERT INTO pronto_chatwoot_users (service_account_id, address) VALUES (1, 'a@inbox.invalid')`), "23505"},
		{"address that gets mail", code(`INSERT INTO pronto_chatwoot_users (service_account_id, address) VALUES (1, 'a@example.com')`), "23514"},
		{"nobody's user", code(`INSERT INTO pronto_chatwoot_users (address) VALUES ('b@inbox.invalid')`), "23514"},
		{"person and service at once", code(`INSERT INTO pronto_chatwoot_users (user_id, service_account_id, address) SELECT max(id), 1, 'b@inbox.invalid' FROM pronto_users`), "23514"},
		{"unknown person", code(`INSERT INTO pronto_chatwoot_users (user_id, address) VALUES (999999, 'b@inbox.invalid')`), "23503"},
		{"member without a user", code(`INSERT INTO pronto_chatwoot_members (user_id, account_id) SELECT max(id), 1 FROM pronto_users`), "23503"},
		{"user of a member deleted", code(`DELETE FROM pronto_chatwoot_users WHERE user_id IS NOT NULL`), "23503"},
		{"a person to lower", code(`UPDATE pronto_chatwoot_users SET lower_after = now() WHERE user_id IS NOT NULL`), "23514"},
		{"account zero", code(`INSERT INTO pronto_chatwoot_members (user_id, account_id) SELECT min(id), 0 FROM pronto_users`), "23514"},
	}

	// Assert
	if err != nil || again != nil || seed != "" {
		t.Fatalf("migrate=%v again=%v seed=%s", err, again, seed)
	}
	for _, r := range refused {
		if r.got != r.want {
			t.Errorf("%s: SQLSTATE %q, want %s", r.name, r.got, r.want)
		}
	}
	var version, people, rlsOn int
	var open bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version), (SELECT count(*) FROM pronto_users),
		(SELECT count(*) FROM pg_class WHERE relrowsecurity AND relname IN ('pronto_chatwoot_users', 'pronto_chatwoot_members')),
		EXISTS (SELECT 1 FROM pg_roles r, unnest(ARRAY['pronto_chatwoot_users', 'pronto_chatwoot_members']) tbl
			WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, tbl, 'SELECT,INSERT,UPDATE,DELETE'))
		OR EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated') AND has_sequence_privilege(r.rolname, 'pronto_chatwoot_users_id_seq', 'USAGE,SELECT,UPDATE'))`).Scan(&version, &people, &rlsOn, &open); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || people != 2 || rlsOn != 2 || open {
		t.Fatalf("version=%d people=%d tables with rls=%d open to api roles=%v", version, people, rlsOn, open)
	}
}

func TestMigrate_V32AddsSendsClosedToAPIRoles(t *testing.T) {
	// Arrange: a v31 database whose API roles get every new table.
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'anon') THEN CREATE ROLE anon NOLOGIN; END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'authenticated') THEN CREATE ROLE authenticated NOLOGIN; END IF;
		END $$;
		ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO anon, authenticated;
		DROP TABLE pronto_inbox_sends;
		INSERT INTO pronto_users (email, role) VALUES ('one@example.com', 'team');
		UPDATE kb_schema_version SET version = 31;`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM anon, authenticated`)
	})

	// Act
	err, again := db.Migrate(ctx), db.Migrate(ctx)
	_, short := db.Pool.Exec(ctx, `INSERT INTO pronto_inbox_sends (key, state) VALUES ('abc', 'sent')`)
	_, state := db.Pool.Exec(ctx, `INSERT INTO pronto_inbox_sends (key, state) VALUES (sha256('a'), 'other')`)

	// Assert
	if err != nil || again != nil || short == nil || state == nil {
		t.Fatalf("migrate=%v again=%v; a short key: %v; an unknown state: %v", err, again, short, state)
	}
	var version, people int
	var rls, open bool
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT version FROM kb_schema_version), (SELECT count(*) FROM pronto_users),
		(SELECT relrowsecurity FROM pg_class WHERE relname = 'pronto_inbox_sends'),
		EXISTS (SELECT 1 FROM pg_roles r WHERE r.rolname IN ('anon', 'authenticated') AND has_table_privilege(r.rolname, 'pronto_inbox_sends', 'SELECT,INSERT,UPDATE,DELETE'))`).
		Scan(&version, &people, &rls, &open); err != nil {
		t.Fatal(err)
	}
	if version != SchemaVersion || people != 1 || !rls || open {
		t.Fatalf("version=%d people=%d rls=%v open to api roles=%v", version, people, rls, open)
	}
}
