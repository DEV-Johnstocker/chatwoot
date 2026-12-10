package admin

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/plots"
)

// fakePlots keeps plots in memory with the store's account and two-person
// rules, and records every write.
type fakePlots struct {
	projects  []plots.Project
	plots     []plots.Plot
	proposals []plots.Proposal
	writes    []string
	imported  []plots.Plot
	actors    []string
}

func (f *fakePlots) Projects(_ context.Context, acct int64) ([]plots.Project, error) {
	var out []plots.Project
	for _, p := range f.projects {
		if p.AccountID == acct {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakePlots) AddProject(_ context.Context, acct int64, name, loc string) (plots.Project, error) {
	if strings.TrimSpace(name) == "" {
		return plots.Project{}, plots.ErrInvalid
	}
	p := plots.Project{ID: int64(len(f.projects) + 1), AccountID: acct, Name: name, Location: loc}
	f.projects = append(f.projects, p)
	f.writes = append(f.writes, "project")
	return p, nil
}

func (f *fakePlots) Plots(_ context.Context, acct, project int64) ([]plots.Plot, error) {
	var out []plots.Plot
	for _, p := range f.plots {
		if p.AccountID == acct && p.ProjectID == project {
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fakePlots) find(acct, id int64) int {
	for i, p := range f.plots {
		if p.AccountID == acct && p.ID == id {
			return i
		}
	}
	return -1
}

func (f *fakePlots) SetStatus(_ context.Context, acct int64, ids []int64, st plots.Status, actor string) (int, error) {
	for _, id := range ids {
		if f.find(acct, id) < 0 {
			return 0, plots.ErrNotFound
		}
	}
	for _, id := range ids {
		i := f.find(acct, id)
		f.plots[i].Status, f.plots[i].UpdatedBy = st, actor
	}
	f.writes, f.actors = append(f.writes, "status"), append(f.actors, actor)
	return len(ids), nil
}

func (f *fakePlots) Propose(_ context.Context, acct, plotID, price int64, note, actor string) (plots.Proposal, error) {
	i := f.find(acct, plotID)
	if i < 0 {
		return plots.Proposal{}, plots.ErrNotFound
	}
	pr := plots.Proposal{ID: int64(len(f.proposals) + 1), AccountID: acct, PlotID: plotID, PlotNumber: f.plots[i].Number,
		OldPrice: f.plots[i].PriceBaht, NewPrice: price, Note: note, ProposedBy: actor, Status: plots.ProposalPending, ProposedAt: time.Now()}
	f.proposals = append(f.proposals, pr)
	f.writes, f.actors = append(f.writes, "propose"), append(f.actors, actor)
	return pr, nil
}

func (f *fakePlots) decide(acct, id int64, actor string, confirm bool) error {
	for i, pr := range f.proposals {
		if pr.AccountID != acct || pr.ID != id {
			continue
		}
		if confirm && strings.EqualFold(pr.ProposedBy, actor) {
			return plots.ErrOwnProposal
		}
		f.proposals[i].Status = plots.ProposalRejected
		if confirm {
			f.proposals[i].Status = plots.ProposalConfirmed
			f.plots[f.find(acct, pr.PlotID)].PriceBaht = pr.NewPrice
		}
		f.writes, f.actors = append(f.writes, "decide"), append(f.actors, actor)
		return nil
	}
	return plots.ErrNotFound
}

func (f *fakePlots) Confirm(_ context.Context, acct, id int64, actor string) error {
	return f.decide(acct, id, actor, true)
}

func (f *fakePlots) Reject(_ context.Context, acct, id int64, actor string) error {
	return f.decide(acct, id, actor, false)
}

func (f *fakePlots) Proposals(_ context.Context, acct int64, st plots.ProposalStatus) ([]plots.Proposal, error) {
	var out []plots.Proposal
	for _, pr := range f.proposals {
		if pr.AccountID == acct && pr.Status == st {
			out = append(out, pr)
		}
	}
	return out, nil
}

func (f *fakePlots) Import(_ context.Context, acct, project int64, list []plots.Plot, actor string) (plots.ImportResult, error) {
	ok := false
	for _, p := range f.projects {
		ok = ok || (p.AccountID == acct && p.ID == project)
	}
	if !ok {
		return plots.ImportResult{}, plots.ErrNotFound
	}
	f.imported = append(f.imported, list...)
	f.writes, f.actors = append(f.writes, "import"), append(f.actors, actor)
	return plots.ImportResult{Added: len(list)}, nil
}

// samplePlots: account 3 has project 1 with three plots; account 4 has one.
func samplePlots() *fakePlots {
	at := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	return &fakePlots{
		projects: []plots.Project{{ID: 1, AccountID: 3, Name: "Sample Hill", Location: "Kanchanaburi"}, {ID: 2, AccountID: 4, Name: "Other Hill"}},
		plots: []plots.Plot{
			{ID: 10, AccountID: 3, ProjectID: 1, Number: "115-01", Phase: "115", SizeSqWah: 50, PriceBaht: 990000, Status: plots.StatusAvailable, UpdatedBy: "import", UpdatedAt: at},
			{ID: 11, AccountID: 3, ProjectID: 1, Number: "115-02", Phase: "115", SizeSqWah: 52.5, PriceBaht: 1050000, Status: plots.StatusReserved, UpdatedBy: "import", UpdatedAt: at},
			{ID: 12, AccountID: 3, ProjectID: 1, Number: "116-01", Phase: "116", SizeSqWah: 60, PriceBaht: 1300000, Status: plots.StatusSold, UpdatedBy: "import", UpdatedAt: at},
			{ID: 20, AccountID: 4, ProjectID: 2, Number: "X-1", Phase: "1", SizeSqWah: 40, PriceBaht: 500000, Status: plots.StatusAvailable, UpdatedAt: at},
		},
	}
}

func plotsEnv(t *testing.T, fp *fakePlots) *http.ServeMux {
	t.Helper()
	h := &Handler{Password: pw, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), Timeout: time.Second}
	if fp != nil {
		h.Plots = fp
	}
	mux := http.NewServeMux()
	h.Routes(mux)
	return mux
}

func plotPost(v url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/admin/plots", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetBasicAuth(Username, pw)
	return r
}

// plotUploadPost sends a multipart form with an optional CSV file.
func plotUploadPost(t *testing.T, fields map[string]string, file string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if file != "" {
		fw, err := mw.CreateFormFile("file", "plots.csv")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(file))
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/admin/plots", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.SetBasicAuth(Username, pw)
	return r
}

func TestPlots_PageOffWithoutDatabase(t *testing.T) {
	// Arrange
	mux := plotsEnv(t, nil)

	// Act
	get := serve(mux, gapGet("/admin/plots?account=3"))
	post := serve(mux, plotPost(url.Values{"action": {"status"}, "account": {"3"}}))

	// Assert
	if get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "Plots &amp; prices is off.") {
		t.Fatalf("get %d", get.Code)
	}
	if post.Code != http.StatusServiceUnavailable {
		t.Fatalf("post %d", post.Code)
	}
}

func TestPlots_NoProjectShowsAddForm(t *testing.T) {
	// Arrange
	mux := plotsEnv(t, &fakePlots{})

	// Act
	body := serve(mux, gapGet("/admin/plots?account=3")).Body.String()

	// Assert
	for _, want := range []string{"No projects yet.", `name="action" value="add_project"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestPlots_TableSummaryAndPhaseChips(t *testing.T) {
	// Arrange
	mux := plotsEnv(t, samplePlots())

	// Act
	body := serve(mux, gapGet("/admin/plots?account=3")).Body.String()

	// Assert
	for _, want := range []string{"Sample Hill", "115-01", "฿990,000", "฿19,800", "52.5", "Phase 115", "Phase 116",
		`plot-pill reserved`, `plot-pill sold`, `<span class="stat-num">3</span>`, `value="10"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "X-1") || strings.Contains(body, "Other Hill") {
		t.Fatal("another business's plots shown")
	}
}

func TestPlots_FilterByStatusAndPhase(t *testing.T) {
	// Arrange
	mux := plotsEnv(t, samplePlots())

	// Act
	byStatus := serve(mux, gapGet("/admin/plots?account=3&project=1&status=sold")).Body.String()
	byPhase := serve(mux, gapGet("/admin/plots?account=3&project=1&phase=115")).Body.String()

	// Assert
	if !strings.Contains(byStatus, "116-01") || strings.Contains(byStatus, "<strong>115-01</strong>") {
		t.Fatal("status filter wrong")
	}
	if !strings.Contains(byPhase, "115-02") || strings.Contains(byPhase, "<strong>116-01</strong>") {
		t.Fatal("phase filter wrong")
	}
}

func TestPlots_ProjectFromAnotherBusinessIsNotShown(t *testing.T) {
	// Arrange: account 3 asks for project 2, which is account 4's.
	mux := plotsEnv(t, samplePlots())

	// Act
	body := serve(mux, gapGet("/admin/plots?account=3&project=2")).Body.String()

	// Assert: falls back to account 3's own project.
	if strings.Contains(body, "X-1") || !strings.Contains(body, "Sample Hill") {
		t.Fatal("another business's project shown")
	}
}

func TestPlots_BulkStatusChangeUsesSignedInPerson(t *testing.T) {
	// Arrange
	fp := samplePlots()
	mux := plotsEnv(t, fp)
	form := url.Values{"action": {"status"}, "account": {"3"}, "project": {"1"}, "phase": {"115"}, "status": {"sold"}, "plot": {"10", "11"}}

	// Act
	rec := serve(mux, plotPost(form))

	// Assert
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.Contains(loc, "done=status") || !strings.Contains(loc, "n=2") || !strings.Contains(loc, "phase=115") {
		t.Fatalf("code %d location %q", rec.Code, loc)
	}
	if fp.plots[0].Status != plots.StatusSold || fp.plots[1].Status != plots.StatusSold || fp.actors[0] != "admin password" {
		t.Fatalf("plots %+v actors %v", fp.plots[:2], fp.actors)
	}
	if strings.Contains(loc, "status=sold") {
		t.Fatal("the new status leaked into the view filter")
	}
}

func TestPlots_BulkStatusRefusals(t *testing.T) {
	cases := map[string]url.Values{
		"no plot ticked": {"action": {"status"}, "account": {"3"}, "project": {"1"}, "status": {"sold"}},
		"unknown status": {"action": {"status"}, "account": {"3"}, "project": {"1"}, "status": {"gone"}, "plot": {"10"}},
		"other business": {"action": {"status"}, "account": {"3"}, "project": {"1"}, "status": {"sold"}, "plot": {"10", "20"}},
	}
	for name, form := range cases {
		// Arrange
		fp := samplePlots()
		mux := plotsEnv(t, fp)

		// Act
		rec := serve(mux, plotPost(form))

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || fp.plots[0].Status != plots.StatusAvailable || fp.plots[3].Status != plots.StatusAvailable {
			t.Errorf("%s: code %d writes %v", name, rec.Code, fp.writes)
		}
	}
}

func TestPlots_ProposeParsesBahtAndKeepsCurrentPrice(t *testing.T) {
	// Arrange
	fp := samplePlots()
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, as(plotPost(url.Values{"action": {"propose"}, "account": {"3"}, "project": {"1"}, "plot": {"10"}, "price": {"1,050,000"}, "note": {"new road"}}), "staff@example.com"))

	// Assert
	if rec.Code != http.StatusSeeOther || len(fp.proposals) != 1 || fp.proposals[0].NewPrice != 1050000 || fp.plots[0].PriceBaht != 990000 {
		t.Fatalf("code %d proposals %+v", rec.Code, fp.proposals)
	}
	page := serve(mux, gapGet("/admin/plots?account=3&project=1")).Body.String()
	for _, want := range []string{"Price changes waiting", "฿1,050,000 waiting", "฿60,000 (&#43;6.1%)", "new road", "disabled", "not the shared admin password"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestPlots_ProposeBadPriceKeepsTypedValue(t *testing.T) {
	// Arrange
	fp := samplePlots()
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, as(plotPost(url.Values{"action": {"propose"}, "account": {"3"}, "project": {"1"}, "plot": {"10"}, "price": {"1.2 ล้าน"}}), "staff@example.com"))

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

func TestPlots_ConfirmOwnProposalIsRefusedAndPriceStays(t *testing.T) {
	// Arrange: owner@ proposed it; the same person confirms.
	fp := samplePlots()
	fp.proposals = []plots.Proposal{{ID: 1, AccountID: 3, PlotID: 10, PlotNumber: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: plots.ProposalPending}}
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, as(plotPost(url.Values{"action": {"confirm"}, "account": {"3"}, "project": {"1"}, "proposal": {"1"}}), "OWNER@example.com"))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "someone else must confirm it") {
		t.Fatalf("code %d", rec.Code)
	}
	if fp.plots[0].PriceBaht != 990000 || fp.proposals[0].Status != plots.ProposalPending || len(fp.writes) != 0 {
		t.Fatal("refused confirm changed something")
	}
}

func TestPlots_SharedPasswordCannotConfirm(t *testing.T) {
	// Arrange: owner@ proposed with their email; the shared password would
	// otherwise count as a different person and let them confirm their own change.
	fp := samplePlots()
	fp.proposals = []plots.Proposal{{ID: 1, AccountID: 3, PlotID: 10, PlotNumber: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: plots.ProposalPending}}
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, plotPost(url.Values{"action": {"confirm"}, "account": {"3"}, "project": {"1"}, "proposal": {"1"}}))
	page := serve(mux, gapGet("/admin/plots?account=3&project=1")).Body.String()

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "not the shared admin password") {
		t.Fatalf("code %d", rec.Code)
	}
	if fp.plots[0].PriceBaht != 990000 || fp.proposals[0].Status != plots.ProposalPending || len(fp.writes) != 0 {
		t.Fatal("shared-password confirm changed something")
	}
	if !strings.Contains(page, `class="primary" disabled`) {
		t.Fatal("Confirm button not disabled for the shared password")
	}
}

