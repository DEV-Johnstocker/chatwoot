package admin

// The Inventory & prices page (design "Pronto Inbox + Plots & Prices",
// stage 1, made generic for any business on 2026-12-11): one collection at a
// time (a land project, a car branch, a condo building), named in the
// business's own words; a summary bar that filters by status, group chips,
// the item table (cards on a phone), a bulk status change, price changes that
// a second person confirms, and the first load from the business's CSV file
// (upload, check, then import). The rules (one business's rows only, the
// two-person price rule) live in internal/inventory; this page only calls
// them with the signed-in person as the actor. Issue: DEV-Johnstocker/chatwoot#1

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
)

// InventoryBook is the inventory store the page uses (inventory.Postgres).
type InventoryBook interface {
	Collections(ctx context.Context, acct int64) ([]inventory.Collection, error)
	AddCollection(ctx context.Context, acct int64, c inventory.Collection) (inventory.Collection, error)
	UpdateCollection(ctx context.Context, acct int64, c inventory.Collection) (inventory.Collection, error)
	Items(ctx context.Context, acct, collectionID int64) ([]inventory.Item, error)
	SetStatus(ctx context.Context, acct int64, ids []int64, st inventory.Status, actor string) (int, error)
	Propose(ctx context.Context, acct, itemID, newPrice int64, note, actor string) (inventory.Proposal, error)
	Confirm(ctx context.Context, acct, id int64, actor string, checked bool) (inventory.Proposal, error)
	Reject(ctx context.Context, acct, id int64, actor string) error
	Withdraw(ctx context.Context, acct, id int64, actor string) error
	Rejections(ctx context.Context, acct int64, since time.Time) ([]inventory.Proposal, error)
	Proposals(ctx context.Context, acct int64, st inventory.ProposalStatus) ([]inventory.Proposal, error)
	Import(ctx context.Context, acct, collectionID int64, list []inventory.Item, actor string) (inventory.ImportResult, error)
}

const (
	invTimeout = 15 * time.Second
	// maxInvForm bounds a form: the CSV file (or its text on the import
	// step) plus the other fields.
	maxInvForm = inventory.MaxImportBytes + 64<<10
	// maxPreviewProblems caps the bad rows listed; the count says the rest.
	maxPreviewProblems = 50
	invPath            = "/admin/inventory"
	// importActor is stored for items loaded by a script, not by a person.
	importActor = "import"
	// rejectionShown is how long a rejected price stays on its item, so staff
	// who proposed it can see what became of it.
	rejectionShown = 14 * 24 * time.Hour
	// maxNamed is how many items a success message names one by one.
	maxNamed = 5
)

type invOption struct {
	Value    string
	Label    string
	Selected bool
}

type invStat struct {
	Status  inventory.Status
	Label   string
	N       int
	URL     string
	Current bool
}

type invChip struct {
	Label   string
	URL     string
	Current bool
}

type invRow struct {
	ID          int64
	Code        string
	Group       string
	Details     string // "Facing: North · Year: 2019"
	Size        string
	Price       string
	PerUnit     string
	Status      inventory.Status
	StatusLabel string
	ChangedBy   string
	ChangedAt   string
	Waiting     string // proposed new price waiting for a second person
	Rejected    string // "Proposed ฿2,900,000 was rejected (23 Dec)"
	Picked      bool   // ticked, after a refused status change
	// Open keeps the price form open with what was typed, after a refusal.
	Open      bool
	PriceText string
	NoteText  string
}

type proposalRow struct {
	ID     int64
	Label  string // "Plot A-01"
	Old    string
	New    string
	Change string // "Up ฿50,000 (12.8%)"
	Note   string
	By     string
	At     string
	Mine   bool // proposed by the person viewing: they cannot confirm it, only withdraw it
	Decide bool // the person viewing can confirm it
	Big    bool // a big change: confirming it needs the tick
	Warn   string
}

type previewRow struct {
	Line    int
	Code    string
	Group   string
	Size    string
	Price   string
	Status  string
	Details string
}

type previewProblem struct {
	Line   int
	Code   string
	Reason string
}

// invPreview is the checked CSV, before anything is saved.
type invPreview struct {
	FileName  string
	CSV       string // carried to the import step, checked again there
	New       []previewRow
	Existing  []string // codes the collection already has
	Problems  []previewProblem
	MoreProbs int
	Details   string // detail columns kept, joined
	Ignored   string // columns left out, joined
	Import    string // the import button: "Import 12 plots"
	Blocked   string // why this person cannot import here; the button is hidden
}

// invWords is every phrase on the page that names things in the current
// collection's words, already in the page's language.
type invWords struct {
	Item, Items, Count, Group string
	SizeHead, PerUnitHead     string
	HasSize, PerUnit          bool
	ByStatus, All, NoneYet    string
	NoneClient                string // NoneYet for someone who cannot import
	NoMatch, ShowAll          string
	ChangeTicked, TickHint    string
	ImportHead                string
	CSVNeed, CSVOptional      string
	CSVDetails                string
	NewToAdd, AlreadyIn       string
	ToAdd, NoNew, Back        string
	SettingsFor               string
}

type invForm struct {
	Name, Location, ItemLabel, GroupLabel string
	Kind                                  inventory.Kind
	Unit                                  string // a unit, or "default"
}

type invData struct {
	Enabled     bool
	AccountID   int64
	Collections []inventory.Collection
	Collection  inventory.Collection // ID 0: none chosen or none yet
	W           invWords
	Stats       []invStat
	Total       int
	AllURL      string
	Groups      []invChip
	HasGroups   bool
	HasDetails  bool
	Rows        []invRow
	Filtered    bool
	Group       string           // group shown; "" all
	View        inventory.Status // status shown; "" all
	Pending     []proposalRow
	Statuses    []option
	Kinds       []invKind
	Units       []option
	EditKinds   []invKind
	EditUnits   []option
	Me          string
	SharedPass  bool // signed in with the shared admin password
	ImportShut  bool // shared password, and the business already has items: it cannot import
	Done        string
	Error       string
	BarError    string // about the status change; shown in its bar
	PriceError  string // about a proposed price; shown in the item's open form
	Preview     *invPreview
	// Form values kept after a refused change.
	Form invForm
	Edit invForm
	// may says what the person viewing may do; see May.
	may func(action string) bool
	// items are all of the collection's, whatever the view shows.
	items []inventory.Item
}

