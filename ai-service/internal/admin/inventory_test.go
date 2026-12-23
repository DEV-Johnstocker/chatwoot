package admin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
)

// fakeInventory keeps items in memory with the store's account, two-person
// and size-unit rules, and records every write.
type fakeInventory struct {
	collections []inventory.Collection
	items       []inventory.Item
	proposals   []inventory.Proposal
	writes      []string
	imported    []inventory.Item
	actors      []string
	calls       int       // every call, reads included
	since       time.Time // what Rejections was asked for
}

func (f *fakeInventory) Collections(_ context.Context, acct int64) ([]inventory.Collection, error) {
	f.calls++
	var out []inventory.Collection
	for _, c := range f.collections {
		if c.AccountID == acct {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeInventory) AddCollection(_ context.Context, acct int64, c inventory.Collection) (inventory.Collection, error) {
	f.calls++
	if strings.TrimSpace(c.Name) == "" {
		return inventory.Collection{}, inventory.ErrInvalid
	}
	if _, err := inventory.ParseKind(string(c.Kind)); err != nil {
		return inventory.Collection{}, err
	}
	c.ID, c.AccountID = int64(len(f.collections)+1), acct
	f.collections = append(f.collections, c)
	f.writes = append(f.writes, "collection")
	return c, nil
}

func (f *fakeInventory) UpdateCollection(_ context.Context, acct int64, c inventory.Collection) (inventory.Collection, error) {
	f.calls++
	for i, old := range f.collections {
		if old.AccountID != acct || old.ID != c.ID {
			continue
		}
		items, _ := f.Items(context.Background(), acct, c.ID)
		if old.SizeUnit != c.SizeUnit && len(items) > 0 {
			return inventory.Collection{}, inventory.ErrUnitLocked
		}
		c.AccountID = acct
		f.collections[i] = c
		f.writes = append(f.writes, "settings")
		return c, nil
	}
	return inventory.Collection{}, inventory.ErrNotFound
}

func (f *fakeInventory) Items(_ context.Context, acct, collection int64) ([]inventory.Item, error) {
	f.calls++
	var out []inventory.Item
	for _, it := range f.items {
		if it.AccountID == acct && it.CollectionID == collection {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeInventory) find(acct, id int64) int {
	for i, p := range f.items {
		if p.AccountID == acct && p.ID == id {
			return i
		}
	}
	return -1
}

func (f *fakeInventory) SetStatus(_ context.Context, acct int64, ids []int64, st inventory.Status, actor string) (int, error) {
	f.calls++
	for _, id := range ids {
		if f.find(acct, id) < 0 {
			return 0, inventory.ErrNotFound
		}
	}
	for _, id := range ids {
		i := f.find(acct, id)
		f.items[i].Status, f.items[i].UpdatedBy = st, actor
	}
	f.writes, f.actors = append(f.writes, "status"), append(f.actors, actor)
	return len(ids), nil
}

func (f *fakeInventory) Propose(_ context.Context, acct, plotID, price int64, note, actor string) (inventory.Proposal, error) {
	f.calls++
	i := f.find(acct, plotID)
	if i < 0 {
		return inventory.Proposal{}, inventory.ErrNotFound
	}
	if f.items[i].PriceBaht == price {
		return inventory.Proposal{}, inventory.ErrSamePrice
	}
	pr := inventory.Proposal{ID: int64(len(f.proposals) + 1), AccountID: acct, ItemID: plotID, ItemCode: f.items[i].Code,
		OldPrice: f.items[i].PriceBaht, NewPrice: price, Note: note, ProposedBy: actor, Status: inventory.ProposalPending, ProposedAt: time.Now()}
	f.proposals = append(f.proposals, pr)
	f.writes, f.actors = append(f.writes, "propose"), append(f.actors, actor)
	return pr, nil
}

func (f *fakeInventory) decide(acct, id int64, actor string, confirm bool) error {
	for i, pr := range f.proposals {
		if pr.AccountID != acct || pr.ID != id {
			continue
		}
		if pr.Status != inventory.ProposalPending {
			return inventory.ErrDecided
		}
		if confirm && strings.EqualFold(pr.ProposedBy, actor) {
			return inventory.ErrOwnProposal
		}
		f.proposals[i].Status = inventory.ProposalRejected
		if confirm {
			f.proposals[i].Status = inventory.ProposalConfirmed
			f.items[f.find(acct, pr.ItemID)].PriceBaht = pr.NewPrice
		}
		f.writes, f.actors = append(f.writes, "decide"), append(f.actors, actor)
		return nil
	}
	return inventory.ErrNotFound
}

func (f *fakeInventory) Confirm(_ context.Context, acct, id int64, actor string, checked bool) (inventory.Proposal, error) {
	f.calls++
	var found inventory.Proposal
	for _, pr := range f.proposals {
		if pr.AccountID != acct || pr.ID != id {
			continue
		}
		found = pr
		_, _, big := inventory.PriceMove(pr.OldPrice, pr.NewPrice)
		if own := strings.EqualFold(pr.ProposedBy, actor); big && !checked && !own && pr.Status == inventory.ProposalPending {
			return inventory.Proposal{}, inventory.ErrCheckPrice
		}
	}
	return found, f.decide(acct, id, actor, true)
}

func (f *fakeInventory) Rejections(_ context.Context, acct int64, since time.Time) ([]inventory.Proposal, error) {
	f.calls++
	f.since = since
	var out []inventory.Proposal
	for _, pr := range f.proposals {
		if pr.AccountID == acct && pr.Status == inventory.ProposalRejected && !strings.EqualFold(pr.ProposedBy, pr.DecidedBy) {
			out = append(out, pr)
		}
	}
	return out, nil
}

func (f *fakeInventory) Reject(_ context.Context, acct, id int64, actor string) error {
	f.calls++
	return f.decide(acct, id, actor, false)
}

func (f *fakeInventory) Withdraw(_ context.Context, acct, id int64, actor string) error {
	f.calls++
	for _, pr := range f.proposals {
		if pr.AccountID == acct && pr.ID == id && pr.Status == inventory.ProposalPending && !strings.EqualFold(pr.ProposedBy, actor) {
			return inventory.ErrNotYours
		}
	}
	return f.decide(acct, id, actor, false)
}

func (f *fakeInventory) Proposals(_ context.Context, acct int64, st inventory.ProposalStatus) ([]inventory.Proposal, error) {
	f.calls++
	var out []inventory.Proposal
	for _, pr := range f.proposals {
		if pr.AccountID == acct && pr.Status == st {
			out = append(out, pr)
		}
	}
	return out, nil
}

func (f *fakeInventory) Import(_ context.Context, acct, project int64, list []inventory.Item, actor string) (inventory.ImportResult, error) {
	f.calls++
	ok := false
	for _, c := range f.collections {
		ok = ok || (c.AccountID == acct && c.ID == project)
	}
	if !ok {
		return inventory.ImportResult{}, inventory.ErrNotFound
	}
	if strings.EqualFold(strings.TrimSpace(actor), inventory.SharedActor) {
		for _, it := range f.items {
			if it.AccountID == acct {
				return inventory.ImportResult{}, inventory.ErrNoPerson
			}
		}
	}
	f.imported = append(f.imported, list...)
	f.writes, f.actors = append(f.writes, "import"), append(f.actors, actor)
	return inventory.ImportResult{Added: len(list)}, nil
}

// sampleInventory: account 3 has land project 1 with three plots; account 4 has one.
func sampleInventory() *fakeInventory {
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	return &fakeInventory{
		collections: []inventory.Collection{{ID: 1, AccountID: 3, Name: "Sample Hill", Location: "Kanchanaburi", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah}, {ID: 2, AccountID: 4, Name: "Other Hill", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah}},
		items: []inventory.Item{
			{ID: 10, AccountID: 3, CollectionID: 1, Code: "115-01", Group: "115", Size: 50, PriceBaht: 990000, Status: inventory.StatusAvailable, UpdatedBy: "import", UpdatedAt: at},
			{ID: 11, AccountID: 3, CollectionID: 1, Code: "115-02", Group: "115", Size: 52.5, PriceBaht: 1050000, Status: inventory.StatusReserved, UpdatedBy: "import", UpdatedAt: at},
			{ID: 12, AccountID: 3, CollectionID: 1, Code: "116-01", Group: "116", Size: 60, PriceBaht: 1300000, Status: inventory.StatusSold, UpdatedBy: "import", UpdatedAt: at},
			{ID: 20, AccountID: 4, CollectionID: 2, Code: "X-1", Group: "1", Size: 40, PriceBaht: 500000, Status: inventory.StatusAvailable, UpdatedAt: at},
		},
	}
}

func invEnv(t *testing.T, fp *fakeInventory) *http.ServeMux {
	t.Helper()
	h := &Handler{Password: pw, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), Timeout: time.Second}
	if fp != nil {
		h.Inventory = fp
	}
	mux := http.NewServeMux()
	h.Routes(mux)
	return mux
}

func invPost(v url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/admin/inventory", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetBasicAuth(Username, pw)
	return r
}

// invUploadPost sends a multipart form with an optional CSV file.
func invUploadPost(t *testing.T, fields map[string]string, file string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if file != "" {
		fw, err := mw.CreateFormFile("file", "inventory.csv")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(file))
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/admin/inventory", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetBasicAuth(Username, pw)
	return r
}

func TestInventory_PageOffWithoutDatabase(t *testing.T) {
	// Arrange
	mux := invEnv(t, nil)

	// Act
	get := serve(mux, gapGet("/admin/inventory?account=3"))
	post := serve(mux, invPost(url.Values{"action": {"status"}, "account": {"3"}}))

	// Assert
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "Inventory &amp; prices is off.") {
		t.Fatalf("get %d", get.Code)
	}
	if post.Code != http.StatusServiceUnavailable {
		t.Fatalf("post %d", post.Code)
	}
}

func TestInventory_NoCollectionShowsAddForm(t *testing.T) {
	// Arrange
	mux := invEnv(t, &fakeInventory{})

	// Act
	body := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()

	// Assert
	for _, want := range []string{"Nothing here yet.", `name="action" value="add_collection"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestInventory_TableSummaryAndGroupChips(t *testing.T) {
	// Arrange
	mux := invEnv(t, sampleInventory())

	// Act
	body := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()

	// Assert
	for _, want := range []string{"Sample Hill", "115-01", "฿990,000", "฿19,800", "52.5", "Phase 115", "Phase 116",
		`status-pill reserved`, `status-pill sold`, `<span class="stat-num">3</span>`, `value="10"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "X-1") || strings.Contains(body, "Other Hill") {
		t.Fatal("another business's plots shown")
	}
}

func TestInventory_FilterByStatusAndGroup(t *testing.T) {
	// Arrange
	mux := invEnv(t, sampleInventory())

	// Act
	byStatus := serve(mux, gapGet("/admin/inventory?account=3&collection=1&status=sold")).Body.String()
	byPhase := serve(mux, gapGet("/admin/inventory?account=3&collection=1&group=115")).Body.String()

	// Assert
	if !strings.Contains(byStatus, "116-01") || strings.Contains(byStatus, "<strong>115-01</strong>") {
		t.Fatal("status filter wrong")
	}
	if !strings.Contains(byPhase, "115-02") || strings.Contains(byPhase, "<strong>116-01</strong>") {
		t.Fatal("phase filter wrong")
	}
}

func TestInventory_CollectionFromAnotherBusinessIsNotShown(t *testing.T) {
	// Arrange: account 3 asks for project 2, which is account 4's.
	mux := invEnv(t, sampleInventory())

	// Act
	body := serve(mux, gapGet("/admin/inventory?account=3&collection=2")).Body.String()

	// Assert: falls back to account 3's own project.
	if strings.Contains(body, "X-1") || !strings.Contains(body, "Sample Hill") {
		t.Fatal("another business's project shown")
	}
}

func TestInventory_BulkStatusChangeUsesSignedInPerson(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	mux := invEnv(t, fp)
	form := url.Values{"action": {"status"}, "account": {"3"}, "collection": {"1"}, "group": {"115"}, "status": {"sold"}, "item": {"10", "11"}}

	// Act
	rec := serve(mux, invPost(form))

	// Assert
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.Contains(loc, "done=status") || !strings.Contains(loc, "n=2") || !strings.Contains(loc, "group=115") {
		t.Fatalf("code %d location %q", rec.Code, loc)
	}
	if fp.items[0].Status != inventory.StatusSold || fp.items[1].Status != inventory.StatusSold || fp.actors[0] != "admin password" {
		t.Fatalf("plots %+v actors %v", fp.items[:2], fp.actors)
	}
	if strings.Contains(loc, "status=sold") {
		t.Fatal("the new status leaked into the view filter")
	}
}

func TestInventory_BulkStatusRefusals(t *testing.T) {
	cases := map[string]url.Values{
		"no plot ticked": {"action": {"status"}, "account": {"3"}, "collection": {"1"}, "status": {"sold"}},
		"unknown status": {"action": {"status"}, "account": {"3"}, "collection": {"1"}, "status": {"gone"}, "item": {"10"}},
		"other business": {"action": {"status"}, "account": {"3"}, "collection": {"1"}, "status": {"sold"}, "item": {"10", "20"}},
	}
	for name, form := range cases {
		// Arrange
		fp := sampleInventory()
		mux := invEnv(t, fp)

		// Act
		rec := serve(mux, invPost(form))

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || fp.items[0].Status != inventory.StatusAvailable || fp.items[3].Status != inventory.StatusAvailable {
			t.Errorf("%s: code %d writes %v", name, rec.Code, fp.writes)
		}
	}
}

func TestInventory_ProposeParsesBahtAndKeepsCurrentPrice(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"10"}, "price": {"1,050,000"}, "note": {"new road"}}), "staff@example.com"))

	// Assert
	if rec.Code != http.StatusSeeOther || len(fp.proposals) != 1 || fp.proposals[0].NewPrice != 1050000 || fp.items[0].PriceBaht != 990000 {
		t.Fatalf("code %d proposals %+v", rec.Code, fp.proposals)
	}
	page := serve(mux, gapGet("/admin/inventory?account=3&collection=1")).Body.String()
	for _, want := range []string{"Price changes waiting", "฿1,050,000 waiting", "Up ฿60,000 (6.1%)", "new road", "disabled", "Confirming needs someone signed in with their own email, not the shared admin password."} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestInventory_ProposeBadPriceKeepsTypedValue(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"10"}, "price": {"1.2 ล้าน"}}), "staff@example.com"))

	// Assert
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || len(fp.proposals) != 0 || !strings.Contains(body, `value="1.2 ล้าน"`) || !strings.Contains(body, "whole baht") {
		t.Fatalf("code %d proposals %d", rec.Code, len(fp.proposals))
	}
}