func TestPlots_SharedPasswordCanStillReject(t *testing.T) {
	// Arrange
	fp := samplePlots()
	fp.proposals = []plots.Proposal{{ID: 1, AccountID: 3, PlotID: 10, PlotNumber: "115-01", OldPrice: 990000, NewPrice: 1, ProposedBy: "owner@example.com", Status: plots.ProposalPending}}
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, plotPost(url.Values{"action": {"reject"}, "account": {"3"}, "project": {"1"}, "proposal": {"1"}}))

	// Assert: rejecting keeps the old price, so it needs no second person.
	if rec.Code != http.StatusSeeOther || fp.proposals[0].Status != plots.ProposalRejected || fp.plots[0].PriceBaht != 990000 {
		t.Fatalf("code %d status %s", rec.Code, fp.proposals[0].Status)
	}
}

func TestPlots_ConfirmBySomeoneElseChangesPrice(t *testing.T) {
	// Arrange
	fp := samplePlots()
	fp.proposals = []plots.Proposal{{ID: 1, AccountID: 3, PlotID: 10, PlotNumber: "115-01", OldPrice: 990000, NewPrice: 1000000, ProposedBy: "staff@example.com", Status: plots.ProposalPending}}
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, as(plotPost(url.Values{"action": {"confirm"}, "account": {"3"}, "project": {"1"}, "proposal": {"1"}}), "owner@example.com"))

	// Assert
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=confirmed") || fp.plots[0].PriceBaht != 1000000 {
		t.Fatalf("code %d price %d", rec.Code, fp.plots[0].PriceBaht)
	}
}