// May reports whether the page offers the action (approutes.go).
func (d invData) May(action string) bool { return d.may(action) }

// invFilter is the page's view: which collection, group and status.
type invFilter struct {
	Collection int64
	Group      string
	Status     inventory.Status
}

func (f invFilter) url(acct int64) string {
	q := url.Values{"account": {strconv.FormatInt(acct, 10)}}
	if f.Collection > 0 {
		q.Set("collection", strconv.FormatInt(f.Collection, 10))
	}
	if f.Group != "" {
		q.Set("group", f.Group)
	}
	if f.Status != "" {
		q.Set("status", string(f.Status))
	}
	return invPath + "?" + q.Encode()
}

// readInvFilter reads the view; statusKey is "status" in the address and
// "view" in a form, where "status" is the new status to set.
func readInvFilter(q url.Values, statusKey string) invFilter {
	f := invFilter{Group: strings.TrimSpace(q.Get("group"))}
	f.Collection, _ = strconv.ParseInt(q.Get("collection"), 10, 64)
	if st, err := inventory.ParseStatus(q.Get(statusKey)); err == nil {
		f.Status = st
	}
	return f
}

func (h *Handler) showInventory(w http.ResponseWriter, r *http.Request) {
	if !inventoryAllowed(r, "view") {
		inventoryRefused(w, r)
		return
	}
	acct := accountParam(r.URL.Query().Get("account"))
	data := h.loadInventory(r, acct, readInvFilter(r.URL.Query(), "status"))
	data.Done = invDone(langOf(r), r.URL.Query(), data.Collection.Words(), data.items)
	h.renderPage(w, r, http.StatusOK, "inventory.html", data)
}

func inventoryRefused(w http.ResponseWriter, r *http.Request) {
	http.Error(w, tr(langOf(r), "Your role cannot do this."), http.StatusForbidden)
}

// inEN lower-cases a word in the middle of an English sentence; Thai has no
// case.
func inEN(lang, s string) string {
	if lang == langTH {
		return s
	}
	return strings.ToLower(s)
}

// statusDone names the items that now have a status. The address gives only ids
// and a count: the codes and the status come from the business's own items, and
// an id that is not among them, or does not have that status, is left out.
func statusDone(lang string, q url.Values, w inventory.Words, items []inventory.Item) string {
	st, err := inventory.ParseStatus(q.Get("to"))
	if err != nil {
		return ""
	}
	// We name at most maxNamed, so a longer list was not made by us.
	ids := strings.SplitN(q.Get("items"), ",", maxNamed+1)
	ids = ids[:min(len(ids), maxNamed)]
	var codes []string
	have := 0
	for _, it := range items {
		if it.Status != st {
			continue
		}
		have++
		if len(codes) < maxNamed && slices.Contains(ids, strconv.FormatInt(it.ID, 10)) {
			codes = append(codes, it.Code)
		}
	}
	if len(codes) == 0 {
		return ""
	}
	names := strings.Join(codes, ", ")
	n, _ := strconv.Atoi(q.Get("n"))
	if more := min(n, have) - maxNamed; len(codes) == maxNamed && more > 0 {
		names = tr(lang, "%s and %d more", names, more)
	}
	if len(codes) == 1 {
		return tr(lang, "%s is now %s. The bot uses it from the next message.", names, w.StatusLabel(st, lang))
	}
	return tr(lang, "%s are now %s. The bot uses it from the next message.", names, w.StatusLabel(st, lang))
}

// priceDone names the item whose price was confirmed, read like statusDone.
func priceDone(lang string, q url.Values, items []inventory.Item) string {
	for _, it := range items {
		if strconv.FormatInt(it.ID, 10) == q.Get("items") {
			return tr(lang, "%s is now %s. The bot quotes it from the next message.", it.Code, wholeBaht(it.PriceBaht))
		}
	}
	return ""
}

// invDone is the line shown after a change went through.
func invDone(lang string, q url.Values, w inventory.Words, items []inventory.Item) string {
	n, _ := strconv.Atoi(q.Get("n"))
	count := w.Item.Count(lang)
	switch q.Get("done") {
	case "collection":
		return tr(lang, "Added. Import its %s from a CSV file below.", inEN(lang, w.Item.Plural(lang)))
	case "settings":
		return tr(lang, "Settings saved.")
	case "status":
		return statusDone(lang, q, w, items)
	case "proposed":
		return tr(lang, "Price change proposed. Someone else must confirm it; until then the bot quotes the current price.")
	case "confirmed":
		return priceDone(lang, q, items)
	case "rejected":
		return tr(lang, "Price change rejected. The price stays as it was.")
	case "withdrawn":
		return tr(lang, "Price change withdrawn. The price stays as it was.")
	case "imported":
		return tr(lang, "Imported %d %s.", n, count)
	}
	return ""
}

