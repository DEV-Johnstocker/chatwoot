package admin

// The Plots & prices page (design "Pronto Inbox + Plots & Prices", stage 1):
// one project at a time, a summary bar that filters by status, phase chips,
// the plot table (cards on a phone), a bulk status change, price changes that
// a second person confirms, and the first load from the client's CSV file
// (upload, check, then import). The rules (one business's rows only, the
// two-person price rule) live in internal/plots; this page only calls them
// with the signed-in person as the actor. Issue: DEV-Johnstocker/chatwoot#1

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/plots"
)

// PlotBook is the plot store the page uses (plots.Postgres).
type PlotBook interface {
	Projects(ctx context.Context, acct int64) ([]plots.Project, error)
	AddProject(ctx context.Context, acct int64, name, location string) (plots.Project, error)
	Plots(ctx context.Context, acct, projectID int64) ([]plots.Plot, error)
	SetStatus(ctx context.Context, acct int64, ids []int64, st plots.Status, actor string) (int, error)
	Propose(ctx context.Context, acct, plotID, newPrice int64, note, actor string) (plots.Proposal, error)
	Confirm(ctx context.Context, acct, id int64, actor string) error
	Reject(ctx context.Context, acct, id int64, actor string) error
	Proposals(ctx context.Context, acct int64, st plots.ProposalStatus) ([]plots.Proposal, error)
	Import(ctx context.Context, acct, projectID int64, list []plots.Plot, actor string) (plots.ImportResult, error)
}

const (
	plotTimeout = 15 * time.Second
	// maxPlotForm bounds a plot form: the CSV file (or its text on the
	// import step) plus the other fields.
	maxPlotForm = plots.MaxImportBytes + 64<<10
	// maxPreviewProblems caps the bad rows listed; the count says the rest.
	maxPreviewProblems = 50
)

type plotStatusOption struct {
	Value plots.Status
	Label string
}

type plotStat struct {
	Status  plots.Status
	Label   string
	N       int
	URL     string
	Current bool
}

type plotChip struct {
	Label   string
	URL     string
	Current bool
}

type plotRow struct {
	ID          int64
	Number      string
	Phase       string
	Size        string
	Price       string
	PerWah      string
	Status      plots.Status
	StatusLabel string
	ChangedBy   string
	ChangedAt   string
	Waiting     string // proposed new price waiting for a second person
	// Open keeps the price form open with what was typed, after a refusal.
	Open      bool
	PriceText string
	NoteText  string
}

type proposalRow struct {
	ID     int64
	Number string
	Old    string
	New    string
	Change string // "+50,000 (+12.8%)"
	Note   string
	By     string
	At     string
	Mine   bool // proposed by the person viewing: they cannot confirm it
}

type previewRow struct {
	Line   int
	Number string
	Phase  string
	Size   string
	Price  string
	Status string
}

type previewProblem struct {
	Line   int
	Number string
	Reason string
}

// plotPreview is the checked CSV, before anything is saved.
type plotPreview struct {
	FileName  string
	CSV       string // carried to the import step, checked again there
	New       []previewRow
	Existing  []string // plot numbers the project already has
	Problems  []previewProblem
	MoreProbs int
}

type plotsData struct {
	Enabled    bool
	AccountID  int64
	Projects   []plots.Project
	Project    plots.Project // ID 0: none chosen or none yet
	Stats      []plotStat
	Total      int
	AllURL     string
	Phases     []plotChip
	Rows       []plotRow
	Filtered   bool
	Phase      string       // phase shown; "" all
	View       plots.Status // status shown; "" all
	Pending    []proposalRow
	Statuses   []plotStatusOption
	Me         string
	SharedPass bool // signed in with the shared admin password
	Done       string
	Error      string
	Preview    *plotPreview
	// Form values kept after a refused change.
	Form struct{ Name, Location string }
}

// plotFilter is the page's view: which project, phase and status.
type plotFilter struct {
	Project int64
	Phase   string
	Status  plots.Status
}

func (f plotFilter) url(acct int64) string {
	q := url.Values{"account": {strconv.FormatInt(acct, 10)}}
	if f.Project > 0 {
		q.Set("project", strconv.FormatInt(f.Project, 10))
	}
	if f.Phase != "" {
		q.Set("phase", f.Phase)
	}
	if f.Status != "" {
		q.Set("status", string(f.Status))
	}
	return "/admin/plots?" + q.Encode()
}