func TestPlots_DecideAnotherBusinessProposalChangesNothing(t *testing.T) {
	// Arrange: proposal 1 belongs to account 4.
	fp := samplePlots()
	fp.proposals = []plots.Proposal{{ID: 1, AccountID: 4, PlotID: 20, NewPrice: 1, ProposedBy: "x@example.com", Status: plots.ProposalPending}}
	mux := plotsEnv(t, fp)

	// Act
	rec := serve(mux, as(plotPost(url.Values{"action": {"confirm"}, "account": {"3"}, "project": {"1"}, "proposal": {"1"}}), "owner@example.com"))

	// Assert
	if rec.Code != http.StatusUnprocessableEntity || fp.plots[3].PriceBaht != 500000 || fp.proposals[0].Status != plots.ProposalPending {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestPlots_CSVPreviewSavesNothingThenImportAdds(t *testing.T) {
	// Arrange
	fp := samplePlots()
	mux := plotsEnv(t, fp)
	csv := "แปลง,เฟส,ขนาด,ราคา,สถานะ\n115-01,115,50,990000,ว่าง\n117-01,117,55,\"1,100,000\",\n117-02,117,abc,1,ว่าง\n"
	fields := map[string]string{"action": "preview", "account": "3", "project": "1"}

	// Act
	preview := serve(mux, plotUploadPost(t, fields, csv))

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
	rec := serve(mux, plotUploadPost(t, map[string]string{"action": "import", "account": "3", "project": "1", "csv": csv}, ""))

	// Assert: the store gets the valid rows; it leaves existing numbers alone.
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=imported") {
		t.Fatalf("import code %d", rec.Code)
	}
	if len(fp.imported) != 2 || fp.imported[1].Number != "117-01" || fp.imported[1].PriceBaht != 1100000 || fp.actors[0] != "admin password" {
		t.Fatalf("imported %+v", fp.imported)
	}
}

func TestPlots_ImportRefusals(t *testing.T) {
	big := "number,size,price\n" + strings.Repeat("9", plots.MaxImportBytes)
	cases := map[string]struct {
		fields map[string]string
		file   string
		want   string
	}{
		"no file":         {map[string]string{"action": "preview", "account": "3", "project": "1"}, "", "Choose a CSV file"},
		"missing columns": {map[string]string{"action": "preview", "account": "3", "project": "1"}, "plot,phase\n1,A\n", "Missing: size, price"},
		"too big":         {map[string]string{"action": "preview", "account": "3", "project": "1"}, big, "too large"},
		"not utf-8":       {map[string]string{"action": "preview", "account": "3", "project": "1"}, "number,size,price\n1,50,\xff\n", "not UTF-8"},
		"other business":  {map[string]string{"action": "import", "account": "3", "project": "2", "csv": "number,size,price\nZ,50,1\n"}, "", "no longer exists"},
		"preview other":   {map[string]string{"action": "preview", "account": "3", "project": "2"}, "number,size,price\nZ,50,1\n", "Choose the project"},
	}
	for name, c := range cases {
		// Arrange
		fp := samplePlots()
		mux := plotsEnv(t, fp)

		// Act
		rec := serve(mux, plotUploadPost(t, c.fields, c.file))

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: code %d writes %v, want %q", name, rec.Code, fp.writes, c.want)
		}
	}
}