// pageWords resolves the collection's words into the page's phrases.
func pageWords(lang string, c inventory.Collection) invWords {
	w := c.Words()
	item, items := w.Item.Name(lang), w.Item.Plural(lang)
	lower := inEN(lang, items)
	pw := invWords{
		Item: item, Items: items, Count: w.Item.Count(lang), Group: w.Group.In(lang),
		SizeHead: w.SizeHead.In(lang), HasSize: c.SizeUnit != inventory.UnitNone, PerUnit: w.PerUnit,
		ByStatus:     tr(lang, "%s by status", items),
		All:          tr(lang, "All %s", lower),
		NoneYet:      tr(lang, "No %s here yet. Import them from a CSV file below.", lower),
		NoneClient:   tr(lang, "No %s here yet. The Pronto team adds them.", lower),
		NoMatch:      tr(lang, "No %s match this filter.", lower),
		ShowAll:      tr(lang, "Show all %s", lower),
		ChangeTicked: tr(lang, "Change the ticked %s to", lower),
		TickHint:     tr(lang, "Tick %s in the table, then choose the new status. The bot uses it from the next message, and the change is kept with your name.", lower),
		ImportHead:   tr(lang, "Import %s from a CSV file", lower),
		CSVOptional:  tr(lang, "Optional: %s, and status (empty means available).", w.Group.In(lang)),
		CSVDetails:   tr(lang, "Any other column is kept as a detail of each %s, for example facing, year or colour, and the bot can quote it.", inEN(lang, item)),
		NewToAdd:     tr(lang, "new %s to add", lower),
		AlreadyIn:    tr(lang, "already here, left as they are"),
		ToAdd:        tr(lang, "%s to add", items),
		NoNew:        tr(lang, "No new %s to add from this file.", lower),
		Back:         tr(lang, "Back to the %s", lower),
		SettingsFor:  tr(lang, "Settings for %s", c.Name),
	}
	if w.PerUnit {
		pw.PerUnitHead = tr(lang, "Per %s", w.UnitShort.In(lang))
	}
	need := []string{codeColumn(lang, w)}
	if pw.HasSize {
		need = append(need, pw.SizeHead)
	}
	need = append(need, tr(lang, "Price (baht)"))
	pw.CSVNeed = tr(lang, "Required columns, with Thai or English names: %s.", strings.Join(need, ", "))
	return pw
}

// codeColumn names the code column: "Plot code", "รหัสแปลง".
func codeColumn(lang string, w inventory.Words) string {
	return tr(lang, "%s code", w.Item.Name(lang))
}

// invKind is one type a business can pick, with the words it brings, so
// the choice shows its effect before it is saved.
type invKind struct {
	Value     string
	Label     string
	Hint      string // "Plot, Phase · size in sq. wah"
	ItemWord  string // the type's word for one item, shown when no own word is set
	GroupWord string
	Selected  bool
}

func kindOptions(lang string, chosen inventory.Kind) []invKind {
	var out []invKind
	for _, k := range inventory.Kinds {
		w := inventory.Collection{Kind: k, SizeUnit: inventory.DefaultUnit(k)}.Words()
		item, group := w.Item.Name(lang), w.Group.In(lang)
		hint := tr(lang, "%s, %s · no size", item, group)
		if w.SizeHead.EN != "" {
			hint = tr(lang, "%s, %s · size in %s", item, group, inventory.UnitLabel(w.Unit).In(lang))
		}
		out = append(out, invKind{Value: string(k), Label: inventory.KindLabel(k).In(lang), Hint: hint,
			ItemWord: item, GroupWord: group, Selected: k == chosen})
	}
	return out
}

// unitOptions lists the units; withDefault adds "the kind's usual unit",
// chosen when chosen is "default".
func unitOptions(lang, chosen string, withDefault bool) []option {
	var out []option
	if withDefault {
		out = append(out, option{Value: "default", Label: tr(lang, "Usual for this type"), Selected: chosen == "default"})
	}
	for _, u := range inventory.Units {
		out = append(out, option{Value: string(u), Label: inventory.UnitLabel(u).In(lang), Selected: string(u) == chosen && chosen != "default"})
	}
	return out
}

// anyItems says whether the business has items in any collection; a read
// error counts as yes, so the import stays shut.
func (h *Handler) anyItems(ctx context.Context, acct int64, list []inventory.Collection) bool {
	for _, c := range list {
		items, err := h.Inventory.Items(ctx, acct, c.ID)
		if err != nil || len(items) > 0 {
			return true
		}
	}
	return false
}

// loadInventory fills the page; a failed read only shows a message.
func (h *Handler) loadInventory(r *http.Request, acct int64, f invFilter) invData {
	lang := langOf(r)
	me := actor(r)
	data := invData{Enabled: h.Inventory != nil, AccountID: acct, Me: me, SharedPass: me == sharedActor,
		may: func(action string) bool { return inventoryAllowed(r, action) }}
	unread := tr(lang, "Could not read the inventory. Check the database connection.")
	if _, ok := clientOf(r); ok {
		unread = tr(lang, "Something went wrong. Try again in a moment.")
	}
	data.Form = invForm{Kind: inventory.KindLand, Unit: "default"}
	data.Kinds, data.Units = kindOptions(lang, data.Form.Kind), unitOptions(lang, data.Form.Unit, true)
	data.W = pageWords(lang, data.Collection)
	if h.Inventory == nil {
		return data
	}
	ctx, cancel := context.WithTimeout(r.Context(), invTimeout)
	defer cancel()
	list, err := h.Inventory.Collections(ctx, acct)
	if err != nil {
		h.Logger.Error("list inventory collections", "account_id", acct, "error", err)
		data.Error = unread
		return data
	}
	data.Collections = list
	if len(list) == 0 {
		return data
	}
	if data.SharedPass {
		data.ImportShut = h.anyItems(ctx, acct, list)
	}
	data.Collection = list[0]
	for _, c := range list {
		if c.ID == f.Collection {
			data.Collection = c
		}
	}
	c := data.Collection
	f.Collection = c.ID
	data.W = pageWords(lang, c)
	data.Edit = invForm{Name: c.Name, Location: c.Location, ItemLabel: c.ItemLabel, GroupLabel: c.GroupLabel, Kind: c.Kind, Unit: string(c.SizeUnit)}
	data.EditKinds, data.EditUnits = kindOptions(lang, c.Kind), unitOptions(lang, string(c.SizeUnit), false)
	items, err := h.Inventory.Items(ctx, acct, c.ID)
	if err != nil {
		h.Logger.Error("list inventory items", "account_id", acct, "error", err)
		data.Error = unread
		return data
	}
	pending, err := h.Inventory.Proposals(ctx, acct, inventory.ProposalPending)
	if err != nil {
		h.Logger.Error("list price changes", "account_id", acct, "error", err)
		data.Error = unread
	}
	rejected, err := h.Inventory.Rejections(ctx, acct, time.Now().Add(-rejectionShown))
	if err != nil {
		h.Logger.Error("list rejected prices", "account_id", acct, "error", err)
		data.Error = unread
	}
	data.items = items
	h.fillInventory(lang, &data, f, items, pending, h.nameFor(ctx, r, acct, items, pending))
	for i, row := range data.Rows {
		for _, pr := range rejected {
			if pr.ItemID == row.ID && row.Waiting == "" {
				data.Rows[i].Rejected = tr(lang, "Proposed %s was rejected (%s)", wholeBaht(pr.NewPrice), h.dayMonthIn(lang, pr.DecidedAt))
			}
		}
	}
	return data
}