// as signs the request in as a named person (what a Cloudflare Access sign-in sets).
func as(r *http.Request, who string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), actorKey{}, who))
}

func TestInventory_ConfirmOwnProposalIsRefusedAndPriceStays(t *testing.T) {
	// Arrange: owner@ proposed it; the same person confirms.
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"confirm"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}), "OWNER@example.com"))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "someone else must confirm it") {
		t.Fatalf("code %d", rec.Code)
	}
	if fp.items[0].PriceBaht != 990000 || fp.proposals[0].Status != inventory.ProposalPending || len(fp.writes) != 0 {
		t.Fatal("refused confirm changed something")
	}
}

func TestInventory_SharedPasswordCannotConfirm(t *testing.T) {
	// Arrange: owner@ proposed with their email; the shared password would
	// otherwise count as a different person and let them confirm their own change.
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, invPost(url.Values{"action": {"confirm"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}))
	page := serve(mux, gapGet("/admin/inventory?account=3&collection=1")).Body.String()

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not the shared admin password") {
		t.Fatalf("code %d", rec.Code)
	}
	if fp.items[0].PriceBaht != 990000 || fp.proposals[0].Status != inventory.ProposalPending || len(fp.writes) != 0 {
		t.Fatal("shared-password confirm changed something")
	}
	if !strings.Contains(page, `class="primary" disabled`) {
		t.Fatal("Confirm button not disabled for the shared password")
	}
}

