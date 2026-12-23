package inventory

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests: need TEST_DATABASE_URL (a scratch database with
// pgvector). They drop and recreate the inventory tables.
func openDB(t *testing.T) *Postgres {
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
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS conversation_items, inventory_events, inventory_price_proposals, inventory_items, inventory_collections, conversation_plots, plot_events, price_proposals, plots, plot_projects, kb_schema_version"); err != nil {
		t.Fatal(err)
	}
	if err := (&knowledge.Postgres{Pool: pool}).Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return &Postgres{Pool: pool}
}

const (
	acctA = int64(1)
	acctB = int64(2)
	staff = "staff@example.com"
	boss  = "owner@example.com"
)

// seed adds one land project with one available plot in account acct.
func seed(t *testing.T, db *Postgres, acct int64) Item {
	t.Helper()
	ctx := context.Background()
	pr, err := db.AddCollection(ctx, acct, Collection{Name: "Sample Hill", Location: "Kanchanaburi", Kind: KindLand, SizeUnit: UnitSqWah})
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.AddItem(ctx, acct, Item{CollectionID: pr.ID, Code: "116-01", Group: "116", Size: 100, PriceBaht: 390000, Status: StatusAvailable}, staff)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPostgres_AddItemRecordsAddedEvent(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()

	// Act
	p := seed(t, db, acctA)
	got, err1 := db.Item(ctx, acctA, p.ID)
	ev, err2 := db.Events(ctx, acctA, p.ID, 10)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if got.Code != "116-01" || got.Size != 100 || got.PriceBaht != 390000 || got.Status != StatusAvailable || got.Version != 1 || got.UpdatedBy != staff {
		t.Fatalf("plot %+v", got)
	}
	if len(ev) != 1 || ev[0].Kind != EventAdded || ev[0].Actor != staff {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_AddItemRefusesAnotherBusinessCollection(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	a := seed(t, db, acctA)

	// Act
	_, err := db.AddItem(ctx, acctB, Item{CollectionID: a.CollectionID, Code: "X", Size: 50, PriceBaht: 1, Status: StatusAvailable}, staff)
	list, _ := db.Items(ctx, acctA, a.CollectionID)

	// Assert
	if !errors.Is(err, ErrNotFound) || len(list) != 1 {
		t.Fatalf("err %v, plots in A %d", err, len(list))
	}
}

func TestPostgres_AddItemRefusesDuplicateCode(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	a := seed(t, db, acctA)

	// Act
	_, err := db.AddItem(ctx, acctA, Item{CollectionID: a.CollectionID, Code: "116-01", Size: 50, PriceBaht: 1, Status: StatusAvailable}, staff)

	// Assert
	if !errors.Is(err, ErrDuplicate) {
		t.Fatalf("err %v", err)
	}
}

func TestPostgres_SetStatusChangesAndRecords(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)

	// Act
	n, err := db.SetStatus(ctx, acctA, []int64{p.ID}, StatusReserved, staff)
	again, err2 := db.SetStatus(ctx, acctA, []int64{p.ID}, StatusReserved, staff)
	got, _ := db.Item(ctx, acctA, p.ID)
	ev, _ := db.Events(ctx, acctA, p.ID, 10)

	// Assert
	if err != nil || err2 != nil || n != 1 || again != 0 {
		t.Fatalf("n %d again %d errs %v %v", n, again, err, err2)
	}
	if got.Status != StatusReserved || got.Version != 2 {
		t.Fatalf("plot %+v", got)
	}
	if len(ev) != 2 || ev[0].Kind != EventStatus || ev[0].Old != "available" || ev[0].New != "reserved" || ev[0].Actor != staff {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_SetStatusOnAnotherBusinessChangesNothing(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	mine := seed(t, db, acctB)
	theirs := seed(t, db, acctA)

	// Act: B sends its own plot and A's plot together.
	_, err := db.SetStatus(ctx, acctB, []int64{mine.ID, theirs.ID}, StatusSold, staff)
	a, _ := db.Item(ctx, acctA, theirs.ID)
	b, _ := db.Item(ctx, acctB, mine.ID)

	// Assert: refused as a whole; neither plot changed.
	if !errors.Is(err, ErrNotFound) || a.Status != StatusAvailable || b.Status != StatusAvailable {
		t.Fatalf("err %v, A %s, B %s", err, a.Status, b.Status)
	}
}

func TestPostgres_ReadsAreScopedToTheAccount(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	a := seed(t, db, acctA)

	// Act
	_, errPlot := db.Item(ctx, acctB, a.ID)
	list, errList := db.Items(ctx, acctB, a.CollectionID)
	projects, errProj := db.Collections(ctx, acctB)
	ev, errEv := db.Events(ctx, acctB, a.ID, 10)

	// Assert
	if !errors.Is(errPlot, ErrNotFound) || errList != nil || errProj != nil || errEv != nil {
		t.Fatal(errPlot, errList, errProj, errEv)
	}
	if len(list) != 0 || len(projects) != 0 || len(ev) != 0 {
		t.Fatalf("B sees A's data: plots %d projects %d events %d", len(list), len(projects), len(ev))
	}
}

func TestPostgres_PriceChangeNeedsASecondPerson(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, err := db.Propose(ctx, acctA, p.ID, 420000, "new phase prices", staff)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	_, selfErr := db.Confirm(ctx, acctA, pr.ID, staff, false)
	before, _ := db.Item(ctx, acctA, p.ID)
	_, okErr := db.Confirm(ctx, acctA, pr.ID, boss, false)
	after, _ := db.Item(ctx, acctA, p.ID)
	list, _ := db.Proposals(ctx, acctA, ProposalConfirmed)
	ev, _ := db.Events(ctx, acctA, p.ID, 10)

	// Assert
	if !errors.Is(selfErr, ErrOwnProposal) || before.PriceBaht != 390000 {
		t.Fatalf("self-confirm: err %v, price %d", selfErr, before.PriceBaht)
	}
	if okErr != nil || after.PriceBaht != 420000 || after.UpdatedBy != boss {
		t.Fatalf("confirm: err %v, plot %+v", okErr, after)
	}
	if len(list) != 1 || list[0].OldPrice != 390000 || list[0].NewPrice != 420000 || list[0].ProposedBy != staff || list[0].DecidedBy != boss {
		t.Fatalf("proposals %+v", list)
	}
	if ev[0].Kind != EventPrice || ev[0].Old != "390000" || ev[0].New != "420000" || ev[0].Actor != boss {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_BigPriceChangeNeedsTheTick(t *testing.T) {
	// The item costs 390,000: 30% of it is exactly 117,000.
	cases := map[string]struct {
		price int64
		big   bool
	}{
		"29% down":         {276900, false},
		"just under, down": {273001, false},
		"30% down":         {273000, true},
		"a zero lost":      {39000, true},
		"to nothing":       {0, true},
		"29% up":           {503100, false},
		"just under, up":   {506999, false},
		"30% up":           {507000, true},
		"a zero too many":  {3900000, true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			db := openDB(t)
			// Arrange
			ctx := context.Background()
			p := seed(t, db, acctA)
			pr, err := db.Propose(ctx, acctA, p.ID, c.price, "", staff)
			if err != nil {
				t.Fatal(err)
			}

			// Act
			_, plainErr := db.Confirm(ctx, acctA, pr.ID, boss, false)
			after, _ := db.Item(ctx, acctA, p.ID)
			pending, _ := db.Proposals(ctx, acctA, ProposalPending)
			ev, _ := db.Events(ctx, acctA, p.ID, 10)

			// Assert
			if !c.big {
				if plainErr != nil || after.PriceBaht != c.price || len(pending) != 0 {
					t.Fatalf("err %v, price %d, waiting %d", plainErr, after.PriceBaht, len(pending))
				}
				return
			}
			if !errors.Is(plainErr, ErrCheckPrice) {
				t.Fatalf("err %v, want ErrCheckPrice", plainErr)
			}
			if after.PriceBaht != p.PriceBaht || after.Version != p.Version || after.UpdatedBy != p.UpdatedBy || len(ev) != 1 ||
				len(pending) != 1 || pending[0].ID != pr.ID || pending[0].DecidedBy != "" {
				t.Fatalf("refused, but something changed: item %+v, waiting %+v, events %+v", after, pending, ev)
			}
			done, tickErr := db.Confirm(ctx, acctA, pr.ID, boss, true)
			after, _ = db.Item(ctx, acctA, p.ID)
			if tickErr != nil || after.PriceBaht != c.price || done.ItemID != p.ID {
				t.Fatalf("with the tick: err %v, price %d, proposal %+v", tickErr, after.PriceBaht, done)
			}
		})
	}
}

func TestPostgres_TheTickOpensNothingElse(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, err := db.Propose(ctx, acctA, p.ID, 39000, "", staff)
	if err != nil {
		t.Fatal(err)
	}

	// Act: the proposer, the shared password and another business, all ticked.
	_, own := db.Confirm(ctx, acctA, pr.ID, " Staff@Example.com", true)
	_, shared := db.Confirm(ctx, acctA, pr.ID, SharedActor, true)
	_, other := db.Confirm(ctx, acctB, pr.ID, boss, true)
	after, _ := db.Item(ctx, acctA, p.ID)
	pending, _ := db.Proposals(ctx, acctA, ProposalPending)
	ev, _ := db.Events(ctx, acctA, p.ID, 10)

	// Assert
	if !errors.Is(own, ErrOwnProposal) || !errors.Is(shared, ErrNoPerson) || !errors.Is(other, ErrNotFound) {
		t.Fatalf("own %v, shared %v, other %v", own, shared, other)
	}
	if after.PriceBaht != 390000 || len(pending) != 1 || len(ev) != 1 {
		t.Fatalf("something changed: price %d, waiting %d, events %d", after.PriceBaht, len(pending), len(ev))
	}
}

func TestPostgres_RejectionsAreRecentNewestAndNotWithdrawn(t *testing.T) {
	db := openDB(t)
	// Arrange: each item's proposals in order; "since" is 14 days ago.
	ctx := context.Background()
	first := seed(t, db, acctA)
	theirs := seed(t, db, acctB)
	item := func(code string) int64 {
		it, err := db.AddItem(ctx, acctA, Item{CollectionID: first.CollectionID, Code: code, Size: 50, PriceBaht: 390000, Status: StatusAvailable}, staff)
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	propose := func(acct, id, price int64) int64 {
		pr, err := db.Propose(ctx, acct, id, price, "", staff)
		if err != nil {
			t.Fatal(err)
		}
		return pr.ID
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	rejected, withdrawn, again, confirmed, old := first.ID, item("withdrawn"), item("again"), item("confirmed"), item("old")
	must(db.Reject(ctx, acctA, propose(acctA, rejected, 400000), boss))
	must(db.Reject(ctx, acctA, propose(acctA, rejected, 410000), boss))
	must(db.Withdraw(ctx, acctA, propose(acctA, withdrawn, 400000), " STAFF@example.com"))
	must(db.Reject(ctx, acctA, propose(acctA, again, 400000), boss))
	propose(acctA, again, 420000)
	must(db.Reject(ctx, acctA, propose(acctA, confirmed, 400000), boss))
	_, err := db.Confirm(ctx, acctA, propose(acctA, confirmed, 420000), boss, false)
	must(err)
	oldID := propose(acctA, old, 400000)
	must(db.Reject(ctx, acctA, oldID, boss))
	_, err = db.Pool.Exec(ctx, `UPDATE inventory_price_proposals SET decided_at = now() - interval '15 days' WHERE id = $1`, oldID)
	must(err)
	must(db.Reject(ctx, acctB, propose(acctB, theirs.ID, 400000), boss))

	// Act
	got, err := db.Rejections(ctx, acctA, time.Now().Add(-14*24*time.Hour))

	// Assert
	if err != nil || len(got) != 1 || got[0].ItemID != rejected || got[0].NewPrice != 410000 || got[0].DecidedBy != boss || got[0].DecidedAt.IsZero() {
		t.Fatalf("err %v, rejections %+v", err, got)
	}
}

func TestPriceMove(t *testing.T) {
	cases := []struct {
		old, new, percent int64
		up, big           bool
	}{
		{100, 71, 29, false, false}, {100, 70, 30, false, true}, {100, 129, 29, true, false}, {100, 130, 30, true, true},
		{1000, 701, 29, false, false}, {2900000, 290000, 90, false, true}, {3000000, 2090000, 30, false, true},
		{290000, 2900000, 900, true, true}, {100, 100, 0, false, false}, {0, 0, 0, false, false}, {0, 5, 0, true, true},
		{1, 1e12, 99999999999900, true, true},
	}
	for _, c := range cases {
		// Act
		percent, up, big := PriceMove(c.old, c.new)

		// Assert
		if percent != c.percent || up != c.up || big != c.big {
			t.Errorf("%d to %d: %d%% up %v big %v, want %d%% %v %v", c.old, c.new, percent, up, big, c.percent, c.up, c.big)
		}
	}
}

func TestPostgres_ConfirmIsOnceAndScoped(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act
	_, otherErr := db.Confirm(ctx, acctB, pr.ID, boss, false)
	_, first := db.Confirm(ctx, acctA, pr.ID, boss, false)
	_, second := db.Confirm(ctx, acctA, pr.ID, boss, false)
	reject := db.Reject(ctx, acctA, pr.ID, boss)

	// Assert
	if !errors.Is(otherErr, ErrNotFound) || first != nil || !errors.Is(second, ErrDecided) || !errors.Is(reject, ErrDecided) {
		t.Fatalf("other %v first %v second %v reject %v", otherErr, first, second, reject)
	}
}

func TestPostgres_OneOpenProposalPerItem(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	_, _ = db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act
	_, err := db.Propose(ctx, acctA, p.ID, 430000, "", boss)

	// Assert
	if !errors.Is(err, ErrOpenProposal) {
		t.Fatalf("err %v", err)
	}
}

func TestPostgres_ProposeRefusesSamePriceAndOtherBusiness(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)

	// Act
	_, same := db.Propose(ctx, acctA, p.ID, 390000, "", staff)
	_, other := db.Propose(ctx, acctB, p.ID, 1, "", staff)
	_, negative := db.Propose(ctx, acctA, p.ID, -5, "", staff)
	_, nobody := db.Propose(ctx, acctA, p.ID, 1, "", " ")
	open, _ := db.Proposals(ctx, acctA, ProposalPending)

	// Assert
	if !errors.Is(same, ErrSamePrice) || !errors.Is(same, ErrInvalid) || !errors.Is(other, ErrNotFound) || !errors.Is(negative, ErrInvalid) || !errors.Is(nobody, ErrInvalid) || len(open) != 0 {
		t.Fatalf("same %v other %v negative %v nobody %v open %d", same, other, negative, nobody, len(open))
	}
}

func TestPostgres_RejectKeepsThePrice(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act
	err := db.Reject(ctx, acctA, pr.ID, boss)
	got, _ := db.Item(ctx, acctA, p.ID)
	list, _ := db.Proposals(ctx, acctA, ProposalRejected)

	// Assert
	if err != nil || got.PriceBaht != 390000 || len(list) != 1 || list[0].DecidedBy != boss {
		t.Fatalf("err %v price %d rejected %+v", err, got.PriceBaht, list)
	}
}

func TestPostgres_WithdrawByTheProposer(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act: the same person, their email written another way.
	err := db.Withdraw(ctx, acctA, pr.ID, " Staff@Example.com ")
	got, _ := db.Item(ctx, acctA, p.ID)
	list, _ := db.Proposals(ctx, acctA, ProposalRejected)
	_, again := db.Propose(ctx, acctA, p.ID, 430000, "", staff)

	// Assert
	if err != nil || got.PriceBaht != 390000 || len(list) != 1 || !samePerson(list[0].DecidedBy, staff) {
		t.Fatalf("err %v price %d rejected %+v", err, got.PriceBaht, list)
	}
	if again != nil {
		t.Fatalf("a new proposal after it: %v", again)
	}
}

func TestPostgres_WithdrawRefusedChangesNothing(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act
	refused := map[string][2]error{
		"another person":   {db.Withdraw(ctx, acctA, pr.ID, "other@example.com"), ErrNotYours},
		"an owner":         {db.Withdraw(ctx, acctA, pr.ID, boss), ErrNotYours},
		"another business": {db.Withdraw(ctx, acctB, pr.ID, staff), ErrNotFound},
		"no such proposal": {db.Withdraw(ctx, acctA, pr.ID+999, staff), ErrNotFound},
		"shared password":  {db.Withdraw(ctx, acctA, pr.ID, SharedActor), ErrNoPerson},
		"nobody":           {db.Withdraw(ctx, acctA, pr.ID, " "), ErrInvalid},
	}
	open, _ := db.Proposals(ctx, acctA, ProposalPending)
	_, confirmed := db.Confirm(ctx, acctA, pr.ID, boss, false)
	late := db.Withdraw(ctx, acctA, pr.ID, staff)
	got, _ := db.Item(ctx, acctA, p.ID)
	list, _ := db.Proposals(ctx, acctA, ProposalConfirmed)

	// Assert
	for name, e := range refused {
		if !errors.Is(e[0], e[1]) {
			t.Errorf("%s: %v, want %v", name, e[0], e[1])
		}
	}
	if len(open) != 1 || open[0].DecidedBy != "" {
		t.Fatalf("pending after the refusals: %+v", open)
	}
	if confirmed != nil || !errors.Is(late, ErrDecided) || got.PriceBaht != 420000 || len(list) != 1 || list[0].DecidedBy != boss {
		t.Fatalf("confirmed %v, late %v, price %d, %+v", confirmed, late, got.PriceBaht, list)
	}
}

func TestPostgres_ConfirmOfAnOutdatedProposalIsStale(t *testing.T) {
	db := openDB(t)
	// Arrange: the price moved after the proposal was made (a direct write,
	// as a later import could do).
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)
	if _, err := db.Pool.Exec(ctx, "UPDATE inventory_items SET price_baht = 400000 WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	_, err := db.Confirm(ctx, acctA, pr.ID, boss, false)
	got, _ := db.Item(ctx, acctA, p.ID)
	stale, _ := db.Proposals(ctx, acctA, ProposalStale)

	// Assert
	if !errors.Is(err, ErrStale) || got.PriceBaht != 400000 || len(stale) != 1 {
		t.Fatalf("err %v price %d stale %d", err, got.PriceBaht, len(stale))
	}
}

func TestPostgres_QuotesAreKeptPerConversation(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)

	// Act
	err1 := db.RecordQuote(ctx, acctA, 77, p.ID, 390000, "bot")
	err2 := db.RecordQuote(ctx, acctA, 77, p.ID, 420000, "bot") // quoted again later: newest wins
	errB := db.RecordQuote(ctx, acctB, 77, p.ID, 1, "bot")
	mine, _ := db.Quotes(ctx, acctA, 77)
	theirs, _ := db.Quotes(ctx, acctB, 77)

	// Assert
	if err1 != nil || err2 != nil || !errors.Is(errB, ErrNotFound) {
		t.Fatal(err1, err2, errB)
	}
	if len(mine) != 1 || mine[0].PriceBaht != 420000 || mine[0].Code != "116-01" || len(theirs) != 0 {
		t.Fatalf("mine %+v theirs %+v", mine, theirs)
	}
	if q := mine[0]; q.Size != p.Size || q.Status != p.Status || q.Collection.ID != p.CollectionID || q.Collection.Kind != KindLand || q.Collection.SizeUnit == "" {
		t.Fatalf("the item as it is now: %+v", q)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE inventory_items SET size = NULL WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := db.Quotes(ctx, acctA, 77); err != nil || len(got) != 1 || got[0].Size != 0 {
		t.Fatalf("an item without a size: %+v %v", got, err)
	}
}

func TestPostgres_ImportAddsNewItemsAndKeepsExistingOnes(t *testing.T) {
	db := openDB(t)
	// Arrange: the project already has 116-01 at 390,000 available.
	ctx := context.Background()
	old := seed(t, db, acctA)
	list := []Item{
		{Code: "116-01", Group: "116", Size: 100, PriceBaht: 1, Status: StatusSold}, // already there
		{Code: " 116-02 ", Group: "116", Size: 80, PriceBaht: 320000, Status: StatusAvailable},
		{Code: "116-03", Group: "116", Size: 90.25, PriceBaht: 350000, Status: StatusReserved},
	}

	// Act
	res, err := db.Import(ctx, acctA, old.CollectionID, list, staff)

	// Assert
	if err != nil || res.Added != 2 || res.Existing != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
	kept, _ := db.Item(ctx, acctA, old.ID)
	if kept.PriceBaht != 390000 || kept.Status != StatusAvailable || kept.Version != 1 {
		t.Fatalf("existing plot changed: %+v", kept)
	}
	all, _ := db.Items(ctx, acctA, old.CollectionID)
	if len(all) != 3 || all[1].Code != "116-02" || all[2].Size != 90.25 || all[2].Status != StatusReserved || all[2].UpdatedBy != staff {
		t.Fatalf("plots %+v", all)
	}
	ev, _ := db.Events(ctx, acctA, all[1].ID, 10)
	if len(ev) != 1 || ev[0].Kind != EventAdded {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_ImportMatchesExistingCodesIgnoringCase(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	pr, _ := db.AddCollection(ctx, acctA, Collection{Name: "Case Hill", Location: "", Kind: KindLand, SizeUnit: UnitSqWah})
	if _, err := db.AddItem(ctx, acctA, Item{CollectionID: pr.ID, Code: "a-1", Size: 50, PriceBaht: 1, Status: StatusAvailable}, staff); err != nil {
		t.Fatal(err)
	}

	// Act
	res, err := db.Import(ctx, acctA, pr.ID, []Item{{Code: "A-1", Size: 50, PriceBaht: 2, Status: StatusAvailable}}, staff)

	// Assert
	if err != nil || res.Added != 0 || res.Existing != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPostgres_ImportIntoAnotherBusinessCollectionChangesNothing(t *testing.T) {
	db := openDB(t)
	// Arrange: account B's project.
	ctx := context.Background()
	theirs := seed(t, db, acctB)

	// Act
	_, err := db.Import(ctx, acctA, theirs.CollectionID, []Item{{Code: "X-1", Size: 50, PriceBaht: 1, Status: StatusAvailable}}, staff)

	// Assert
	all, _ := db.Items(ctx, acctB, theirs.CollectionID)
	if !errors.Is(err, ErrNotFound) || len(all) != 1 {
		t.Fatalf("err %v plots %d", err, len(all))
	}
}

func TestPostgres_ImportIsAllOrNothing(t *testing.T) {
	db := openDB(t)
	// Arrange: the second plot is invalid.
	ctx := context.Background()
	pr, _ := db.AddCollection(ctx, acctA, Collection{Name: "Bad File Hill", Location: "", Kind: KindLand, SizeUnit: UnitSqWah})
	list := []Item{{Code: "1", Size: 50, PriceBaht: 1, Status: StatusAvailable}, {Code: "2", Size: 0, PriceBaht: 1, Status: StatusAvailable}}

	// Act
	_, err := db.Import(ctx, acctA, pr.ID, list, staff)

	// Assert
	all, _ := db.Items(ctx, acctA, pr.ID)
	if !errors.Is(err, ErrInvalid) || len(all) != 0 {
		t.Fatalf("err %v plots %d", err, len(all))
	}
}

func TestPostgres_ImportNeedsAnActor(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	pr, _ := db.AddCollection(ctx, acctA, Collection{Name: "Nobody Hill", Location: "", Kind: KindLand, SizeUnit: UnitSqWah})

	// Act
	_, err := db.Import(ctx, acctA, pr.ID, []Item{{Code: "1", Size: 50, PriceBaht: 1, Status: StatusAvailable}}, "  ")

	// Assert
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}

func TestPostgres_CollectionKeepsKindLabelsAndUnit(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	in := Collection{Name: " Bangna branch ", Kind: KindCar, ItemLabel: "Car", GroupLabel: "Model", SizeUnit: UnitKm}

	// Act
	c, err := db.AddCollection(ctx, acctA, in)
	list, listErr := db.Collections(ctx, acctA)

	// Assert
	if err != nil || listErr != nil {
		t.Fatal(err, listErr)
	}
	want := Collection{ID: c.ID, AccountID: acctA, Name: "Bangna branch", Kind: KindCar, ItemLabel: "Car", GroupLabel: "Model", SizeUnit: UnitKm}
	if len(list) != 1 || list[0] != want {
		t.Fatalf("got %+v, want %+v", list, want)
	}
}

func TestPostgres_UpdateCollectionUnitOnlyWhileEmpty(t *testing.T) {
	db := openDB(t)
	// Arrange: an empty collection and one with a plot.
	ctx := context.Background()
	empty, err := db.AddCollection(ctx, acctA, Collection{Name: "Empty", Kind: KindLand, SizeUnit: UnitSqWah})
	if err != nil {
		t.Fatal(err)
	}
	full := seed(t, db, acctA)

	// Act
	empty.SizeUnit, empty.ItemLabel = UnitSqm, "Lot"
	_, emptyErr := db.UpdateCollection(ctx, acctA, empty)
	_, unitErr := db.UpdateCollection(ctx, acctA, Collection{ID: full.CollectionID, Name: "Sample Hill", Kind: KindLand, SizeUnit: UnitSqm})
	_, labelErr := db.UpdateCollection(ctx, acctA, Collection{ID: full.CollectionID, Name: "Sample Hill 2", Kind: KindHouse, GroupLabel: "Street", SizeUnit: UnitSqWah})
	_, otherErr := db.UpdateCollection(ctx, acctB, Collection{ID: full.CollectionID, Name: "Taken", Kind: KindLand, SizeUnit: UnitSqWah})
	list, _ := db.Collections(ctx, acctA)

	// Assert
	if emptyErr != nil || !errors.Is(unitErr, ErrInvalid) || labelErr != nil || !errors.Is(otherErr, ErrNotFound) {
		t.Fatalf("empty %v unit %v label %v other business %v", emptyErr, unitErr, labelErr, otherErr)
	}
	byID := map[int64]Collection{}
	for _, c := range list {
		byID[c.ID] = c
	}
	if c := byID[empty.ID]; c.SizeUnit != UnitSqm || c.ItemLabel != "Lot" {
		t.Fatalf("empty collection %+v", c)
	}
	if c := byID[full.CollectionID]; c.Name != "Sample Hill 2" || c.Kind != KindHouse || c.GroupLabel != "Street" || c.SizeUnit != UnitSqWah {
		t.Fatalf("collection with items %+v", c)
	}
}

func TestPostgres_ItemWithoutSizeKeepsDetails(t *testing.T) {
	db := openDB(t)
	// Arrange: a collection without sizes.
	ctx := context.Background()
	c, err := db.AddCollection(ctx, acctA, Collection{Name: "Machines", Kind: KindOther})
	if err != nil {
		t.Fatal(err)
	}
	details := []Detail{{"Brand", "Kubota"}, {"ปี", "2020"}}

	// Act
	it, addErr := db.AddItem(ctx, acctA, Item{CollectionID: c.ID, Code: "M-1", PriceBaht: 250000, Status: StatusAvailable, Details: details}, staff)
	_, sizedErr := db.AddItem(ctx, acctA, Item{CollectionID: c.ID, Code: "M-2", Size: 10, PriceBaht: 1, Status: StatusAvailable}, staff)
	var size *float64
	scanErr := db.Pool.QueryRow(ctx, `SELECT size::float8 FROM inventory_items WHERE id = $1`, it.ID).Scan(&size)

	// Assert
	if addErr != nil || scanErr != nil {
		t.Fatal(addErr, scanErr)
	}
	if it.Size != 0 || size != nil || len(it.Details) != 2 || it.Details[0] != details[0] || it.Details[1] != details[1] {
		t.Fatalf("item %+v stored size %v", it, size)
	}
	if !errors.Is(sizedErr, ErrInvalid) {
		t.Fatalf("a size in a collection without a unit: err %v", sizedErr)
	}
}

func TestPostgres_AddItemRefusesSameCodeIgnoringCase(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)

	// Act
	_, err := db.AddItem(ctx, acctA, Item{CollectionID: p.CollectionID, Code: "116-01 ", Size: 50, PriceBaht: 1, Status: StatusAvailable}, staff)
	_, lowerErr := db.Pool.Exec(ctx, `INSERT INTO inventory_items (account_id, collection_id, code, size, price_baht) VALUES ($1, $2, 'a-9', 1, 1), ($1, $2, 'A-9', 1, 1)`, acctA, p.CollectionID)

	// Assert
	if !errors.Is(err, ErrDuplicate) || lowerErr == nil {
		t.Fatalf("same code: err %v; same code other case in the database: err %v (want refused)", err, lowerErr)
	}
}

func TestPostgres_SharedPasswordCannotProposeOrConfirm(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, err := db.Propose(ctx, acctA, p.ID, 420000, "", staff)
	if err != nil {
		t.Fatal(err)
	}

	// Act
	_, proposeErr := db.Propose(ctx, acctA, p.ID, 1, "", " Admin Password ")
	_, confirmErr := db.Confirm(ctx, acctA, pr.ID, SharedActor, false)
	after, _ := db.Item(ctx, acctA, p.ID)
	open, _ := db.Proposals(ctx, acctA, ProposalPending)

	// Assert
	if !errors.Is(proposeErr, ErrNoPerson) || !errors.Is(confirmErr, ErrNoPerson) {
		t.Fatalf("propose %v, confirm %v", proposeErr, confirmErr)
	}
	if after.PriceBaht != 390000 || len(open) != 1 || open[0].ID != pr.ID {
		t.Fatalf("changed: price %d open %+v", after.PriceBaht, open)
	}
}

func TestPostgres_UpdateCollectionOfAnotherBusinessChangesNothing(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	before, _ := db.Collections(ctx, acctA)

	// Act
	_, err := db.UpdateCollection(ctx, acctB, Collection{ID: p.CollectionID, Name: "Taken", Kind: KindCar, SizeUnit: UnitSqWah})
	after, _ := db.Collections(ctx, acctA)

	// Assert
	if !errors.Is(err, ErrNotFound) || len(after) != 1 || after[0] != before[0] {
		t.Fatalf("err %v before %+v after %+v", err, before, after)
	}
}

func TestPostgres_SharedPasswordImportsOnlyForANewBusiness(t *testing.T) {
	db := openDB(t)
	// Arrange: acctA has an item and a second, empty collection; acctB has nothing.
	ctx := context.Background()
	p := seed(t, db, acctA)
	empty, err := db.AddCollection(ctx, acctA, Collection{Name: "Empty phase", Kind: KindLand, SizeUnit: UnitSqWah})
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := db.AddCollection(ctx, acctB, Collection{Name: "First project", Kind: KindLand, SizeUnit: UnitSqWah})
	if err != nil {
		t.Fatal(err)
	}
	row := []Item{{Code: "116-01b", Size: 50, PriceBaht: 1, Status: StatusAvailable}}

	// Act
	_, sameErr := db.Import(ctx, acctA, p.CollectionID, row, SharedActor)
	_, emptyErr := db.Import(ctx, acctA, empty.ID, row, SharedActor)
	left, _ := db.Items(ctx, acctA, empty.ID)
	first, firstErr := db.Import(ctx, acctB, fresh.ID, row, SharedActor)
	named, namedErr := db.Import(ctx, acctA, empty.ID, row, staff)

	// Assert
	if !errors.Is(sameErr, ErrNoPerson) || !errors.Is(emptyErr, ErrNoPerson) || len(left) != 0 {
		t.Fatalf("shared once the business has items: %v / %v, left %d", sameErr, emptyErr, len(left))
	}
	if firstErr != nil || first.Added != 1 || namedErr != nil || named.Added != 1 {
		t.Fatalf("first %+v %v, named %+v %v", first, firstErr, named, namedErr)
	}
}

func TestPostgres_CatalogIsScopedToTheBusiness(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	mine := seed(t, db, acctA)
	seed(t, db, acctB)

	// Act
	got, err := db.Catalog(ctx, acctA)
	none, noneErr := db.Catalog(ctx, 999)

	// Assert
	if err != nil || len(got.Collections) != 1 || len(got.Items) != 1 || got.Items[0].ID != mine.ID {
		t.Fatalf("catalog %+v err %v", got, err)
	}
	if noneErr != nil || len(none.Collections) != 0 || len(none.Items) != 0 {
		t.Fatalf("empty business: %+v %v", none, noneErr)
	}
}