// nameFor says how the page writes who changed or proposed something. The team
// sees what is stored. A client sees the email of a client person only: anyone
// else, known to us or not, is "Pronto team", so an email of ours never
// reaches their browser. When we cannot tell, the name is left out. Items
// loaded by a script name no person.
func (h *Handler) nameFor(ctx context.Context, r *http.Request, acct int64, items []inventory.Item, pending []inventory.Proposal) func(string) string {
	imported := tr(langOf(r), "Imported from file")
	if _, ok := clientOf(r); !ok {
		return func(name string) string {
			if name == importActor {
				return imported
			}
			return name
		}
	}
	key := func(name string) string { return strings.ToLower(strings.TrimSpace(name)) }
	seen := map[string]bool{}
	for _, it := range items {
		seen[key(it.UpdatedBy)] = true
	}
	for _, pr := range pending {
		seen[key(pr.ProposedBy)] = true
	}
	clients, err := h.People.Store.ClientEmails(ctx, slices.Collect(maps.Keys(seen)))
	if err != nil {
		h.Logger.Error("inventory: names not read", "account_id", acct, "error", err)
		return func(name string) string {
			if name == importActor {
				return imported
			}
			return ""
		}
	}
	team := tr(langOf(r), "Pronto team")
	return func(name string) string {
		if name == importActor {
			return imported
		}
		if name == "" || slices.Contains(clients, key(name)) {
			return name
		}
		return team
	}
}

// detailLine joins an item's details for the table: "Facing: North · Year: 2019".
func detailLine(ds []inventory.Detail) string {
	parts := make([]string, 0, len(ds))
	for _, d := range ds {
		parts = append(parts, d.Name+": "+d.Value)
	}
	return strings.Join(parts, " · ")
}

// fillInventory builds the summary, chips, rows and waiting changes.
func (h *Handler) fillInventory(lang string, data *invData, f invFilter, list []inventory.Item, pending []inventory.Proposal, name func(string) string) {
	acct := data.AccountID
	words := data.Collection.Words()
	counts := map[inventory.Status]int{}
	var groups []string
	seenGroup := map[string]bool{}
	inCollection := map[int64]bool{}
	for _, it := range list {
		inCollection[it.ID] = true
		if f.Group == "" || it.Group == f.Group {
			counts[it.Status]++
		}
		if !seenGroup[it.Group] {
			seenGroup[it.Group] = true
			groups = append(groups, it.Group)
		}
		data.HasGroups = data.HasGroups || it.Group != ""
		data.HasDetails = data.HasDetails || len(it.Details) > 0
	}
	data.Total = len(list)
	data.AllURL = invFilter{Collection: f.Collection, Group: f.Group}.url(acct)
	for _, st := range inventory.Statuses {
		label := words.StatusLabel(st, lang)
		data.Statuses = append(data.Statuses, option{Value: string(st), Label: label})
		data.Stats = append(data.Stats, invStat{Status: st, Label: label, N: counts[st],
			URL: invFilter{Collection: f.Collection, Group: f.Group, Status: st}.url(acct), Current: f.Status == st})
	}
	if data.HasGroups {
		data.Groups = append(data.Groups, invChip{Label: tr(lang, "All"), URL: invFilter{Collection: f.Collection, Status: f.Status}.url(acct), Current: f.Group == ""})
		for _, g := range groups {
			if g == "" {
				continue // items without a group show under "All"
			}
			data.Groups = append(data.Groups, invChip{Label: words.Group.In(lang) + " " + g,
				URL: invFilter{Collection: f.Collection, Group: g, Status: f.Status}.url(acct), Current: f.Group == g})
		}
	}
	waiting := map[int64]int64{}
	for _, pr := range pending {
		if !inCollection[pr.ItemID] {
			continue
		}
		waiting[pr.ItemID] = pr.NewPrice
		row := proposalRow{ID: pr.ID, Label: words.Item.Name(lang) + " " + pr.ItemCode,
			Old: wholeBaht(pr.OldPrice), New: wholeBaht(pr.NewPrice), Change: priceChange(lang, pr.OldPrice, pr.NewPrice), Note: pr.Note,
			By: name(pr.ProposedBy), At: h.stampIn(lang, pr.ProposedAt),
			Mine: strings.EqualFold(strings.TrimSpace(pr.ProposedBy), strings.TrimSpace(data.Me))}
		row.Decide = data.May("confirm") && !row.Mine && !data.SharedPass
		row.Warn, row.Big = priceWarning(lang, pr.OldPrice, pr.NewPrice, row.Decide)
		data.Pending = append(data.Pending, row)
	}
	data.Filtered = f.Group != "" || f.Status != ""
	data.Group, data.View = f.Group, f.Status
	for _, it := range list {
		if (f.Group != "" && it.Group != f.Group) || (f.Status != "" && it.Status != f.Status) {
			continue
		}
		row := invRow{ID: it.ID, Code: it.Code, Group: it.Group, Details: detailLine(it.Details), Price: wholeBaht(it.PriceBaht),
			Status: it.Status, StatusLabel: words.StatusLabel(it.Status, lang), ChangedBy: name(it.UpdatedBy), ChangedAt: h.stampIn(lang, it.UpdatedAt)}
		if it.Size > 0 {
			row.Size = sizeText(it.Size)
		}
		if words.PerUnit && it.Size > 0 {
			row.PerUnit = wholeBaht(it.PricePerUnit())
		}
		if np, ok := waiting[it.ID]; ok {
			row.Waiting = wholeBaht(np)
		}
		data.Rows = append(data.Rows, row)
	}
}

