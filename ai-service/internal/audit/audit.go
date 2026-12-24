// Package audit records changes made on the admin pages and lists recent
// changes from both the admin pages and AI tools (kb_audit).
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Event is one change.
type Event struct {
	AccountID int64 // 0 for service-wide settings
	Actor     string
	Action    string
	Summary   string
	Before    any // the old version, when something was changed or deleted
	At        time.Time
	// Global marks a service-wide change (AccountID 0) listed by Recent
	// next to the account's own; it is set only on events Recent returns.
	Global bool
}

// Store records and lists events.
type Store interface {
	Record(ctx context.Context, e Event) error
	// Recent lists the account's latest changes from the admin pages and
	// from AI tools, newest first.
	Recent(ctx context.Context, accountID int64, limit int) ([]Event, error)
}

// Postgres implements Store (schema v8 admin_events, v5 kb_audit).
type Postgres struct {
	Pool *pgxpool.Pool
	// RetentionDays: entries older than this are deleted from both logs
	// (they can hold old document text); 0 keeps everything.
	RetentionDays int

	mu     sync.Mutex
	pruned time.Time
}

// prune deletes old entries at most once an hour.
func (p *Postgres) prune(ctx context.Context) {
	if p.RetentionDays <= 0 {
		return
	}
	p.mu.Lock()
	due := time.Since(p.pruned) > time.Hour
	if due {
		p.pruned = time.Now()
	}
	p.mu.Unlock()
	if !due {
		return
	}
	for _, table := range []string{"admin_events", "kb_audit"} {
		_, _ = p.Pool.Exec(ctx, `DELETE FROM `+table+` WHERE at < now() - make_interval(days => $1)`, p.RetentionDays)
	}
}

// Record implements Store.
func (p *Postgres) Record(ctx context.Context, e Event) error {
	var before []byte
	if e.Before != nil {
		var err error
		if before, err = json.Marshal(e.Before); err != nil {
			return err
		}
	}
	var acct any
	if e.AccountID > 0 {
		acct = e.AccountID
	}
	p.prune(ctx)
	_, err := p.Pool.Exec(ctx, `INSERT INTO admin_events (account_id, actor, action, summary, before) VALUES ($1, $2, $3, $4, $5)`,
		acct, e.Actor, e.Action, e.Summary, before)
	return err
}

// notChats leaves out what people do with single chats in the Inbox ("chat reply
// sent"): it is kept to be looked up, and there are far more of those than of
// changes to the bot, which the lists are for.
const notChats = `action NOT LIKE 'chat %'`

// Recent implements Store.
func (p *Postgres) Recent(ctx context.Context, accountID int64, limit int) ([]Event, error) {
	// Each branch reads its index in order and stops at the limit.
	rows, err := p.Pool.Query(ctx, `
		SELECT at, src, actor, action, summary FROM (
			(SELECT at, id, 1 AS src, actor, action, summary FROM admin_events WHERE account_id = $1 AND `+notChats+` ORDER BY at DESC, id DESC LIMIT $2)
			UNION ALL
			(SELECT at, id, 2, actor, action, summary FROM admin_events WHERE account_id IS NULL ORDER BY at DESC, id DESC LIMIT $2)
			UNION ALL
			(SELECT at, id, 3,
			        CASE WHEN actor LIKE 'mcp:%' THEN substr(actor, 5) || ' (AI tool)' ELSE actor END,
			        CASE action WHEN 'create' THEN 'knowledge added' WHEN 'update' THEN 'knowledge edited' ELSE 'knowledge deleted' END,
			        COALESCE(before->>'title', source_key, 'document ' || document_id::text, '')
			   FROM kb_audit WHERE account_id = $1 ORDER BY at DESC, id DESC LIMIT $2)
		) e ORDER BY at DESC, src, id DESC LIMIT $2`, accountID, max(limit, 1))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		e := Event{AccountID: accountID}
		var src int
		err := r.Scan(&e.At, &src, &e.Actor, &e.Action, &e.Summary)
		e.Global = src == 2
		return e, err
	})
}

// Where a history entry is kept.
const (
	SourceAdmin = "admin" // admin_events: the admin pages and approvals
	SourceAI    = "ai"    // kb_audit: AI tools (MCP) editing knowledge
)

// ErrNotFound means the account has no such history entry.
var ErrNotFound = errors.New("change not found in the history")

// Entry is one change with the copy kept from before it, for the History
// page (QA F-C-03). AI-tool entries use the same action names as Recent.
type Entry struct {
	Source     string // SourceAdmin or SourceAI
	ID         int64
	Actor      string
	Action     string
	Summary    string
	DocumentID int64  // AI-tool entries: the document changed
	SourceKey  string // AI-tool entries: its key
	Before     json.RawMessage
	At         time.Time
}

// The columns of each log as one Entry shape.
const (
	adminCols = `'admin' AS src, id, actor, action, summary, 0::bigint AS document_id, '' AS source_key, before, at`
	aiCols    = `'ai', id,
		CASE WHEN actor LIKE 'mcp:%' THEN substr(actor, 5) || ' (AI tool)' ELSE actor END,
		CASE action WHEN 'create' THEN 'knowledge added' WHEN 'update' THEN 'knowledge edited' ELSE 'knowledge deleted' END,
		COALESCE(before->>'title', source_key, 'document ' || document_id::text, ''),
		COALESCE(document_id, 0), COALESCE(source_key, ''), before, at`
)

func scanEntry(r pgx.CollectableRow) (Entry, error) {
	var e Entry
	var before []byte
	err := r.Scan(&e.Source, &e.ID, &e.Actor, &e.Action, &e.Summary, &e.DocumentID, &e.SourceKey, &before, &e.At)
	e.Before = before
	return e, err
}

// History lists the account's changes from both logs, newest first, with
// the copies kept before each (service-wide settings are left out).
func (p *Postgres) History(ctx context.Context, accountID int64, limit int) ([]Entry, error) {
	rows, err := p.Pool.Query(ctx, `SELECT src, id, actor, action, summary, document_id, source_key, before, at FROM (
		(SELECT `+adminCols+` FROM admin_events WHERE account_id = $1 AND `+notChats+` ORDER BY at DESC, id DESC LIMIT $2)
		UNION ALL
		(SELECT `+aiCols+` FROM kb_audit WHERE account_id = $1 ORDER BY at DESC, id DESC LIMIT $2)
	) e ORDER BY at DESC, src, id DESC LIMIT $2`, accountID, max(limit, 1))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanEntry)
}

// Entry returns one of the account's history entries; ErrNotFound when the
// account has none with that source and ID.
func (p *Postgres) Entry(ctx context.Context, accountID int64, source string, id int64) (Entry, error) {
	var q string
	switch source {
	case SourceAdmin:
		q = `SELECT ` + adminCols + ` FROM admin_events WHERE account_id = $1 AND id = $2`
	case SourceAI:
		q = `SELECT ` + aiCols + ` FROM kb_audit WHERE account_id = $1 AND id = $2`
	default:
		return Entry{}, ErrNotFound
	}
	rows, err := p.Pool.Query(ctx, q, accountID, id)
	if err != nil {
		return Entry{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEntry)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	return e, err
}