func TestInventory_SharedPasswordCanStillReject(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, invPost(url.Values{"action": {"reject"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}))

	// Assert: rejecting keeps the old price, so it needs no second person.
	if rec.Code != http.StatusSeeOther || fp.proposals[0].Status != inventory.ProposalRejected || fp.items[0].PriceBaht != 990000 {
		t.Fatalf("code %d status %s", rec.Code, fp.proposals[0].Status)
	}
}

func TestInventory_ConfirmBySomeoneElseChangesPrice(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1000000, ProposedBy: "staff@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"confirm"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}), "owner@example.com"))

	// Assert
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=confirmed") || fp.items[0].PriceBaht != 1000000 {
		t.Fatalf("code %d price %d", rec.Code, fp.items[0].PriceBaht)
	}
}

func TestInventory_DecideAnotherBusinessProposalChangesNothing(t *testing.T) {
	// Arrange: proposal 1 belongs to account 4.
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 4, ItemID: 20, NewPrice: 1, ProposedBy: "x@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"confirm"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}), "owner@example.com"))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || fp.items[3].PriceBaht != 500000 || fp.proposals[0].Status != inventory.ProposalPending {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestInventory_CSVPreviewSavesNothingThenImportAdds(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	mux := invEnv(t, fp)
	csv := "แปลง,เฟส,ขนาด,ราคา,สถานะ\n115-01,115,50,990000,ว่าง\n117-01,117,55,\"1,100,000\",\n117-02,117,abc,1,ว่าง\n"
	fields := map[string]string{"action": "preview", "account": "3", "collection": "1"}

	// Act
	preview := serve(mux, as(invUploadPost(t, fields, csv), "staff@example.com"))

	// Assert: one new, one already there, one skipped; nothing saved.
	body := preview.Body.String()
	if preview.Code != http.StatusOK || len(fp.writes) != 0 {
		t.Fatalf("code %d writes %v", preview.Code, fp.writes)
	}
	for _, want := range []string{"Check before importing", "117-01", "฿1,100,000", "Import 1 plots", `Size “abc”`, "115-01", `name="csv"`} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %q", want)
		}
	}

	// Act: the import step sends the carried text back.
	rec := serve(mux, as(invUploadPost(t, map[string]string{"action": "import", "account": "3", "collection": "1", "csv": csv}, ""), "staff@example.com"))

	// Assert: the store gets the valid rows; it leaves existing numbers alone.
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=imported") {
		t.Fatalf("import code %d", rec.Code)
	}
	if len(fp.imported) != 2 || fp.imported[1].Code != "117-01" || fp.imported[1].PriceBaht != 1100000 || fp.actors[0] != "staff@example.com" {
		t.Fatalf("imported %+v", fp.imported)
	}
}