// readPlotFilter reads the view; statusKey is "status" in the address and
// "view" in a form, where "status" is the new status to set.
func readPlotFilter(q url.Values, statusKey string) plotFilter {
	f := plotFilter{Phase: strings.TrimSpace(q.Get("phase"))}
	f.Project, _ = strconv.ParseInt(q.Get("project"), 10, 64)
	if st, err := plots.ParseStatus(q.Get(statusKey)); err == nil {
		f.Status = st
	}
	return f
}

func (h *Handler) showPlots(w http.ResponseWriter, r *http.Request) {
	acct := accountParam(r.URL.Query().Get("account"))
	data := h.loadPlots(r, acct, readPlotFilter(r.URL.Query(), "status"))
	data.Done = plotDone(langOf(r), r.URL.Query())
	h.renderPage(w, r, http.StatusOK, "plots.html", data)
}

// plotDone is the line shown after a change went through.
func plotDone(lang string, q url.Values) string {
	n, _ := strconv.Atoi(q.Get("n"))
	switch q.Get("done") {
	case "project":
		return tr(lang, "Project added. Import its plots from a CSV file below.")
	case "status":
		return tr(lang, "Status changed for %d plots. The bot uses it from the next message.", n)
	case "proposed":
		return tr(lang, "Price change proposed. Someone else must confirm it; until then the bot quotes the current price.")
	case "confirmed":
		return tr(lang, "Price change confirmed. The bot quotes the new price from the next message.")
	case "rejected":
		return tr(lang, "Price change rejected. The price stays as it was.")
	case "imported":
		return tr(lang, "Imported %d plots.", n)
	}
	return ""
}

// loadPlots fills the page; a failed read only shows a message.
func (h *Handler) loadPlots(r *http.Request, acct int64, f plotFilter) plotsData {
	lang := langOf(r)
	me := actor(r)
	data := plotsData{Enabled: h.Plots != nil, AccountID: acct, Me: me, SharedPass: me == sharedActor}
	for _, st := range plots.Statuses {
		data.Statuses = append(data.Statuses, plotStatusOption{Value: st, Label: tr(lang, plotStatusLabel(st))})
	}
	if h.Plots == nil {
		return data
	}
	ctx, cancel := context.WithTimeout(r.Context(), plotTimeout)
	defer cancel()
	projects, err := h.Plots.Projects(ctx, acct)
	if err != nil {
		h.Logger.Error("list plot projects", "account_id", acct, "error", err)
		data.Error = tr(lang, "Could not read the plots. Check the database connection.")
		return data
	}
	data.Projects = projects
	if len(projects) == 0 {
		return data
	}
	data.Project = projects[0]
	for _, p := range projects {
		if p.ID == f.Project {
			data.Project = p
		}
	}
	f.Project = data.Project.ID
	list, err := h.Plots.Plots(ctx, acct, f.Project)
	if err != nil {
		h.Logger.Error("list plots", "account_id", acct, "error", err)
		data.Error = tr(lang, "Could not read the plots. Check the database connection.")
		return data
	}
	pending, err := h.Plots.Proposals(ctx, acct, plots.ProposalPending)
	if err != nil {
		h.Logger.Error("list price changes", "account_id", acct, "error", err)
		data.Error = tr(lang, "Could not read the plots. Check the database connection.")
	}
	h.fillPlots(lang, &data, f, list, pending)
	return data
}

