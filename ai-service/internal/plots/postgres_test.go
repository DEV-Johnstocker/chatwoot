package plots

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests: need TEST_DATABASE_URL (a scratch database with
// pgvector). They drop and recreate the plot tables.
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
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS conversation_plots, plot_events, price_proposals, plots, plot_projects, kb_schema_version"); err != nil {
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

// seed adds one project with one available plot in account acct.
func seed(t *testing.T, db *Postgres, acct int64) Plot {
	t.Helper()
	ctx := context.Background()
	pr, err := db.AddProject(ctx, acct, "Sample Hill", "Kanchanaburi")
	if err != nil {
		t.Fatal(err)
	}
	p, err := db.AddPlot(ctx, acct, Plot{ProjectID: pr.ID, Number: "116-01", Phase: "116", SizeSqWah: 100, PriceBaht: 390000, Status: StatusAvailable}, staff)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPostgres_AddPlotRecordsAddedEvent(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()

	// Act
	p := seed(t, db, acctA)
	got, err1 := db.Plot(ctx, acctA, p.ID)
	ev, err2 := db.Events(ctx, acctA, p.ID, 10)

	// Assert
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if got.Number != "116-01" || got.SizeSqWah != 100 || got.PriceBaht != 390000 || got.Status != StatusAvailable || got.Version != 1 || got.UpdatedBy != staff {
		t.Fatalf("plot %+v", got)
	}
	if len(ev) != 1 || ev[0].Kind != EventAdded || ev[0].Actor != staff {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_AddPlotRefusesAnotherBusinessProject(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	a := seed(t, db, acctA)

	// Act
	_, err := db.AddPlot(ctx, acctB, Plot{ProjectID: a.ProjectID, Number: "X", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}, staff)
	list, _ := db.Plots(ctx, acctA, a.ProjectID)

	// Assert
	if !errors.Is(err, ErrNotFound) || len(list) != 1 {
		t.Fatalf("err %v, plots in A %d", err, len(list))
	}
}

func TestPostgres_AddPlotRefusesDuplicateNumber(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	a := seed(t, db, acctA)

	// Act
	_, err := db.AddPlot(ctx, acctA, Plot{ProjectID: a.ProjectID, Number: "116-01", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}, staff)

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
	got, _ := db.Plot(ctx, acctA, p.ID)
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
	a, _ := db.Plot(ctx, acctA, theirs.ID)
	b, _ := db.Plot(ctx, acctB, mine.ID)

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
	_, errPlot := db.Plot(ctx, acctB, a.ID)
	list, errList := db.Plots(ctx, acctB, a.ProjectID)
	projects, errProj := db.Projects(ctx, acctB)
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
	selfErr := db.Confirm(ctx, acctA, pr.ID, staff)
	before, _ := db.Plot(ctx, acctA, p.ID)
	okErr := db.Confirm(ctx, acctA, pr.ID, boss)
	after, _ := db.Plot(ctx, acctA, p.ID)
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

func TestPostgres_ConfirmIsOnceAndScoped(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act
	otherErr := db.Confirm(ctx, acctB, pr.ID, boss)
	first := db.Confirm(ctx, acctA, pr.ID, boss)
	second := db.Confirm(ctx, acctA, pr.ID, boss)
	reject := db.Reject(ctx, acctA, pr.ID, boss)

	// Assert
	if !errors.Is(otherErr, ErrNotFound) || first != nil || !errors.Is(second, ErrDecided) || !errors.Is(reject, ErrDecided) {
		t.Fatalf("other %v first %v second %v reject %v", otherErr, first, second, reject)
	}
}

func TestPostgres_OneOpenProposalPerPlot(t *testing.T) {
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
	if !errors.Is(same, ErrInvalid) || !errors.Is(other, ErrNotFound) || !errors.Is(negative, ErrInvalid) || !errors.Is(nobody, ErrInvalid) || len(open) != 0 {
		t.Fatalf("same %v other %v negative %v nobody %v open %d", same, other, negative, nobody, len(open))
	}
}

func TestPostgres_RejectKeepsThePrice(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)

	// Act: the proposer may withdraw their own proposal.
	err := db.Reject(ctx, acctA, pr.ID, staff)
	got, _ := db.Plot(ctx, acctA, p.ID)
	list, _ := db.Proposals(ctx, acctA, ProposalRejected)

	// Assert
	if err != nil || got.PriceBaht != 390000 || len(list) != 1 || list[0].DecidedBy != staff {
		t.Fatalf("err %v price %d rejected %+v", err, got.PriceBaht, list)
	}
}

func TestPostgres_ConfirmOfAnOutdatedProposalIsStale(t *testing.T) {
	db := openDB(t)
	// Arrange: the price moved after the proposal was made (a direct write,
	// as a later import could do).
	ctx := context.Background()
	p := seed(t, db, acctA)
	pr, _ := db.Propose(ctx, acctA, p.ID, 420000, "", staff)
	if _, err := db.Pool.Exec(ctx, "UPDATE plots SET price_baht = 400000 WHERE id = $1", p.ID); err != nil {
		t.Fatal(err)
	}

	// Act
	err := db.Confirm(ctx, acctA, pr.ID, boss)
	got, _ := db.Plot(ctx, acctA, p.ID)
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
	if len(mine) != 1 || mine[0].PriceBaht != 420000 || mine[0].Number != "116-01" || len(theirs) != 0 {
		t.Fatalf("mine %+v theirs %+v", mine, theirs)
	}
}

func TestPostgres_ImportAddsNewPlotsAndKeepsExistingOnes(t *testing.T) {
	db := openDB(t)
	// Arrange: the project already has 116-01 at 390,000 available.
	ctx := context.Background()
	old := seed(t, db, acctA)
	list := []Plot{
		{Number: "116-01", Phase: "116", SizeSqWah: 100, PriceBaht: 1, Status: StatusSold}, // already there
		{Number: " 116-02 ", Phase: "116", SizeSqWah: 80, PriceBaht: 320000, Status: StatusAvailable},
		{Number: "116-03", Phase: "116", SizeSqWah: 90.25, PriceBaht: 350000, Status: StatusReserved},
	}

	// Act
	res, err := db.Import(ctx, acctA, old.ProjectID, list, staff)

	// Assert
	if err != nil || res.Added != 2 || res.Existing != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
	kept, _ := db.Plot(ctx, acctA, old.ID)
	if kept.PriceBaht != 390000 || kept.Status != StatusAvailable || kept.Version != 1 {
		t.Fatalf("existing plot changed: %+v", kept)
	}
	all, _ := db.Plots(ctx, acctA, old.ProjectID)
	if len(all) != 3 || all[1].Number != "116-02" || all[2].SizeSqWah != 90.25 || all[2].Status != StatusReserved || all[2].UpdatedBy != staff {
		t.Fatalf("plots %+v", all)
	}
	ev, _ := db.Events(ctx, acctA, all[1].ID, 10)
	if len(ev) != 1 || ev[0].Kind != EventAdded {
		t.Fatalf("events %+v", ev)
	}
}

func TestPostgres_ImportMatchesExistingNumbersIgnoringCase(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	pr, _ := db.AddProject(ctx, acctA, "Case Hill", "")
	if _, err := db.AddPlot(ctx, acctA, Plot{ProjectID: pr.ID, Number: "a-1", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}, staff); err != nil {
		t.Fatal(err)
	}

	// Act
	res, err := db.Import(ctx, acctA, pr.ID, []Plot{{Number: "A-1", SizeSqWah: 50, PriceBaht: 2, Status: StatusAvailable}}, staff)

	// Assert
	if err != nil || res.Added != 0 || res.Existing != 1 {
		t.Fatalf("res %+v err %v", res, err)
	}
}

func TestPostgres_ImportIntoAnotherBusinessProjectChangesNothing(t *testing.T) {
	db := openDB(t)
	// Arrange: account B's project.
	ctx := context.Background()
	theirs := seed(t, db, acctB)

	// Act
	_, err := db.Import(ctx, acctA, theirs.ProjectID, []Plot{{Number: "X-1", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}}, staff)

	// Assert
	all, _ := db.Plots(ctx, acctB, theirs.ProjectID)
	if !errors.Is(err, ErrNotFound) || len(all) != 1 {
		t.Fatalf("err %v plots %d", err, len(all))
	}
}

func TestPostgres_ImportIsAllOrNothing(t *testing.T) {
	db := openDB(t)
	// Arrange: the second plot is invalid.
	ctx := context.Background()
	pr, _ := db.AddProject(ctx, acctA, "Bad File Hill", "")
	list := []Plot{{Number: "1", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}, {Number: "2", SizeSqWah: 0, PriceBaht: 1, Status: StatusAvailable}}

	// Act
	_, err := db.Import(ctx, acctA, pr.ID, list, staff)

	// Assert
	all, _ := db.Plots(ctx, acctA, pr.ID)
	if !errors.Is(err, ErrInvalid) || len(all) != 0 {
		t.Fatalf("err %v plots %d", err, len(all))
	}
}

func TestPostgres_ImportNeedsAnActor(t *testing.T) {
	db := openDB(t)
	// Arrange
	ctx := context.Background()
	pr, _ := db.AddProject(ctx, acctA, "Nobody Hill", "")

	// Act
	_, err := db.Import(ctx, acctA, pr.ID, []Plot{{Number: "1", SizeSqWah: 50, PriceBaht: 1, Status: StatusAvailable}}, "  ")

	// Assert
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}