func TestInventory_ImportRefusals(t *testing.T) {
	big := "number,size,price\n" + strings.Repeat("9", inventory.MaxImportBytes)
	cases := map[string]struct {
		fields map[string]string
		file   string
		want   string
	}{
		"no file":         {map[string]string{"action": "preview", "account": "3", "collection": "1"}, "", "Choose a CSV file"},
		"missing columns": {map[string]string{"action": "preview", "account": "3", "collection": "1"}, "plot,phase\n1,A\n", "missing a column for: Size (sq. wah), Price (baht)"},
		"too big":         {map[string]string{"action": "preview", "account": "3", "collection": "1"}, big, "too large"},
		"not utf-8":       {map[string]string{"action": "preview", "account": "3", "collection": "1"}, "number,size,price\n1,50,\xff\n", "not UTF-8"},
		"other business":  {map[string]string{"action": "import", "account": "3", "collection": "2", "csv": "number,size,price\nZ,50,1\n"}, "", "Choose where to import into"},
		"preview other":   {map[string]string{"action": "preview", "account": "3", "collection": "2"}, "number,size,price\nZ,50,1\n", "Choose where to import into"},
	}
	for name, c := range cases {
		// Arrange
		fp := sampleInventory()
		mux := invEnv(t, fp)

		// Act
		rec := serve(mux, invUploadPost(t, c.fields, c.file))

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: code %d writes %v, want %q", name, rec.Code, fp.writes, c.want)
		}
	}
}

func TestInventory_ChangesRefusedWithoutSignInOrFromAnotherSite(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	mux := invEnv(t, fp)
	form := url.Values{"action": {"status"}, "account": {"3"}, "collection": {"1"}, "status": {"sold"}, "item": {"10"}}
	noAuth := invPost(form)
	noAuth.Header.Del("Authorization")
	wrongPw := invPost(form)
	wrongPw.SetBasicAuth(Username, "wrong")
	crossSite := invPost(form)
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")

	// Act
	codes := []int{serve(mux, noAuth).Code, serve(mux, wrongPw).Code, serve(mux, crossSite).Code}

	// Assert
	if codes[0] != http.StatusUnauthorized || codes[1] != http.StatusUnauthorized || codes[2] != http.StatusForbidden {
		t.Fatalf("codes %v", codes)
	}
	if len(fp.writes) != 0 || fp.items[0].Status != inventory.StatusAvailable {
		t.Fatal("a refused request changed a plot")
	}
}

func TestInventory_PageInThai(t *testing.T) {
	// Arrange
	mux := invEnv(t, sampleInventory())
	r := gapGet("/admin/inventory?account=3")
	r.Header.Set("Accept-Language", "th")

	// Act
	body := serve(mux, r).Body.String()

	// Assert
	for _, want := range []string{"สินค้าและราคา · Pronto", "เปลี่ยนสถานะ", "จองแล้ว", "เฟส 115", "นำเข้าแปลงจากไฟล์ CSV"} {
		if !strings.Contains(body, want) {
			t.Errorf("Thai page lacks %q", want)
		}
	}
}

func TestInventory_Formatting(t *testing.T) {
	// Act and Assert
	if wholeBaht(1250000) != "฿1,250,000" || wholeBaht(0) != "฿0" {
		t.Fatalf("baht %q", wholeBaht(1250000))
	}
	if sizeText(52.5) != "52.5" || sizeText(60) != "60" || sizeText(85000) != "85,000" || sizeText(1234567.25) != "1,234,567.25" {
		t.Fatal("size format")
	}
}

func TestInventory_SharedPasswordCannotProposeThenConfirmAsEmail(t *testing.T) {
	// Arrange: the bypass the reviewer found: propose with the shared
	// password, then confirm as an email user.
	fp := sampleInventory()
	mux := invEnv(t, fp)

	// Act
	propose := serve(mux, invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"10"}, "price": {"1"}}))
	page := serve(mux, gapGet("/admin/inventory?account=3&collection=1")).Body.String()

	// Assert
	if propose.Code != http.StatusUnprocessableEntity || len(fp.proposals) != 0 || fp.items[0].PriceBaht != 990000 {
		t.Fatalf("code %d proposals %d", propose.Code, len(fp.proposals))
	}
	if strings.Contains(page, `value="propose"`) || !strings.Contains(page, "Price changes need someone signed in") {
		t.Fatal("price form still offered to the shared password")
	}
}