// fillPlots builds the summary, chips, rows and waiting changes.
func (h *Handler) fillPlots(lang string, data *plotsData, f plotFilter, list []plots.Plot, pending []plots.Proposal) {
	acct := data.AccountID
	counts := map[plots.Status]int{}
	var phases []string
	seenPhase := map[string]bool{}
	inProject := map[int64]bool{}
	for _, p := range list {
		inProject[p.ID] = true
		if f.Phase == "" || p.Phase == f.Phase {
			counts[p.Status]++
		}
		if !seenPhase[p.Phase] {
			seenPhase[p.Phase] = true
			phases = append(phases, p.Phase)
		}
	}
	data.Total = len(list)
	data.AllURL = plotFilter{Project: f.Project, Phase: f.Phase}.url(acct)
	for _, st := range plots.Statuses {
		data.Stats = append(data.Stats, plotStat{Status: st, Label: tr(lang, plotStatusLabel(st)), N: counts[st],
			URL: plotFilter{Project: f.Project, Phase: f.Phase, Status: st}.url(acct), Current: f.Status == st})
	}
	if len(phases) > 1 || (len(phases) == 1 && phases[0] != "") {
		data.Phases = append(data.Phases, plotChip{Label: tr(lang, "All phases"), URL: plotFilter{Project: f.Project, Status: f.Status}.url(acct), Current: f.Phase == ""})
		for _, ph := range phases {
			label := ph
			if label == "" {
				continue // plots without a phase show under "All phases"
			}
			data.Phases = append(data.Phases, plotChip{Label: tr(lang, "Phase %s", label),
				URL: plotFilter{Project: f.Project, Phase: ph, Status: f.Status}.url(acct), Current: f.Phase == ph})
		}
	}
	waiting := map[int64]int64{}
	for _, pr := range pending {
		if !inProject[pr.PlotID] {
			continue
		}
		waiting[pr.PlotID] = pr.NewPrice
		data.Pending = append(data.Pending, proposalRow{ID: pr.ID, Number: pr.PlotNumber, Old: wholeBaht(pr.OldPrice), New: wholeBaht(pr.NewPrice),
			Change: priceChange(pr.OldPrice, pr.NewPrice), Note: pr.Note, By: pr.ProposedBy, At: h.stampIn(lang, pr.ProposedAt),
			Mine: strings.EqualFold(strings.TrimSpace(pr.ProposedBy), strings.TrimSpace(data.Me))})
	}
	data.Filtered = f.Phase != "" || f.Status != ""
	data.Phase, data.View = f.Phase, f.Status
	for _, p := range list {
		if (f.Phase != "" && p.Phase != f.Phase) || (f.Status != "" && p.Status != f.Status) {
			continue
		}
		row := plotRow{ID: p.ID, Number: p.Number, Phase: p.Phase, Size: sqWah(p.SizeSqWah), Price: wholeBaht(p.PriceBaht),
			PerWah: wholeBaht(p.PricePerSqWah()), Status: p.Status, StatusLabel: tr(lang, plotStatusLabel(p.Status)),
			ChangedBy: p.UpdatedBy, ChangedAt: h.stampIn(lang, p.UpdatedAt)}
		if np, ok := waiting[p.ID]; ok {
			row.Waiting = wholeBaht(np)
		}
		data.Rows = append(data.Rows, row)
	}
}

func plotStatusLabel(st plots.Status) string {
	switch st {
	case plots.StatusAvailable:
		return "Available"
	case plots.StatusReserved:
		return "Reserved"
	case plots.StatusSold:
		return "Sold"
	case plots.StatusNotForSale:
		return "Not for sale"
	}
	return string(st)
}

// wholeBaht writes a whole-baht price: ฿1,250,000.
func wholeBaht(n int64) string { return baht(n * 100) }