func TestPlots_ChangesRefusedWithoutSignInOrFromAnotherSite(t *testing.T) {
	// Arrange
	fp := samplePlots()
	mux := plotsEnv(t, fp)
	form := url.Values{"action": {"status"}, "account": {"3"}, "project": {"1"}, "status": {"sold"}, "plot": {"10"}}
	noAuth := plotPost(form)
	noAuth.Header.Del("Authorization")
	wrongPw := plotPost(form)
	wrongPw.SetBasicAuth(Username, "wrong")
	crossSite := plotPost(form)
	crossSite.Header.Set("Sec-Fetch-Site", "cross-site")

	// Act
	codes := []int{serve(mux, noAuth).Code, serve(mux, wrongPw).Code, serve(mux, crossSite).Code}

	// Assert
	if codes[0] != http.StatusUnauthorized || codes[1] != http.StatusUnauthorized || codes[2] != http.StatusForbidden {
		t.Fatalf("codes %v", codes)
	}
	if len(fp.writes) != 0 || fp.plots[0].Status != plots.StatusAvailable {
		t.Fatal("a refused request changed a plot")
	}
}

func TestPlots_PageInThai(t *testing.T) {
	// Arrange
	mux := plotsEnv(t, samplePlots())
	r := gapGet("/admin/plots?account=3")
	r.Header.Set("Accept-Language", "th")

	// Act
	body := serve(mux, r).Body.String()

	// Assert
	for _, want := range []string{"แปลงและราคา · Pronto", "เปลี่ยนสถานะ", "จองแล้ว", "เฟส 115", "นำเข้าแปลงจากไฟล์ CSV"} {
		if !strings.Contains(body, want) {
			t.Errorf("Thai page lacks %q", want)
		}
	}
}