func TestInventory_OversizedBodiesAreRefused(t *testing.T) {
	big := strings.Repeat("9", maxInvForm+1)
	cases := map[string]*http.Request{
		"body over the form limit": invUploadPost(t, map[string]string{"action": "preview", "account": "3", "collection": "1"}, "number,size,price\n"+big),
		"carried csv over limit":   invUploadPost(t, map[string]string{"action": "import", "account": "3", "collection": "1", "csv": strings.Repeat("9", inventory.MaxImportBytes+1)}, ""),
	}
	for name, r := range cases {
		// Arrange
		fp := sampleInventory()
		mux := invEnv(t, fp)

		// Act
		rec := serve(mux, r)

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || !strings.Contains(rec.Body.String(), "too large") {
			t.Errorf("%s: code %d writes %v", name, rec.Code, fp.writes)
		}
	}
}

func TestInventory_CrossSiteUploadsAreRefused(t *testing.T) {
	for _, action := range []string{"preview", "import"} {
		// Arrange
		fp := sampleInventory()
		mux := invEnv(t, fp)
		r := invUploadPost(t, map[string]string{"action": action, "account": "3", "collection": "1", "csv": "number,size,price\nZ,50,1\n"}, "number,size,price\nZ,50,1\n")
		r.Header.Set("Sec-Fetch-Site", "cross-site")

		// Act
		rec := serve(mux, r)

		// Assert
		if rec.Code != http.StatusForbidden || len(fp.writes) != 0 {
			t.Errorf("%s: code %d writes %v", action, rec.Code, fp.writes)
		}
	}
}

// carBranch adds a used-car branch (collection 3) with two cars to account 3.
func carBranch(fi *fakeInventory) {
	at := time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	fi.collections = append(fi.collections, inventory.Collection{ID: 3, AccountID: 3, Name: "Bangna branch", Kind: inventory.KindCar, SizeUnit: inventory.UnitKm})
	fi.items = append(fi.items,
		inventory.Item{ID: 30, AccountID: 3, CollectionID: 3, Code: "กข-1234", Group: "Civic", Size: 85000, PriceBaht: 459000, Status: inventory.StatusAvailable,
			Details: []inventory.Detail{{Name: "Year", Value: "2019"}, {Name: "Colour", Value: "White"}}, UpdatedAt: at},
		inventory.Item{ID: 31, AccountID: 3, CollectionID: 3, Code: "กข-5678", Group: "City", Size: 42000, PriceBaht: 389000, Status: inventory.StatusSold, UpdatedAt: at})
}

func TestInventory_CarBranchUsesCarWords(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	carBranch(fi)
	mux := invEnv(t, fi)

	// Act
	en := serve(mux, gapGet("/admin/inventory?account=3&collection=3")).Body.String()
	thReq := gapGet("/admin/inventory?account=3&collection=3&done=imported&n=2")
	thReq.Header.Set("Accept-Language", "th")
	th := serve(mux, thReq).Body.String()

	// Assert
	for _, want := range []string{"Mileage (km)", "85,000", "Model Civic", "Year: 2019 · Colour: White", "All cars", "Import cars from a CSV file",
		"Car code, Mileage (km), Price (baht)", "Settings for Bangna branch"} {
		if !strings.Contains(en, want) {
			t.Errorf("English page lacks %q", want)
		}
	}
	// The add form and the page lead still name other kinds; the table and
	// its summary must not.
	for _, unwanted := range []string{"Per km", "Size (sq. wah)", ">Phase<", "Phase Civic", "All plots", "Import plots"} {
		if strings.Contains(en, unwanted) {
			t.Errorf("car page shows %q", unwanted)
		}
	}
	for _, want := range []string{"เลขไมล์ (กม.)", "รุ่น Civic", "รถทั้งหมด", "นำเข้าแล้ว 2 คัน", "รหัสรถ"} {
		if !strings.Contains(th, want) {
			t.Errorf("Thai page lacks %q", want)
		}
	}
}