// wholeBaht writes a whole-baht price: ฿1,250,000.
func wholeBaht(n int64) string { return baht(n * 100) }

// sizeText writes a size with thousands separators and no trailing zeros:
// 52.5, 60, 85,000.
func sizeText(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, r := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if frac != "" {
		b.WriteString("." + frac)
	}
	return b.String()
}

// priceChange is the difference shown next to a proposal, in words so that a
// minus sign cannot be missed: "Down ฿90,000 (3.0%)".
func priceChange(lang string, old, new int64) string {
	d, way := new-old, tr(lang, "Up")
	if d < 0 {
		d, way = -d, tr(lang, "Down")
	}
	s := way + " " + wholeBaht(d)
	if old > 0 {
		s += " (" + strconv.FormatFloat(float64(d)*100/float64(old), 'f', 1, 64) + "%)"
	}
	return s
}

// priceWarning is the line for a big price change, "" and false for any other.
// decides says the reader can confirm it.
func priceWarning(lang string, old, new int64, decides bool) (string, bool) {
	percent, up, big := inventory.PriceMove(old, new)
	switch {
	case !big:
		return "", false
	case old == 0 && decides:
		return tr(lang, "The current price is ฿0. Check the new price before you confirm."), true
	case old == 0:
		return tr(lang, "The current price is ฿0. Check the new price."), true
	case up && decides:
		return tr(lang, "The new price is %d%% higher. Check the zeros before you confirm.", percent), true
	case up:
		return tr(lang, "The new price is %d%% higher. Check the zeros.", percent), true
	case decides:
		return tr(lang, "The new price is %d%% lower. Check the zeros before you confirm.", percent), true
	}
	return tr(lang, "The new price is %d%% lower. Check the zeros.", percent), true
}

// submitInventory handles every change on the page; the account and
// collection come from the form, and the store refuses another business's rows.
func (h *Handler) submitInventory(w http.ResponseWriter, r *http.Request) {
	if h.Inventory == nil {
		msg := "inventory disabled: set DATABASE_URL"
		if _, ok := clientOf(r); ok { // a client is not told how we are set up
			msg = tr(langOf(r), "Something went wrong. Try again in a moment.")
		}
		http.Error(w, msg, http.StatusServiceUnavailable)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxInvForm)
	if err := parseInvForm(r); err != nil {
		h.invFailed(w, r, invFilter{}, tr(langOf(r), "The file is too large or the form is broken. A file can be up to %d KB.", inventory.MaxImportBytes>>10), nil)
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}
	if !inventoryAllowed(r, r.FormValue("action")) {
		inventoryRefused(w, r)
		return
	}
	acct, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("account")), 10, 64)
	if err != nil || acct < 1 {
		http.Error(w, "account must be a positive number", http.StatusBadRequest)
		return
	}
	f := readInvFilter(r.Form, "view")
	ctx, cancel := context.WithTimeout(r.Context(), invTimeout)
	defer cancel()
	r = r.WithContext(ctx)
	switch r.FormValue("action") {
	case "add_collection":
		h.invAddCollection(w, r, acct)
	case "edit_collection":
		h.invEditCollection(w, r, acct, f)
	case "status":
		h.invSetStatus(w, r, acct, f)
	case "propose":
		h.invPropose(w, r, acct, f)
	case "confirm", "reject", "withdraw":
		h.invDecide(w, r, acct, f)
	case "preview":
		h.invPreview(w, r, acct, f)
	case "import":
		h.invImport(w, r, acct, f)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// parseInvForm reads a plain or a multipart (file upload) form.
func parseInvForm(r *http.Request) error {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return r.ParseMultipartForm(maxInvForm)
	}
	return r.ParseForm()
}

// invDoneRedirect opens the page again after a change. more are extra address
// values in pairs; they hold ids and counts only (see statusDone).
func (h *Handler) invDoneRedirect(w http.ResponseWriter, r *http.Request, acct int64, f invFilter, done string, more ...string) {
	q := url.Values{"done": {done}}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	http.Redirect(w, r, f.url(acct)+"&"+q.Encode(), http.StatusSeeOther)
}

// invFailed shows the page again with the error and the typed values.
func (h *Handler) invFailed(w http.ResponseWriter, r *http.Request, f invFilter, msg string, keep func(*invData)) {
	acct := accountParam(r.FormValue("account"))
	data := h.loadInventory(r, acct, f)
	data.Error = msg
	if keep != nil {
		keep(&data)
	}
	h.renderPage(w, r, http.StatusUnprocessableEntity, "inventory.html", data)
}

// readCollectionForm reads the add and settings forms. A unit of "default"
// is the kind's usual unit.
func readCollectionForm(r *http.Request) (inventory.Collection, invForm) {
	form := invForm{
		Name: strings.TrimSpace(r.FormValue("name")), Location: strings.TrimSpace(r.FormValue("location")),
		ItemLabel: strings.TrimSpace(r.FormValue("item_label")), GroupLabel: strings.TrimSpace(r.FormValue("group_label")),
		Kind: inventory.Kind(r.FormValue("kind")), Unit: r.FormValue("unit"),
	}
	c := inventory.Collection{Name: form.Name, Location: form.Location, Kind: form.Kind,
		ItemLabel: form.ItemLabel, GroupLabel: form.GroupLabel, SizeUnit: inventory.Unit(form.Unit)}
	if form.Unit == "default" {
		c.SizeUnit = inventory.DefaultUnit(form.Kind)
	}
	return c, form
}