func TestPlots_Formatting(t *testing.T) {
	// Act and Assert
	if wholeBaht(1250000) != "฿1,250,000" || wholeBaht(0) != "฿0" {
		t.Fatalf("baht %q", wholeBaht(1250000))
	}
	if sqWah(52.5) != "52.5" || sqWah(60) != "60" {
		t.Fatal("size format")
	}
	if priceChange(1000000, 950000) != "-฿50,000 (-5.0%)" || priceChange(0, 5) != "+฿5" {
		t.Fatalf("change %q", priceChange(1000000, 950000))
	}
}

func TestPlots_SharedPasswordCannotProposeThenConfirmAsEmail(t *testing.T) {
	// Arrange: the bypass the reviewer found: propose with the shared
	// password, then confirm as an email user.
	fp := samplePlots()
	mux := plotsEnv(t, fp)

	// Act
	propose := serve(mux, plotPost(url.Values{"action": {"propose"}, "account": {"3"}, "project": {"1"}, "plot": {"10"}, "price": {"1"}}))
	page := serve(mux, gapGet("/admin/plots?account=3&project=1")).Body.String()

	// Assert
	if propose.Code != http.StatusUnprocessableEntity || len(fp.proposals) != 0 || fp.plots[0].PriceBaht != 990000 {
		t.Fatalf("code %d proposals %d", propose.Code, len(fp.proposals))
	}
	if strings.Contains(page, `value="propose"`) || !strings.Contains(page, "Price changes need someone signed in") {
		t.Fatal("price form still offered to the shared password")
	}
}