func TestInventory_RentalSpaceSaysRented(t *testing.T) {
	// Arrange
	fi := &fakeInventory{
		collections: []inventory.Collection{{ID: 1, AccountID: 3, Name: "Market hall", Kind: inventory.KindSpace, SizeUnit: inventory.UnitSqm}},
		items:       []inventory.Item{{ID: 1, AccountID: 3, CollectionID: 1, Code: "S-1", Size: 12, PriceBaht: 9000, Status: inventory.StatusSold}},
	}
	mux := invEnv(t, fi)

	// Act
	body := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()

	// Assert
	for _, want := range []string{">Rented</span>", "Per m²", "฿750", "Size (m²)"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestInventory_AddCollectionTakesTheKindsUsualUnitAndOwnWords(t *testing.T) {
	// Arrange
	fi := &fakeInventory{}
	mux := invEnv(t, fi)
	form := url.Values{"action": {"add_collection"}, "account": {"3"}, "name": {"Bangna branch"}, "kind": {"car"}, "unit": {"default"},
		"item_label": {" Vehicle "}, "group_label": {""}}

	// Act
	rec := serve(mux, invPost(form))

	// Assert
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=collection") || len(fi.collections) != 1 {
		t.Fatalf("code %d collections %+v", rec.Code, fi.collections)
	}
	c := fi.collections[0]
	if c.Kind != inventory.KindCar || c.SizeUnit != inventory.UnitKm || c.ItemLabel != "Vehicle" || c.AccountID != 3 {
		t.Fatalf("collection %+v", c)
	}
	page := serve(mux, gapGet("/admin/inventory?account=3&done=collection")).Body.String()
	if !strings.Contains(page, "Added. Import its vehicles from a CSV file below.") {
		t.Fatal("done line does not use the business's own word")
	}
}

func TestInventory_AddCollectionRefusesUnknownKindAndKeepsTyping(t *testing.T) {
	// Arrange
	fi := &fakeInventory{}
	mux := invEnv(t, fi)

	// Act
	rec := serve(mux, invPost(url.Values{"action": {"add_collection"}, "account": {"3"}, "name": {"Boats"}, "kind": {"boat"}, "unit": {"default"}}))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || len(fi.writes) != 0 || !strings.Contains(rec.Body.String(), `value="Boats"`) {
		t.Fatalf("code %d writes %v", rec.Code, fi.writes)
	}
}

func TestInventory_SettingsChangeWordsButUnitLockedOnceItemsExist(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	mux := invEnv(t, fi)
	base := url.Values{"action": {"edit_collection"}, "account": {"3"}, "collection": {"1"}, "name": {"Sample Hill"}, "kind": {"land"}}

	// Act
	page := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()
	words := url.Values{}
	for k, v := range base {
		words[k] = v
	}
	words.Set("unit", "sq_wah")
	words.Set("group_label", "Zone")
	okRec := serve(mux, invPost(words))
	unit := url.Values{}
	for k, v := range base {
		unit[k] = v
	}
	unit.Set("unit", "sqm")
	unitRec := serve(mux, invPost(unit))

	// Assert
	if !strings.Contains(page, `id="edit-unit" disabled`) || !strings.Contains(page, "can change only before any items are added") {
		t.Fatal("unit picker not locked for a collection with items")
	}
	if okRec.Code != http.StatusSeeOther || fi.collections[0].GroupLabel != "Zone" {
		t.Fatalf("words: code %d collection %+v", okRec.Code, fi.collections[0])
	}
	if unitRec.Code != http.StatusUnprocessableEntity || fi.collections[0].SizeUnit != inventory.UnitSqWah {
		t.Fatalf("unit: code %d collection %+v", unitRec.Code, fi.collections[0])
	}
	after := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()
	if !strings.Contains(after, "Zone 115") {
		t.Fatal("own group word not used for the chips")
	}
}

func TestInventory_SettingsOfAnotherBusinessChangeNothing(t *testing.T) {
	// Arrange: collection 2 is account 4's.
	fi := sampleInventory()
	mux := invEnv(t, fi)

	// Act
	rec := serve(mux, invPost(url.Values{"action": {"edit_collection"}, "account": {"3"}, "collection": {"2"}, "name": {"Taken"}, "kind": {"land"}, "unit": {"sq_wah"}}))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || len(fi.writes) != 0 || fi.collections[1].Name != "Other Hill" {
		t.Fatalf("code %d writes %v collection %+v", rec.Code, fi.writes, fi.collections[1])
	}
}

func TestInventory_CarCSVPreviewKeepsDetails(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	carBranch(fi)
	mux := invEnv(t, fi)
	csv := "รถ,รุ่น,เลขไมล์,ราคา,ปี,สี\nกข-9999,Jazz,\"30,000\",\"429,000\",2022,แดง\n"

	// Act
	rec := serve(mux, as(invUploadPost(t, map[string]string{"action": "preview", "account": "3", "collection": "3"}, csv), "staff@example.com"))

	// Assert
	body := rec.Body.String()
	for _, want := range []string{`Kept as details: <span lang="th">ปี</span>, <span lang="th">สี</span>`, `<strong><span lang="th">กข</span>-9999</strong>`, `<span lang="th">ปี</span>: 2022 · <span lang="th">สี</span>: <span lang="th">แดง</span>`, "30,000", "Import 1 cars"} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %q", want)
		}
	}
	if len(fi.writes) != 0 {
		t.Fatal("preview saved something")
	}
}

func TestInventory_PreviewMarksThai(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	carBranch(fi)
	csv := "รถ,รุ่น,เลขไมล์,ราคา,ปี\nกข-1,Jazz,1,429000,2022\nกค-2,ซีวิค,2,ฟรี,2022\nกง-3,ซีวิค,3,500000,2022\n"
	fi.items = append(fi.items, inventory.Item{ID: 90, AccountID: 3, CollectionID: 3, Code: "กข-1", PriceBaht: 1, Status: inventory.StatusAvailable})

	// Act
	body := serve(invEnv(t, fi), as(invUploadPost(t, map[string]string{"action": "preview", "account": "3", "collection": "3"}, csv), "staff@example.com")).Body.String()

	// Assert: the file already here, the skipped row, and the new one's group.
	for _, want := range []string{`<span lang="th">กข</span>-1</p>`, `<span lang="th">กค</span>-2</td>`, `<span lang="th">ซีวิค</span></td>`} {
		if !strings.Contains(body, want) {
			t.Errorf("preview lacks %s", want)
		}
	}
}

func TestThai_CoversEveryInventoryMessage(t *testing.T) {
	// Arrange: the page's messages are built in Go (they name the business's
	// own words), so the template scan in TestThai_CatalogCoversEveryPage
	// does not see them.
	src, err := os.ReadFile("inventory.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := regexp.MustCompile(`tr\((?:lang|langOf\(r\)), ("(?:[^"\\]|\\.)*")`).FindAllStringSubmatch(string(src), -1)

	// Act and Assert
	if len(calls) < 40 {
		t.Fatalf("found only %d messages; the pattern no longer matches the code", len(calls))
	}
	for _, m := range calls {
		k, err := strconv.Unquote(m[1])
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := thai[k]; !ok {
			t.Errorf("no Thai for %q", k)
		}
	}
}

func TestInventory_SharedActorMatchesStore(t *testing.T) {
	// Arrange, Act and Assert: the store refuses price changes by this name.
	if sharedActor != inventory.SharedActor {
		t.Fatalf("admin records %q, the store refuses %q", sharedActor, inventory.SharedActor)
	}
}

func TestInventory_TextFromTheBusinessIsEscaped(t *testing.T) {
	// Arrange: names, words, codes and details a business typed or uploaded.
	const evil = `<script>alert(1)</script>"><img src=x onerror=alert(2)>`
	fi := &fakeInventory{
		collections: []inventory.Collection{{ID: 1, AccountID: 3, Name: evil, Location: evil, Kind: inventory.KindOther, ItemLabel: evil, GroupLabel: evil}},
		items: []inventory.Item{{ID: 1, AccountID: 3, CollectionID: 1, Code: evil, Group: evil, PriceBaht: 100, Status: inventory.StatusAvailable,
			Details: []inventory.Detail{{Name: evil, Value: evil}}, UpdatedBy: evil}},
		proposals: []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 1, ItemCode: evil, OldPrice: 100, NewPrice: 200, Note: evil, ProposedBy: evil, Status: inventory.ProposalPending}},
	}
	mux := invEnv(t, fi)
	csv := "code,price,colour\n\"" + strings.ReplaceAll(evil, `"`, `""`) + "x\",100,\"" + strings.ReplaceAll(evil, `"`, `""`) + "\"\n"

	// Act
	page := serve(mux, gapGet("/admin/inventory?account=3")).Body.String()
	preview := serve(mux, invUploadPost(t, map[string]string{"action": "preview", "account": "3", "collection": "1"}, csv)).Body.String()

	// Assert
	for name, body := range map[string]string{"page": page, "preview": preview} {
		if strings.Contains(body, "<script>alert") || strings.Contains(body, "<img src=x") {
			t.Errorf("%s shows business text unescaped", name)
		}
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("escaped text missing from the page")
	}
}