func (h *Handler) invAddCollection(w http.ResponseWriter, r *http.Request, acct int64) {
	lang := langOf(r)
	in, form := readCollectionForm(r)
	c, err := h.Inventory.AddCollection(r.Context(), acct, in)
	if err != nil {
		h.Logger.Warn("add inventory collection failed", "account_id", acct, "error", err)
		h.invFailed(w, r, invFilter{}, invError(lang, inventory.Words{}, err), func(d *invData) {
			d.Form = form
			d.Kinds, d.Units = kindOptions(lang, form.Kind), unitOptions(lang, form.Unit, true)
		})
		return
	}
	h.record(r, acct, "inventory collection added", c.Name+" ("+string(c.Kind)+")", nil)
	h.invDoneRedirect(w, r, acct, invFilter{Collection: c.ID}, "collection")
}

func (h *Handler) invEditCollection(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	lang := langOf(r)
	in, form := readCollectionForm(r)
	in.ID = f.Collection
	c, err := h.Inventory.UpdateCollection(r.Context(), acct, in)
	if err != nil {
		h.Logger.Warn("edit inventory collection failed", "account_id", acct, "error", err)
		h.invFailed(w, r, f, invError(lang, inventory.Words{}, err), func(d *invData) {
			d.Edit = form
			d.EditKinds, d.EditUnits = kindOptions(lang, form.Kind), unitOptions(lang, form.Unit, false)
		})
		return
	}
	h.record(r, acct, "inventory collection changed", c.Name+" ("+string(c.Kind)+")", nil)
	h.invDoneRedirect(w, r, acct, invFilter{Collection: c.ID}, "settings")
}