// sqWah writes a size without trailing zeros: 52.5, 60.
func sqWah(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// priceChange is the difference shown next to a proposal: "+50,000 (+12.8%)".
func priceChange(old, new int64) string {
	d := new - old
	sign := "+"
	if d < 0 {
		sign = "-"
		d = -d
	}
	s := sign + wholeBaht(d)
	if old > 0 {
		s += " (" + sign + strconv.FormatFloat(float64(d)*100/float64(old), 'f', 1, 64) + "%)"
	}
	return s
}

// submitPlots handles every change on the page; the account and project come
// from the form, and the store refuses another business's rows.
func (h *Handler) submitPlots(w http.ResponseWriter, r *http.Request) {
	if h.Plots == nil {
		http.Error(w, "plots disabled: set DATABASE_URL", http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPlotForm)
	if err := parsePlotForm(r); err != nil {
		h.plotsFailed(w, r, plotFilter{}, tr(langOf(r), "The file is too large or the form is broken. A plot file can be up to %d KB.", plots.MaxImportBytes>>10), nil)
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	acct, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("account")), 10, 64)
	if err != nil || acct < 1 {
		http.Error(w, "account must be a positive number", http.StatusBadRequest)
		return
	}
	f := readPlotFilter(r.Form, "view")
	ctx, cancel := context.WithTimeout(r.Context(), plotTimeout)
	defer cancel()
	switch r.FormValue("action") {
	case "add_project":
		h.plotAddProject(w, r.WithContext(ctx), acct)
	case "status":
		h.plotSetStatus(w, r.WithContext(ctx), acct, f)
	case "propose":
		h.plotPropose(w, r.WithContext(ctx), acct, f)
	case "confirm", "reject":
		h.plotDecide(w, r.WithContext(ctx), acct, f)
	case "preview":
		h.plotPreview(w, r.WithContext(ctx), acct, f)
	case "import":
		h.plotImport(w, r.WithContext(ctx), acct, f)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// parsePlotForm reads a plain or a multipart (file upload) form.
func parsePlotForm(r *http.Request) error {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return r.ParseMultipartForm(maxPlotForm)
	}
	return r.ParseForm()
}

func (h *Handler) plotDoneRedirect(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter, done string, n int) {
	u := f.url(acct) + "&done=" + done
	if n > 0 {
		u += "&n=" + strconv.Itoa(n)
	}
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// plotsFailed shows the page again with the error and the typed values.
func (h *Handler) plotsFailed(w http.ResponseWriter, r *http.Request, f plotFilter, msg string, keep func(*plotsData)) {
	acct := accountParam(r.FormValue("account"))
	data := h.loadPlots(r, acct, f)
	data.Error = msg
	if keep != nil {
		keep(&data)
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, "plots.html", data)
}

func (h *Handler) plotAddProject(w http.ResponseWriter, r *http.Request, acct int64) {
	name, loc := strings.TrimSpace(r.FormValue("name")), strings.TrimSpace(r.FormValue("location"))
	p, err := h.Plots.AddProject(r.Context(), acct, name, loc)
	if err != nil {
		h.Logger.Warn("add plot project failed", "account_id", acct, "error", err)
		h.plotsFailed(w, r, plotFilter{}, plotError(langOf(r), err), func(d *plotsData) { d.Form.Name, d.Form.Location = name, loc })
		return
	}
	h.record(r, acct, "plot project added", p.Name, nil)
	h.plotDoneRedirect(w, r, acct, plotFilter{Project: p.ID}, "project", 0)
}

func (h *Handler) plotSetStatus(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter) {
	lang := langOf(r)
	st, err := plots.ParseStatus(r.FormValue("status"))
	if err != nil {
		h.plotsFailed(w, r, f, tr(lang, "Choose the new status."), nil)
		return
	}
	var ids []int64
	for _, raw := range r.Form["plot"] {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id < 1 {
			http.Error(w, "plot must be a positive number", http.StatusBadRequest)
			return
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		h.plotsFailed(w, r, f, tr(lang, "Tick at least one plot first."), nil)
		return
	}
	n, err := h.Plots.SetStatus(r.Context(), acct, ids, st, actor(r))
	if err != nil {
		h.Logger.Warn("set plot status failed", "account_id", acct, "error", err)
		h.plotsFailed(w, r, f, plotError(lang, err), nil)
		return
	}
	h.record(r, acct, "plot status changed", strconv.Itoa(n)+" plots → "+string(st), nil)
	h.plotDoneRedirect(w, r, acct, f, "status", n)
}

func (h *Handler) plotPropose(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter) {
	lang := langOf(r)
	if actor(r) == sharedActor {
		// Both sides of a price change need a named person: a proposal made
		// with the shared password could be confirmed by the same person
		// signed in with their email.
		h.plotsFailed(w, r, f, tr(lang, "Price changes need someone signed in with their own email, not the shared admin password."), nil)
		return
	}
	rawPlot, rawPrice, note := r.FormValue("plot"), r.FormValue("price"), strings.TrimSpace(r.FormValue("note"))
	id, err := strconv.ParseInt(rawPlot, 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "plot must be a positive number", http.StatusBadRequest)
		return
	}
	keep := func(d *plotsData) {
		for i := range d.Rows {
			if d.Rows[i].ID == id {
				d.Rows[i].Open, d.Rows[i].PriceText, d.Rows[i].NoteText = true, rawPrice, note
			}
		}
	}
	price, err := plots.ParseBaht(rawPrice)
	if err != nil {
		h.plotsFailed(w, r, f, tr(lang, "Write the new price in whole baht, for example 1,250,000."), keep)
		return
	}
	pr, err := h.Plots.Propose(r.Context(), acct, id, price, note, actor(r))
	if err != nil {
		h.Logger.Warn("propose plot price failed", "account_id", acct, "error", err)
		h.plotsFailed(w, r, f, plotError(lang, err), keep)
		return
	}
	h.record(r, acct, "plot price proposed", "plot "+pr.PlotNumber, nil)
	h.plotDoneRedirect(w, r, acct, f, "proposed", 0)
}

func (h *Handler) plotDecide(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter) {
	id, err := strconv.ParseInt(r.FormValue("proposal"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "proposal must be a positive number", http.StatusBadRequest)
		return
	}
	action := r.FormValue("action")
	if action == "confirm" && actor(r) == sharedActor {
		// The shared password names no person, so it cannot be the second
		// person: someone could propose with their email and confirm with it.
		h.plotsFailed(w, r, f, tr(langOf(r), "Price changes need someone signed in with their own email, not the shared admin password."), nil)
		return
	}
	if action == "confirm" {
		err = h.Plots.Confirm(r.Context(), acct, id, actor(r))
	} else {
		err = h.Plots.Reject(r.Context(), acct, id, actor(r))
	}
	if err != nil {
		h.Logger.Warn("decide plot price failed", "account_id", acct, "action", action, "error", err)
		h.plotsFailed(w, r, f, plotError(langOf(r), err), nil)
		return
	}
	h.record(r, acct, "plot price "+action+"ed", "proposal "+strconv.FormatInt(id, 10), nil)
	h.plotDoneRedirect(w, r, acct, f, action+"ed", 0)
}

// plotUpload reads the CSV from the file field (preview) or the carried text
// (import).
func plotUpload(r *http.Request) (name string, data []byte, err error) {
	if text := r.FormValue("csv"); text != "" {
		if len(text) > plots.MaxImportBytes {
			return "", nil, plots.ErrCSVTooBig
		}
		return r.FormValue("filename"), []byte(text), nil
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		return "", nil, plots.ErrCSVEmpty
	}
	defer file.Close()
	data, err = io.ReadAll(io.LimitReader(file, plots.MaxImportBytes+1))
	if err != nil {
		return "", nil, plots.ErrCSVBroken
	}
	return hdr.Filename, data, nil
}

func (h *Handler) plotPreview(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter) {
	lang := langOf(r)
	name, raw, err := plotUpload(r)
	var sh plots.Sheet
	if err == nil {
		sh, err = plots.ParseCSV(raw)
	}
	if err != nil {
		h.plotsFailed(w, r, f, plotError(lang, err), nil)
		return
	}
	data := h.loadPlots(r, acct, f)
	if data.Project.ID == 0 || data.Project.ID != f.Project {
		h.plotsFailed(w, r, f, tr(lang, "Choose the project to import into."), nil)
		return
	}
	existing, _ := h.Plots.Plots(r.Context(), acct, data.Project.ID)
	have := map[string]bool{}
	for _, p := range existing {
		have[strings.ToLower(p.Number)] = true
	}
	pv := &plotPreview{FileName: shortName(name), CSV: string(raw)}
	for i, p := range sh.Plots {
		if have[strings.ToLower(p.Number)] {
			pv.Existing = append(pv.Existing, p.Number)
			continue
		}
		pv.New = append(pv.New, previewRow{Line: sh.Lines[i], Number: p.Number, Phase: p.Phase, Size: sqWah(p.SizeSqWah),
			Price: wholeBaht(p.PriceBaht), Status: tr(lang, plotStatusLabel(p.Status))})
	}
	for i, pb := range sh.Problems {
		if i == maxPreviewProblems {
			pv.MoreProbs = len(sh.Problems) - i
			break
		}
		pv.Problems = append(pv.Problems, previewProblem{Line: pb.Line, Number: pb.Number, Reason: rowProblem(lang, pb)})
	}
	data.Preview = pv
	h.renderPage(w, r, http.StatusOK, "plots.html", data)
}

func (h *Handler) plotImport(w http.ResponseWriter, r *http.Request, acct int64, f plotFilter) {
	lang := langOf(r)
	_, raw, err := plotUpload(r)
	var sh plots.Sheet
	if err == nil {
		sh, err = plots.ParseCSV(raw)
	}
	if err == nil && len(sh.Plots) == 0 {
		err = plots.ErrCSVEmpty
	}
	if err != nil {
		h.plotsFailed(w, r, f, plotError(lang, err), nil)
		return
	}
	res, err := h.Plots.Import(r.Context(), acct, f.Project, sh.Plots, actor(r))
	if err != nil {
		h.Logger.Warn("import plots failed", "account_id", acct, "error", err)
		h.plotsFailed(w, r, f, plotError(lang, err), nil)
		return
	}
	h.record(r, acct, "plots imported", strconv.Itoa(res.Added)+" added, "+strconv.Itoa(res.Existing)+" already there", nil)
	h.plotDoneRedirect(w, r, acct, plotFilter{Project: f.Project}, "imported", res.Added)
}

// shortName keeps a file name for the page: no folders, at most 80 runes.
func shortName(s string) string {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}

// rowProblem says why a CSV row is skipped.
func rowProblem(lang string, p plots.RowProblem) string {
	switch p.Problem {
	case plots.ProblemNumber:
		return tr(lang, "No plot number, or longer than 50 characters.")
	case plots.ProblemPhase:
		return tr(lang, "The phase is longer than 50 characters.")
	case plots.ProblemSize:
		return tr(lang, "Size “%s” is not a number of square wah above 0.", p.Value)
	case plots.ProblemPrice:
		return tr(lang, "Price “%s” is not a whole number of baht.", p.Value)
	case plots.ProblemStatus:
		return tr(lang, "Status “%s” is not one of: available, reserved, sold, not for sale.", p.Value)
	case plots.ProblemDuplicate:
		return tr(lang, "The same plot number is earlier in the file.")
	}
	return string(p.Problem)
}

// plotError is a message the person can act on.
func plotError(lang string, err error) string {
	var mc *plots.MissingColumnsError
	switch {
	case errors.As(err, &mc):
		return tr(lang, "The file needs a column for the plot number, the size in square wah and the price. Missing: %s.", strings.Join(mc.Columns, ", "))
	case errors.Is(err, plots.ErrCSVEmpty):
		return tr(lang, "Choose a CSV file with at least one plot.")
	case errors.Is(err, plots.ErrCSVTooBig):
		return tr(lang, "The file is too large or the form is broken. A plot file can be up to %d KB.", plots.MaxImportBytes>>10)
	case errors.Is(err, plots.ErrCSVTooMany):
		return tr(lang, "The file has more than %d plots. Split it by phase.", plots.MaxImportRows)
	case errors.Is(err, plots.ErrCSVEncoding):
		return tr(lang, "The file is not UTF-8 text. In Excel choose “CSV UTF-8”; in Google Sheets use File → Download → CSV.")
	case errors.Is(err, plots.ErrCSVBroken):
		return tr(lang, "The file could not be read as CSV. Save it again as CSV and try once more.")
	case errors.Is(err, plots.ErrOwnProposal):
		return tr(lang, "You proposed this price change, so someone else must confirm it.")
	case errors.Is(err, plots.ErrOpenProposal):
		return tr(lang, "This plot already has a price change waiting. Confirm or reject it first.")
	case errors.Is(err, plots.ErrStale):
		return tr(lang, "The price changed after this proposal was made, so it was closed. Propose again if it is still needed.")
	case errors.Is(err, plots.ErrDecided):
		return tr(lang, "Someone already decided this price change. Reload the page.")
	case errors.Is(err, plots.ErrDuplicate):
		return tr(lang, "A project with this name already exists.")
	case errors.Is(err, plots.ErrNotFound):
		return tr(lang, "That plot or project no longer exists. Reload the page.")
	case errors.Is(err, plots.ErrInvalid):
		return tr(lang, "Some values are not valid: %s.", strings.TrimPrefix(err.Error(), plots.ErrInvalid.Error()+": "))
	}
	return tr(lang, "Could not save the change. Try again.")
}