func TestInventory_ProposeOnAnotherBusinessChangesNothing(t *testing.T) {
	// Arrange: item 20 is account 4's.
	fi := sampleInventory()
	mux := invEnv(t, fi)

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"20"}, "price": {"1"}}), "staff@example.com"))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || len(fi.proposals) != 0 || len(fi.writes) != 0 {
		t.Fatalf("code %d proposals %+v writes %v", rec.Code, fi.proposals, fi.writes)
	}
}

func TestInventory_RejectRefusesOtherBusinessAndDecided(t *testing.T) {
	// Arrange: proposal 1 is account 4's; proposal 2 was already confirmed.
	fi := sampleInventory()
	fi.proposals = []inventory.Proposal{
		{ID: 1, AccountID: 4, ItemID: 20, OldPrice: 500000, NewPrice: 1, ProposedBy: "a@example.com", Status: inventory.ProposalPending},
		{ID: 2, AccountID: 3, ItemID: 10, OldPrice: 900000, NewPrice: 990000, ProposedBy: "a@example.com", Status: inventory.ProposalConfirmed},
	}
	mux := invEnv(t, fi)

	for name, id := range map[string]string{"other business": "1", "already decided": "2"} {
		t.Run(name, func(t *testing.T) {
			// Act
			rec := serve(mux, invPost(url.Values{"action": {"reject"}, "account": {"3"}, "collection": {"1"}, "proposal": {id}}))

			// Assert
			if rec.Code != http.StatusUnprocessableEntity || len(fi.writes) != 0 {
				t.Fatalf("code %d writes %v", rec.Code, fi.writes)
			}
		})
	}
	if fi.proposals[0].Status != inventory.ProposalPending || fi.proposals[1].Status != inventory.ProposalConfirmed {
		t.Fatalf("proposals changed: %+v", fi.proposals)
	}
}

func TestInventory_MalformedIDsChangeNothing(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	mux := invEnv(t, fi)
	cases := map[string]url.Values{
		"account 0":       {"action": {"status"}, "account": {"0"}, "collection": {"1"}, "item": {"10"}, "status": {"sold"}},
		"account -1":      {"action": {"status"}, "account": {"-1"}, "collection": {"1"}, "item": {"10"}, "status": {"sold"}},
		"account abc":     {"action": {"status"}, "account": {"abc"}, "collection": {"1"}, "item": {"10"}, "status": {"sold"}},
		"no account":      {"action": {"status"}, "collection": {"1"}, "item": {"10"}, "status": {"sold"}},
		"item abc":        {"action": {"status"}, "account": {"3"}, "collection": {"1"}, "item": {"abc"}, "status": {"sold"}},
		"proposal abc":    {"action": {"reject"}, "account": {"3"}, "collection": {"1"}, "proposal": {"abc"}},
		"collection abc":  {"action": {"edit_collection"}, "account": {"3"}, "collection": {"abc"}, "name": {"X"}, "kind": {"land"}, "unit": {"sq_wah"}},
		"propose item -1": {"action": {"propose"}, "account": {"3"}, "collection": {"1"}, "item": {"-1"}, "price": {"5"}},
	}

	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			rec := serve(mux, as(invPost(form), "staff@example.com"))

			// Assert
			if rec.Code < 400 || len(fi.writes) != 0 {
				t.Fatalf("code %d writes %v", rec.Code, fi.writes)
			}
		})
	}
}

func TestInventory_CarriedCSVWithCRLFFitsTheLimit(t *testing.T) {
	// Arrange: a file just under the limit, carried back with CRLF breaks.
	fi := sampleInventory()
	mux := invEnv(t, fi)
	pad := strings.Repeat("x", 90)
	row := "999-%04d,999,50,100000," + pad + "," + pad + "," + pad + "\n"
	var b strings.Builder
	b.WriteString("plot,phase,size,price,note,view,road\n")
	for i := 0; b.Len()+len(row) < inventory.MaxImportBytes-64 && i < inventory.MaxImportRows; i++ {
		fmt.Fprintf(&b, row, i)
	}
	crlf := strings.ReplaceAll(b.String(), "\n", "\r\n")
	if len(crlf) <= inventory.MaxImportBytes {
		t.Skip("file too small to show the CRLF growth")
	}

	// Act
	rec := serve(mux, as(invPost(url.Values{"action": {"import"}, "account": {"3"}, "collection": {"1"}, "csv": {crlf}, "filename": {"big.csv"}}), "staff@example.com"))

	// Assert
	if rec.Code != http.StatusSeeOther || len(fi.imported) == 0 {
		t.Fatalf("code %d imported %d: %s", rec.Code, len(fi.imported), rec.Body.String()[:min(300, rec.Body.Len())])
	}
}