func TestPlots_OversizedBodiesAreRefused(t *testing.T) {
	big := strings.Repeat("9", maxPlotForm+1)
	cases := map[string]*http.Request{
		"body over the form limit": plotUploadPost(t, map[string]string{"action": "preview", "account": "3", "project": "1"}, "number,size,price\n"+big),
		"carried csv over limit":   plotUploadPost(t, map[string]string{"action": "import", "account": "3", "project": "1", "csv": strings.Repeat("9", plots.MaxImportBytes+1)}, ""),
	}
	for name, r := range cases {
		// Arrange
		fp := samplePlots()
		mux := plotsEnv(t, fp)

		// Act
		rec := serve(mux, r)

		// Assert
		if rec.Code != http.StatusUnprocessableEntity || len(fp.writes) != 0 || !strings.Contains(rec.Body.String(), "too large") {
			t.Errorf("%s: code %d writes %v", name, rec.Code, fp.writes)
		}
	}
}

func TestPlots_CrossSiteUploadsAreRefused(t *testing.T) {
	for _, action := range []string{"preview", "import"} {
		// Arrange
		fp := samplePlots()
		mux := plotsEnv(t, fp)
		r := plotUploadPost(t, map[string]string{"action": action, "account": "3", "project": "1", "csv": "number,size,price\nZ,50,1\n"}, "number,size,price\nZ,50,1\n")
		r.Header.Set("Sec-Fetch-Site", "cross-site")

		// Act
		rec := serve(mux, r)

		// Assert
		if rec.Code != http.StatusForbidden || len(fp.writes) != 0 {
			t.Errorf("%s: code %d writes %v", action, rec.Code, fp.writes)
		}
	}
}