// itemIDs reads the ticked item ids; ok is false for a malformed id.
func itemIDs(raw []string) (ids []int64, ok bool) {
	for _, s := range raw {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id < 1 {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

// formWords are the words of the collection a form names, for its messages.
func (h *Handler) formWords(r *http.Request, acct int64, f invFilter) inventory.Words {
	list, err := h.Inventory.Collections(r.Context(), acct)
	if err != nil {
		return inventory.Collection{}.Words()
	}
	for _, c := range list {
		if c.ID == f.Collection {
			return c.Words()
		}
	}
	return inventory.Collection{}.Words()
}

func (h *Handler) invSetStatus(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	lang := langOf(r)
	words := h.formWords(r, acct, f)
	ids, ok := itemIDs(r.Form["item"])
	if !ok {
		http.Error(w, "item must be a positive number", http.StatusBadRequest)
		return
	}
	st, err := inventory.ParseStatus(r.FormValue("status"))
	// A refusal is said in the bar, next to the button that was pressed, with
	// the choice and the ticks kept.
	refuse := func(msg string) {
		h.invFailed(w, r, f, msg, func(d *invData) {
			if len(d.Rows) == 0 {
				return // no bar on the page: the message stays at the top
			}
			d.Error, d.BarError = "", msg
			for i := range d.Statuses {
				d.Statuses[i].Selected = d.Statuses[i].Value == string(st)
			}
			for i := range d.Rows {
				d.Rows[i].Picked = slices.Contains(ids, d.Rows[i].ID)
			}
		})
	}
	if err != nil {
		refuse(tr(lang, "Choose the new status."))
		return
	}
	if len(ids) == 0 {
		refuse(tr(lang, "Tick at least one %s first.", inEN(lang, words.Item.Name(lang))))
		return
	}
	n, err := h.Inventory.SetStatus(r.Context(), acct, ids, st, actor(r))
	if err != nil {
		h.Logger.Warn("set item status failed", "account_id", acct, "error", err)
		refuse(invError(lang, words, err))
		return
	}
	h.record(r, acct, "inventory status changed", strconv.Itoa(n)+" items → "+string(st), nil)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var named []string
	for _, id := range ids[:min(len(ids), maxNamed)] {
		named = append(named, strconv.FormatInt(id, 10))
	}
	h.invDoneRedirect(w, r, acct, f, "status", "to", string(st), "items", strings.Join(named, ","), "n", strconv.Itoa(len(ids)))
}

func (h *Handler) invPropose(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	lang := langOf(r)
	if actor(r) == sharedActor {
		// Both sides of a price change need a named person: a proposal made
		// with the shared password could be confirmed by the same person
		// signed in with their email.
		h.invFailed(w, r, f, tr(lang, "Price changes need someone signed in with their own email, not the shared admin password."), nil)
		return
	}
	rawItem, rawPrice, note := r.FormValue("item"), r.FormValue("price"), strings.TrimSpace(r.FormValue("note"))
	id, err := strconv.ParseInt(rawItem, 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "item must be a positive number", http.StatusBadRequest)
		return
	}
	keep := func(d *invData) {
		for i := range d.Rows {
			// A row without a form (a price is waiting) leaves the message at the top.
			if d.Rows[i].ID == id && d.Rows[i].Waiting == "" {
				d.Error, d.PriceError = "", d.Error
				d.Rows[i].Open, d.Rows[i].PriceText, d.Rows[i].NoteText = true, rawPrice, note
			}
		}
	}
	price, err := inventory.ParseBaht(rawPrice)
	if err != nil {
		h.invFailed(w, r, f, tr(lang, "Write the new price in whole baht, for example 1,250,000."), keep)
		return
	}
	pr, err := h.Inventory.Propose(r.Context(), acct, id, price, note, actor(r))
	if err != nil {
		h.Logger.Warn("propose price failed", "account_id", acct, "error", err)
		h.invFailed(w, r, f, invError(lang, h.formWords(r, acct, f), err), keep)
		return
	}
	h.record(r, acct, "inventory price proposed", "item "+pr.ItemCode, nil)
	h.invDoneRedirect(w, r, acct, f, "proposed")
}

func (h *Handler) invDecide(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	id, err := strconv.ParseInt(r.FormValue("proposal"), 10, 64)
	if err != nil || id < 1 {
		http.Error(w, "proposal must be a positive number", http.StatusBadRequest)
		return
	}
	action := r.FormValue("action")
	if action != "reject" && actor(r) == sharedActor {
		// The shared password names no person, so it cannot be the second
		// person: someone could propose with their email and confirm with it.
		// Nor can it be the person who proposed.
		h.invFailed(w, r, f, tr(langOf(r), "Price changes need someone signed in with their own email, not the shared admin password."), nil)
		return
	}
	var done string
	var more []string
	switch action {
	case "confirm":
		done = "confirmed"
		var pr inventory.Proposal
		pr, err = h.Inventory.Confirm(r.Context(), acct, id, actor(r), r.FormValue("checked") == "1")
		more = []string{"items", strconv.FormatInt(pr.ItemID, 10)}
	case "withdraw":
		done, err = "withdrawn", h.Inventory.Withdraw(r.Context(), acct, id, actor(r))
	default:
		done, err = "rejected", h.Inventory.Reject(r.Context(), acct, id, actor(r))
	}
	if err != nil {
		h.Logger.Warn("decide price failed", "account_id", acct, "action", action, "error", err)
		h.invFailed(w, r, f, invError(langOf(r), h.formWords(r, acct, f), err), nil)
		return
	}
	h.record(r, acct, "inventory price "+done, "proposal "+strconv.FormatInt(id, 10), nil)
	h.invDoneRedirect(w, r, acct, f, done, more...)
}

// invUpload reads the CSV from the file field (preview) or the carried text
// (import).
func invUpload(r *http.Request) (name string, data []byte, err error) {
	if text := r.FormValue("csv"); text != "" {
		// Browsers send textarea line breaks as CRLF; undo that so a file
		// that passed the preview is not refused as too large.
		text = strings.ReplaceAll(text, "\r\n", "\n")
		if len(text) > inventory.MaxImportBytes {
			return "", nil, inventory.ErrCSVTooBig
		}
		return r.FormValue("filename"), []byte(text), nil
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		return "", nil, inventory.ErrCSVEmpty
	}
	defer file.Close()
	data, err = io.ReadAll(io.LimitReader(file, inventory.MaxImportBytes+1))
	if err != nil {
		return "", nil, inventory.ErrCSVBroken
	}
	return hdr.Filename, data, nil
}

// invSheet loads the page for the form's collection and checks the uploaded
// file against it.
func (h *Handler) invSheet(r *http.Request, acct int64, f invFilter) (invData, string, []byte, inventory.Sheet, error) {
	lang := langOf(r)
	data := h.loadInventory(r, acct, f)
	if data.Collection.ID == 0 || data.Collection.ID != f.Collection {
		return data, "", nil, inventory.Sheet{}, errors.New(tr(lang, "Choose where to import into."))
	}
	name, raw, err := invUpload(r)
	if err != nil {
		return data, "", nil, inventory.Sheet{}, errors.New(invError(lang, data.Collection.Words(), err))
	}
	sh, err := inventory.ParseCSV(raw, data.Collection)
	if err != nil {
		return data, "", nil, inventory.Sheet{}, errors.New(invError(lang, data.Collection.Words(), err))
	}
	return data, name, raw, sh, nil
}

func (h *Handler) invPreview(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	lang := langOf(r)
	data, name, raw, sh, err := h.invSheet(r, acct, f)
	if err != nil {
		h.invFailed(w, r, f, err.Error(), nil)
		return
	}
	words := data.Collection.Words()
	existing, _ := h.Inventory.Items(r.Context(), acct, data.Collection.ID)
	have := map[string]bool{}
	for _, it := range existing {
		have[strings.ToLower(it.Code)] = true
	}
	pv := &invPreview{FileName: shortName(name), CSV: string(raw), Details: strings.Join(sh.Details, ", "), Ignored: strings.Join(sh.Ignored, ", ")}
	for i, it := range sh.Items {
		if have[strings.ToLower(it.Code)] {
			pv.Existing = append(pv.Existing, it.Code)
			continue
		}
		row := previewRow{Line: sh.Lines[i], Code: it.Code, Group: it.Group, Price: wholeBaht(it.PriceBaht),
			Status: words.StatusLabel(it.Status, lang), Details: detailLine(it.Details)}
		if it.Size > 0 {
			row.Size = sizeText(it.Size)
		}
		pv.New = append(pv.New, row)
	}
	for i, pb := range sh.Problems {
		if i == maxPreviewProblems {
			pv.MoreProbs = len(sh.Problems) - i
			break
		}
		pv.Problems = append(pv.Problems, previewProblem{Line: pb.Line, Code: pb.Code, Reason: rowProblem(lang, words, pb)})
	}
	pv.Import = tr(lang, "Import %d %s", len(pv.New), words.Item.Count(lang))
	if data.ImportShut {
		pv.Blocked = invError(lang, words, inventory.ErrNoPerson)
	}
	data.Preview = pv
	h.renderPage(w, r, http.StatusOK, "inventory.html", data)
}

func (h *Handler) invImport(w http.ResponseWriter, r *http.Request, acct int64, f invFilter) {
	lang := langOf(r)
	data, _, _, sh, err := h.invSheet(r, acct, f)
	if err == nil && len(sh.Items) == 0 {
		err = errors.New(invError(lang, data.Collection.Words(), inventory.ErrCSVEmpty))
	}
	if err != nil {
		h.invFailed(w, r, f, err.Error(), nil)
		return
	}
	res, err := h.Inventory.Import(r.Context(), acct, f.Collection, sh.Items, actor(r))
	if err != nil {
		h.Logger.Warn("import items failed", "account_id", acct, "error", err)
		h.invFailed(w, r, f, invError(lang, data.Collection.Words(), err), nil)
		return
	}
	h.record(r, acct, "inventory imported", strconv.Itoa(res.Added)+" added, "+strconv.Itoa(res.Existing)+" already there", nil)
	h.invDoneRedirect(w, r, acct, invFilter{Collection: f.Collection}, "imported", "n", strconv.Itoa(res.Added))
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
func rowProblem(lang string, w inventory.Words, p inventory.RowProblem) string {
	switch p.Problem {
	case inventory.ProblemCode:
		return tr(lang, "No %s, or longer than 50 characters.", inEN(lang, codeColumn(lang, w)))
	case inventory.ProblemGroup:
		return tr(lang, "The %s is longer than 50 characters.", inEN(lang, w.Group.In(lang)))
	case inventory.ProblemSize:
		if p.Value == "" {
			return tr(lang, "The size is empty.")
		}
		return tr(lang, "Size “%s” is not a number above 0.", p.Value)
	case inventory.ProblemPrice:
		return tr(lang, "Price “%s” is not a whole number of baht.", p.Value)
	case inventory.ProblemStatus:
		return tr(lang, "Status “%s” is not one of: available, reserved, sold, not for sale.", p.Value)
	case inventory.ProblemDetail:
		return tr(lang, "“%s” is longer than %d characters.", p.Column, inventory.MaxDetailText)
	case inventory.ProblemDuplicate:
		return tr(lang, "The same code is earlier in the file.")
	}
	return string(p.Problem)
}

// missingColumns names the columns a file lacks, in the collection's words.
func missingColumns(lang string, w inventory.Words, cols []string) string {
	names := make([]string, 0, len(cols))
	for _, c := range cols {
		switch c {
		case "code":
			names = append(names, codeColumn(lang, w))
		case "size":
			names = append(names, w.SizeHead.In(lang))
		case "price":
			names = append(names, tr(lang, "Price (baht)"))
		}
	}
	return strings.Join(names, ", ")
}

// fieldName is what the page calls a field the store refused; "" for one
// nobody fills in here.
func fieldName(lang string, f inventory.Field) string {
	switch f {
	case inventory.FieldName:
		return tr(lang, "Name")
	case inventory.FieldLocation:
		return tr(lang, "Location")
	case inventory.FieldItemLabel:
		return tr(lang, "Your word for one item")
	case inventory.FieldGroupLabel:
		return tr(lang, "Your word for a group")
	case inventory.FieldNote:
		return tr(lang, "Reason")
	}
	return ""
}

// invError is a message the person can act on.
func invError(lang string, w inventory.Words, err error) string {
	item := inEN(lang, w.Item.Name(lang))
	var mc *inventory.MissingColumnsError
	switch {
	case errors.As(err, &mc):
		return tr(lang, "The file is missing a column for: %s.", missingColumns(lang, w, mc.Columns))
	case errors.Is(err, inventory.ErrCSVEmpty):
		return tr(lang, "Choose a CSV file with at least one row.")
	case errors.Is(err, inventory.ErrCSVTooBig):
		return tr(lang, "The file is too large or the form is broken. A file can be up to %d KB.", inventory.MaxImportBytes>>10)
	case errors.Is(err, inventory.ErrCSVTooMany):
		return tr(lang, "The file has more than %d rows. Split it into smaller files.", inventory.MaxImportRows)
	case errors.Is(err, inventory.ErrCSVEncoding):
		return tr(lang, "The file is not UTF-8 text. In Excel choose “CSV UTF-8”; in Google Sheets use File → Download → CSV.")
	case errors.Is(err, inventory.ErrCSVBroken):
		return tr(lang, "The file could not be read as CSV. Save it again as CSV and try once more.")
	case errors.Is(err, inventory.ErrNoPerson):
		return tr(lang, "Adding %s once the business has items needs someone signed in with their own email, not the shared admin password. Only the very first import may use it.", inEN(lang, w.Item.Plural(lang)))
	case errors.Is(err, inventory.ErrOwnProposal):
		return tr(lang, "You proposed this price change, so someone else must confirm it.")
	case errors.Is(err, inventory.ErrNotYours):
		return tr(lang, "Only the person who proposed this price change can withdraw it.")
	case errors.Is(err, inventory.ErrOpenProposal):
		return tr(lang, "This %s already has a price change waiting. It must be decided or withdrawn first.", item)
	case errors.Is(err, inventory.ErrCheckPrice):
		return tr(lang, "Nothing changed yet: the new price is %d%% or more away from the current one. Check the zeros, tick “I checked the price”, then confirm.", inventory.BigChangePercent)
	case errors.Is(err, inventory.ErrSamePrice):
		return tr(lang, "The new price is the same as the current one. Enter a different price.")
	case errors.Is(err, inventory.ErrUnitLocked):
		return tr(lang, "The size unit can change only before any items are added.")
	case errors.Is(err, inventory.ErrFull):
		return tr(lang, "That is too many: one list can have at most %d items.", inventory.MaxItems)
	case errors.Is(err, inventory.ErrStale):
		return tr(lang, "The price changed after this proposal was made, so it was closed. Propose again if it is still needed.")
	case errors.Is(err, inventory.ErrDecided):
		return tr(lang, "Someone already decided this price change. Reload the page.")
	case errors.Is(err, inventory.ErrDuplicate):
		return tr(lang, "That name is already used. Choose another one.")
	case errors.Is(err, inventory.ErrNotFound):
		return tr(lang, "That no longer exists. Reload the page.")
	case errors.Is(err, inventory.ErrInvalid):
		var le *inventory.LengthError
		if errors.As(err, &le) {
			if name := fieldName(lang, le.Field); name != "" {
				if le.Min == 0 {
					return tr(lang, "%s: at most %d characters.", name, le.Max)
				}
				return tr(lang, "%s: write %d to %d characters.", name, le.Min, le.Max)
			}
		}
		// The store's own words are English and may name tables: not shown.
		return tr(lang, "Some values are not valid. Check them and try again.")
	}
	return tr(lang, "Could not save the change. Try again.")
}