func TestInventory_DatabaseRefusalTextIsNotShown(t *testing.T) {
	// Arrange
	err := errors.Join(inventory.ErrInvalid, errors.New(`ERROR: new row violates check constraint "inventory_items_size_check" (SQLSTATE 23514)`))

	// Act
	msg := invError("en", inventory.Collection{Kind: inventory.KindLand}.Words(), err)

	// Assert
	if strings.Contains(msg, "SQLSTATE") || strings.Contains(msg, "inventory_items") || !strings.Contains(msg, "Some values are not valid") {
		t.Fatalf("message %q", msg)
	}
}

func TestInventory_TypeChoiceShowsTheWordsEachTypeBrings(t *testing.T) {
	// Arrange
	fi := sampleInventory()
	carBranch(fi)
	mux := invEnv(t, fi)

	// Act
	page := serve(mux, gapGet("/admin/inventory?account=3&collection=3")).Body.String()

	// Assert: the add form shows each type as a card with its words, and the
	// settings show the type's own words where no own word is set.
	for _, want := range []string{`type="radio" id="new-kind-land" name="kind" value="land" checked`, "Plot, Phase · size in sq. wah",
		"Car, Model · size in km", "Item, Category · no size", `placeholder="Car (usual word)"`, `placeholder="Model (usual word)"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestInventory_SharedPasswordImportsOnlyForANewBusiness(t *testing.T) {
	// Arrange: account 3 has items in collection 1 and an empty collection 5
	// (the way around a per-collection rule); account 6 has nothing yet.
	fi := sampleInventory()
	fi.collections = append(fi.collections,
		inventory.Collection{ID: 5, AccountID: 3, Name: "New phase", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah},
		inventory.Collection{ID: 6, AccountID: 6, Name: "First project", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah})
	mux := invEnv(t, fi)
	csv := "plot,size,price\nA-01b,50,1\n"
	post := func(acct, coll string, who string) *httptest.ResponseRecorder {
		r := invUploadPost(t, map[string]string{"action": "import", "account": acct, "collection": coll, "csv": csv}, "")
		if who != "" {
			r = as(r, who)
		}
		return serve(mux, r)
	}

	// Act
	page := serve(mux, gapGet("/admin/inventory?account=3&collection=5")).Body.String()
	preview := serve(mux, invUploadPost(t, map[string]string{"action": "preview", "account": "3", "collection": "5"}, csv)).Body.String()
	same := post("3", "1", "")
	other := post("3", "5", "")
	refusedWrites := len(fi.writes)
	first := post("6", "6", "")
	signed := post("3", "5", "staff@example.com")

	// Assert
	if !strings.Contains(page, "importing once the business has items needs a sign-in") {
		t.Error("import section does not warn the shared password")
	}
	if strings.Contains(preview, "Import 1 plots</button>") || !strings.Contains(preview, "needs someone signed in with their own email") {
		t.Error("preview offers the import to the shared password")
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{"same collection": same, "empty collection": other} {
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Adding plots once the business has items") {
			t.Errorf("%s: code %d", name, rec.Code)
		}
	}
	if refusedWrites != 0 {
		t.Fatalf("refused imports wrote %v", fi.writes)
	}
	if first.Code != http.StatusSeeOther || signed.Code != http.StatusSeeOther || len(fi.imported) != 2 {
		t.Fatalf("first %d signed %d imported %d", first.Code, signed.Code, len(fi.imported))
	}
}

func TestInventory_SharedPasswordCannotWithdraw(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	fp.proposals = []inventory.Proposal{{ID: 1, AccountID: 3, ItemID: 10, ItemCode: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: inventory.ProposalPending}}
	mux := invEnv(t, fp)

	// Act
	rec := serve(mux, invPost(url.Values{"action": {"withdraw"}, "account": {"3"}, "collection": {"1"}, "proposal": {"1"}}))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not the shared admin password") {
		t.Fatalf("code %d", rec.Code)
	}
	if fp.proposals[0].Status != inventory.ProposalPending || len(fp.writes) != 0 {
		t.Fatal("a refused withdrawal changed something")
	}
}

func TestInventory_OwnProposalOffersWithdrawAnothersReject(t *testing.T) {
	// Arrange
	fp := sampleInventory()
	for i, by := range []string{"me@example.com", "other@example.com"} {
		fp.proposals = append(fp.proposals, inventory.Proposal{ID: int64(i + 1), AccountID: 3, ItemID: int64(10 + i), ItemCode: "115", OldPrice: 990000, NewPrice: 1, ProposedBy: by, Status: inventory.ProposalPending})
	}
	mux := invEnv(t, fp)

	// Act
	body := serve(mux, as(gapGet("/admin/inventory?account=3&collection=1"), "me@example.com")).Body.String()

	// Assert
	rows := strings.Split(body, `<div class="change-row">`)
	if len(rows) != 3 {
		t.Fatalf("%d rows", len(rows)-1)
	}
	for i, want := range []struct{ has, hasNot string }{{`value="withdraw"`, `value="reject"`}, {`value="reject"`, `value="withdraw"`}} {
		if !strings.Contains(rows[i+1], want.has) || strings.Contains(rows[i+1], want.hasNot) {
			t.Errorf("proposal %d: want %s and not %s", i+1, want.has, want.hasNot)
		}
	}
}

// The count is empty and hidden until the script fills it in, and the button
// works without a tick, so the usual message can say what is missing.
func TestInventory_StatusBarCountsWithScriptOnly(t *testing.T) {
	// Arrange
	mux := invEnv(t, sampleInventory())

	// Act
	body := serve(mux, gapGet("/admin/inventory?account=3&collection=1")).Body.String()

	// Assert
	bar := body[strings.Index(body, `<form id="bulk"`):]
	bar = bar[:strings.Index(bar, "</form>")]
	if !strings.Contains(bar, `<p class="picked" role="status" data-picked="item" data-text="{n} selected" hidden></p>`) || strings.Contains(bar, "disabled") {
		t.Fatalf("bar: %s", bar)
	}
}
