// Package admin serves the settings pages: the LLM providers (primary +
// fallback + embeddings), the knowledge base, and each account's business
// profile, all applied without restarting ai-service.
//
// Security: people sign in as themselves (signin.go) when People is set; HTTP
// Basic Auth (RFC 7617) with ADMIN_PASSWORD, constant-time compare; cross-origin
// form posts are rejected (net/http CrossOriginProtection); API keys are
// write-only (only the last 4 characters are ever rendered).
// Serve it over HTTPS outside localhost.
package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/audit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/brand"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/cfaccess"
	embedclient "github.com/DEV-Johnstocker/chatwoot/ai-service/internal/embed"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/images"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/llm"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/mcp"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/oauth"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/pending"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratelimit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratings"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/sales"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/schedule"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/settings"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/websync"
)

//go:embed *.html
var pageFS embed.FS

//go:embed static/admin.js
var adminJS []byte

var pages = template.Must(template.New("pages").Funcs(template.FuncMap{
	// dict builds a map so one sub-template can render both provider cards.
	"inc": func(i int) int { return i + 1 },
	// wordmark and favicon are the Pronto logo (internal/brand).
	"wordmark": func() template.HTML { return brand.Wordmark },
	"favicon":  func() template.URL { return brand.FaviconURL },
	"uiPath":   uiPath,                      // a packed Web Awesome file (ui_assets.go)
	"theme":    func() string { return "" }, // replaced per request in renderPage
	// lang and T are the page language and its translator (lang.go); replaced per request.
	"lang": func() string { return langEN },
	// person names who is signed in as themselves, for the menu; replaced per request.
	"person": func() string { return "" },
	// draftsOf is whose unsent texts the browser may keep; replaced per request.
	"draftsOf": func() string { return "" },
	// client is a page for a client's own staff: their menu, no team links
	// (approutes.go). canSwitch offers the business picker. Replaced per request.
	"client":    func() bool { return false },
	"canSwitch": func() bool { return true },
	// staff is a page for client staff, who start with the chats; hasInbox
	// offers the Inbox in the menu. Replaced per request.
	"staff":    func() bool { return false },
	"hasInbox": func() bool { return false },
	// pageAccount is the ?account= of the page, carried by the theme and
	// language switches; replaced per request.
	"pageAccount": func() string { return "" },
	"T":           func(s string, args ...any) string { return tr(langEN, s, args...) },
	// th shows a business's own words, thaiAttr marks an option holding them
	// (lang.go); replaced per request.
	"th":       func(s string) template.HTML { return markThai(langEN, s) },
	"thaiAttr": func(s string) template.HTMLAttr { return thaiAttr(langEN, s) },
	// accounts and inboxes fill the dropdowns; replaced per request in renderPage.
	"accounts": func(int64) []option { return nil },
	"inboxes":  func(int64, string) []option { return nil },
	// spendWarnings are the AI spend caps at 80% or more (spend.go); replaced per request.
	"spendWarnings": func() []capView { return nil },
	// navCounts, navOpen and navIcon draw the side menu (navmenu.go); the
	// first two are replaced per request.
	"navCounts": func() navCounts { return navCounts{} },
	"navOpen":   func(group, page string) bool { return true },
	"navIcon":   navIcon,
	// navAccount and navHref keep the owner's account across pages
	// (account.go); replaced per request.
	"navAccount":      func() int64 { return 1 },
	"navHref":         navHrefFunc(1),
	"navSwitchAction": navSwitchAction,
	"hasTeam":         func() bool { return false }, // replaced per request
	"dict": func(kv ...any) map[string]any {
		m := make(map[string]any, len(kv)/2)
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}).ParseFS(pageFS, "*.html"))

// Username for Basic Auth.
const Username = "admin"

// Handler serves /admin.
type Handler struct {
	Password string
	Store    *settings.Store
	Switch   *llm.Switch
	// Rewrite is the query-rewrite completer (RewriteModel on the same
	// provider); refreshed on save like Switch. Nil: no separate rewrite model.
	Rewrite      *llm.Switch
	RewriteModel string
	Embedder     *embedclient.Switch // updated when the embeddings provider is saved
	Timeout      time.Duration       // per provider call
	Logger       *slog.Logger
	// Knowledge enables the knowledge base page; nil when no database is set.
	Knowledge *knowledge.Service
	// Profiles enables the business profile page; nil when no database is set.
	Profiles profile.Store
	// Images keeps the pictures each account lets the bot send; nil hides the box.
	Images   images.Store
	previews sync.Map // image ID → previewCache
	// Hours enables the bot on/off page; nil when no database is set.
	Hours schedule.Store
	// Inventory enables the Inventory & prices page; nil when no database is set.
	Inventory InventoryBook
	onceMu    sync.Mutex
	once      map[string]time.Time

	// Inbox shows a business's chats (inbox.go); nil turns that page off (no
	// reader token).
	Inbox *InboxPage

	// Places lists known accounts and inboxes for the dropdowns; nil shows
	// only the current value.
	Places Places

	// Web keeps website pages in sync; nil hides that section.
	Web     websync.Store
	WebSync *websync.Syncer

	// Events records changes made here; nil skips it (no database).
	Events audit.Store
	// Pending and Approver show and decide AI-app edits waiting for the
	// owner (#60); either nil turns the approvals page off.
	Pending  pending.Store
	Approver Approver
	// Comments lists Facebook Page comments that may be leads; nil shows
	// the page as off (no Meta settings or no database).
	Comments CommentQueue
	// AdminAccess verifies the Cloudflare Access sign-in in front of /admin;
	// Owners are the emails it admits without the password.
	AdminAccess Identifier
	Owners      []string
	// Tokens manages MCP access tokens; nil hides the connections page.
	Tokens mcp.Tokens
	// Apps lists and revokes AI apps connected with OAuth; nil hides them.
	Apps oauth.Store
	// TeamSignIn: apps are approved by team members through Cloudflare Access.
	TeamSignIn bool
	// MCPURL is the public MCP address shown in setup steps; empty derives it from the request.
	MCPURL string
	// Location is the business time zone for knowledge dates; nil is UTC.
	Location *time.Location
	// Gaps lists the questions the bot could not answer (Chatwoot label
	// kb-gap); nil shows the gap report as off (no reader token).
	Gaps GapFinder
	// Ratings keeps the owner's ratings of bot replies; nil turns the
	// "Rate replies" page off (no database). Replies lists recent bot
	// replies from Chatwoot; nil leaves only the rated list.
	Ratings ratings.Store
	Replies ReplyFeed
	// Sales holds paid chats and payment slips for the sales dashboard; nil
	// turns that page off (no database).
	Sales sales.Store
	// Alerts lists the bot's own problems going on now (alerts.Monitor),
	// shown on Home; nil shows none.
	Alerts AlertBoard
	// Spend is the AI spend page and its caps; nil turns it off (no database).
	Spend SpendBoard
	// Leads lists customers who showed buying interest; nil turns the
	// Leads page off (no database).
	Leads LeadList
	// Ads matches chats to the ad or m.me link the customer came from
	// (referral.Postgres): an Ad column on Leads and a per-ad table on
	// Sales. nil shows neither.
	Ads AdSources
	// AlertSettings holds the Alerts page values (alerts.SettingsStore); nil
	// turns that page off. SlackConfigured says whether the Slack link is set
	// (the link itself is never shown).
	AlertSettings   AlertSettings
	SlackConfigured bool
	// Nudge holds the Follow-up page values (nudge.SettingsStore); nil turns
	// that page off. NudgeReady says whether follow-ups can be sent (the
	// Chatwoot reader token is set).
	Nudge      NudgeSettings
	NudgeReady bool
	// ChatwootURL is Chatwoot's public address for "Open chat" links; empty hides them.
	ChatwootURL string
	// Tester runs the reply pipeline for the test page; nil turns that page off.
	Tester Tester
	// Probe sends a tiny test request to a chat provider. Nil uses a real call.
	Probe func(ctx context.Context, p settings.Provider) (llm.Result, error)
	// ProbeEmbedding embeds one word with an embeddings provider. Nil uses a real call.
	ProbeEmbedding func(ctx context.Context, p settings.Provider) error

	// People keeps each person's own sign-in (signin.go). Nil: /admin is
	// opened by Cloudflare Access or the shared password only.
	People *people.Service
	// ChatUsers gives a person their own Chatwoot user (internal/identity). It
	// is told when they were disabled or lost a business, so that they leave
	// Chatwoot too. Nil: nobody has a user there, and the Inbox is read only.
	ChatUsers interface {
		Removed(person int64)
		Agent(ctx context.Context, p people.Person, account int64) (identity.Agent, error)
		Drop(person, account int64)
	}
	// firstTeam lets the shared password make only one team person (team.go).
	firstTeam sync.Mutex

	// Tries are counted apart for the two addresses, so that strangers on the
	// client one cannot use up the allowance that guards /admin. The embedded
	// one is the team side's, shared with the shared password.
	loginLimiter
	clientLogins loginLimiter

	// nav caches the menu badge counts per account (navmenu.go).
	nav navCache
}

// loginLimiter counts one side's sign-in tries. loginFails counts password
// attempts per client IP (an IPv6 /64), and loginFailsAll across all addresses
// (QA F-A-02). goodIPs are addresses that signed in with the right password
// recently. The forgot counters limit requests for a reset link.
type loginLimiter struct {
	periods                   sync.Once
	loginFails, loginFailsAll ratelimit.Limiter
	forgotFrom, forgotAll     ratelimit.Limiter
	goodMu                    sync.Mutex
	goodIPs                   map[string]time.Time
}

func (l *loginLimiter) setPeriods() {
	l.periods.Do(func() {
		l.loginFails.Period, l.loginFailsAll.Period = loginWindow, time.Minute
		l.forgotFrom.Period, l.forgotAll.Period = loginWindow, time.Minute
	})
}

// loginsFor is the side's own counts.
func (h *Handler) loginsFor(side people.Side) *loginLimiter {
	if side == people.SideClient {
		return &h.clientLogins
	}
	return &h.loginLimiter
}

// Wrong /admin passwords are slowed down twice over:
//   - per address: after loginMaxFails within loginWindow, that address gets
//     429 until the window ends, even with the right password, so guessing
//     gets no answer;
//   - across all addresses: at most loginMaxFailsAll wrong passwords a minute
//     are checked; beyond that, addresses that have not signed in correctly
//     within goodIPTTL get 429 for the rest of the minute. It is a slowdown,
//     not a lock: it ends with each minute, and the owner's known addresses
//     and Cloudflare Access sign-ins pass.
const (
	loginMaxFails    = 10
	loginWindow      = 10 * time.Minute
	loginMaxFailsAll = 30
	goodIPTTL        = 24 * time.Hour
	maxGoodIPs       = 256
	maxForgotFrom    = 5  // reset links asked from one address per loginWindow
	maxForgotAll     = 30 // and from all addresses per minute
)

// Routes registers the admin endpoints on mux.
func (h *Handler) Routes(mux *http.ServeMux) {
	protect := http.NewCrossOriginProtection()
	wrap := func(f http.HandlerFunc) http.Handler {
		return secureHeaders(h.requireAuth(protect.Handler(f)))
	}
	mux.Handle("GET /admin", wrap(h.keepAccount(h.showHome)))
	mux.Handle("GET /admin/providers", wrap(h.show))
	mux.Handle("POST /admin/providers", wrap(h.submit))
	mux.Handle("POST /admin/theme", wrap(h.setTheme))
	mux.Handle("POST /admin/lang", wrap(h.setLang))
	if h.People == nil { // else the open sign-in pages serve it (signin.go)
		mux.Handle("GET /admin/static/admin.js", wrap(serveScript))
		for _, a := range uiAssets {
			mux.Handle("GET "+a.path, wrap(a.ServeHTTP))
		}
	}
	mux.Handle("GET /admin/connections", wrap(h.keepAccount(h.showConnections)))
	mux.Handle("POST /admin/connections", wrap(h.submitConnections))
	mux.Handle("GET /admin/test", wrap(h.keepAccount(h.showTest)))
	mux.Handle("POST /admin/test", wrap(h.submitTest))
	mux.Handle("GET /admin/knowledge", wrap(h.keepAccount(h.showKnowledge)))
	mux.Handle("POST /admin/knowledge", wrap(h.submitKnowledge))
	mux.Handle("GET /admin/hours", wrap(h.keepAccount(h.showHours)))
	mux.Handle("POST /admin/hours", wrap(h.submitHours))
	mux.Handle("GET /admin/alerts", wrap(h.keepAccount(h.showAlertSettings)))
	mux.Handle("POST /admin/alerts", wrap(h.submitAlertSettings))
	mux.Handle("GET /admin/business", wrap(h.keepAccount(h.showBusiness)))
	mux.Handle("POST /admin/business", wrap(h.submitBusiness))
	mux.Handle("GET /admin/images", wrap(h.keepAccount(h.showImages)))
	mux.Handle("POST /admin/images", wrap(h.submitImage))
	mux.Handle("GET /admin/sales", wrap(h.keepAccount(h.showSales)))
	mux.Handle("GET /admin/replies", wrap(h.keepAccount(h.showReplies)))
	mux.Handle("POST /admin/replies", wrap(h.submitReplies))
	mux.Handle("GET /admin/gaps", wrap(h.keepAccount(h.showGaps)))
	mux.Handle("GET /admin/spend", wrap(h.showSpend))
	mux.Handle("POST /admin/spend", wrap(h.submitSpend))
	mux.Handle("POST /admin/gaps", wrap(h.submitGaps))
	mux.Handle("GET /admin/approvals", wrap(h.keepAccount(h.showApprovals)))
	mux.Handle("POST /admin/approvals", wrap(h.submitApprovals))
	mux.Handle("GET /admin/comments", wrap(h.keepAccount(h.showComments)))
	mux.Handle("POST /admin/comments", wrap(h.submitComments))
	mux.Handle("GET /admin/history", wrap(h.keepAccount(h.showHistory)))
	mux.Handle("POST /admin/history", wrap(h.submitHistory))
	mux.Handle("GET /admin/nudge", wrap(h.keepAccount(h.showNudge)))
	mux.Handle("POST /admin/nudge", wrap(h.submitNudge))
	mux.Handle("GET /admin/leads", wrap(h.keepAccount(h.showLeads)))
	mux.Handle("GET /admin/leads.csv", wrap(h.exportLeads))
	mux.Handle("GET /admin/promotions", wrap(h.keepAccount(h.showPromos)))
	mux.Handle("GET /admin/inventory", wrap(h.keepAccount(h.showInventory)))
	mux.Handle("POST /admin/inventory", wrap(h.submitInventory))
	h.inboxRoutes(func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, wrap(h.keepAccount(f))) })
	direct := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, wrap(f)) } // they read the business from the address only
	h.inboxActRoutes(direct, direct)
	if h.People != nil {
		mux.Handle("GET /admin/team", wrap(h.keepAccount(h.showTeam)))
		mux.Handle("POST /admin/team", wrap(h.submitTeam))
		h.signInRoutes(mux, people.SideTeam)
	}
}

type providerView struct {
	BaseURL    string
	Model      string
	KeyMask    string // last 4 of the SAVED key, for the placeholder
	KeyValue   string // key the admin just typed in this request; refilled so Test → Save keeps it
	Configured bool   // a complete provider is saved
}

type testView struct {
	Slot      string
	OK        bool
	Message   string
	Model     string
	LatencyMS int64
}

type pageData struct {
	Primary, Fallback, Embedding providerView
	Saved                        bool
	FallbackOff                  bool // saved, but an incomplete fallback was turned off
	EmbeddingOff                 bool // saved, but an incomplete embeddings provider was turned off
	Error                        string
	Test                         *testView
	Presets                      []preset
}

type preset struct{ Name, URL string }

var presets = []preset{
	{"OpenRouter", "https://openrouter.ai/api/v1"},
	{"OpenAI", "https://api.openai.com/v1"},
}

func view(p settings.Provider) providerView {
	return providerView{BaseURL: p.BaseURL, Model: p.Model, KeyMask: settings.Mask(p.APIKey), Configured: p.Configured()}
}

// editView re-displays a submitted form. URL and model show what was entered;
// the placeholder describes only the saved key (and only while the URL still
// matches it); a key typed in this request is refilled so it is not lost
// between Test and Save. Saved keys are never written into the page.
func editView(entered, saved settings.Provider, typedKey string) providerView {
	v := providerView{
		BaseURL:    entered.BaseURL,
		Model:      entered.Model,
		KeyValue:   typedKey,
		Configured: saved.Configured(),
	}
	if entered.BaseURL == saved.BaseURL {
		v.KeyMask = settings.Mask(saved.APIKey)
	}
	return v
}

func (h *Handler) show(w http.ResponseWriter, r *http.Request) {
	cur := h.Store.Get()
	q := r.URL.Query()
	h.render(w, r, http.StatusOK, pageData{
		Primary: view(cur.Primary), Fallback: view(cur.Fallback), Embedding: view(cur.Embedding),
		Saved:        q.Get("saved") == "1",
		FallbackOff:  q.Get("fallback") == "off",
		EmbeddingOff: q.Get("embedding") == "off",
	})
}

// submit handles both "Save" and the "Test" buttons of the same form.
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	cur := h.Store.Get()
	next := settings.LLM{
		Primary:   fromForm(r, "primary", cur.Primary),
		Fallback:  fromForm(r, "fallback", cur.Fallback),
		Embedding: fromForm(r, "embedding", cur.Embedding),
		// Not on the form: set by environment or the settings file; keep it.
		EmbeddingFallback: cur.EmbeddingFallback,
	}.Normalize()
	// Same provider as primary (e.g. a backup model on one OpenRouter account,
	// or OpenAI embeddings next to an OpenAI chat model): reuse the primary key.
	// Safe because the key goes to the same host.
	next.Fallback = reusePrimaryKey(next.Fallback, next.Primary)
	next.Embedding = reusePrimaryKey(next.Embedding, next.Primary)
	data := pageData{
		Primary:   editView(next.Primary, cur.Primary, r.PostForm.Get("primary_api_key")),
		Fallback:  editView(next.Fallback, cur.Fallback, r.PostForm.Get("fallback_api_key")),
		Embedding: editView(next.Embedding, cur.Embedding, r.PostForm.Get("embedding_api_key")),
	}

	if slot := r.PostForm.Get("test"); slot != "" {
		data.Test = h.runTest(r.Context(), slot, next)
		// Our own messages are translated; a provider's error stays as it came.
		data.Test.Message = tr(langOf(r), data.Test.Message)
		h.render(w, r, http.StatusOK, data)
		return
	}

	// Fallback and embeddings are optional: an incomplete one is turned off
	// instead of blocking a valid primary.
	var fallbackOff, embeddingOff bool
	next.Fallback, fallbackOff = dropIfIncomplete(next.Fallback)
	next.Embedding, embeddingOff = dropIfIncomplete(next.Embedding)
	if err := h.Store.Save(next); err != nil {
		data.Error = err.Error()
		h.render(w, r, http.StatusUnprocessableEntity, data)
		return
	}
	h.Switch.Set(settings.NewCompleter(h.Store.Get(), h.Timeout, h.Logger))
	if h.Rewrite != nil {
		h.Rewrite.Set(settings.NewCompleter(settings.RewriteSettings(h.Store.Get(), h.RewriteModel), h.Timeout, h.Logger))
	}
	if h.Embedder != nil {
		h.Embedder.Set(settings.NewEmbedder(h.Store.Get(), h.Timeout))
	}
	h.record(r, 0, "providers saved", "chat "+next.Primary.Host()+" "+next.Primary.Model+", embeddings "+next.Embedding.Host()+" "+next.Embedding.Model, nil)
	h.Logger.Info("llm settings updated",
		"primary_host", next.Primary.Host(), "primary_model", next.Primary.Model,
		"fallback_enabled", next.Fallback.Configured(), "fallback_model", next.Fallback.Model,
		"embedding_enabled", next.Embedding.Configured(), "embedding_model", next.Embedding.Model,
		"remote_addr", r.RemoteAddr)
	target := "/admin/providers?saved=1"
	if fallbackOff {
		target += "&fallback=off"
	}
	if embeddingOff {
		target += "&embedding=off"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// fromForm reads one provider. A blank key keeps the saved one only while the
// base URL is unchanged, so a saved key can never be sent to a new host.
// Clearing URL, key and model removes the provider.
func fromForm(r *http.Request, slot string, saved settings.Provider) settings.Provider {
	p := settings.Provider{
		BaseURL: r.PostForm.Get(slot + "_base_url"),
		APIKey:  r.PostForm.Get(slot + "_api_key"),
		Model:   r.PostForm.Get(slot + "_model"),
	}
	if p.BaseURL == "" && p.Model == "" && p.APIKey == "" {
		return settings.Provider{}
	}
	sameHost := settings.Provider{BaseURL: p.BaseURL}.Normalize().BaseURL == saved.BaseURL
	if p.APIKey == "" && sameHost {
		p.APIKey = saved.APIKey
	}
	return p
}

func reusePrimaryKey(p, primary settings.Provider) settings.Provider {
	if p.APIKey == "" && p.BaseURL != "" && p.BaseURL == primary.BaseURL {
		p.APIKey = primary.APIKey
	}
	return p
}

func dropIfIncomplete(p settings.Provider) (settings.Provider, bool) {
	if p != (settings.Provider{}) && p.Validate() != nil {
		return settings.Provider{}, true
	}
	return p, false
}

func (h *Handler) runTest(ctx context.Context, slot string, s settings.LLM) *testView {
	var p settings.Provider
	switch slot {
	case "fallback":
		p = s.Fallback
	case "embedding":
		p = s.Embedding
	default:
		slot, p = "primary", s.Primary
	}
	tv := &testView{Slot: slot}
	if err := p.Validate(); err != nil || !p.Configured() {
		tv.Message = "Fill in base URL, API key and model first."
		return tv
	}
	if slot == "embedding" {
		return h.runEmbeddingTest(ctx, tv, p)
	}
	probe := h.Probe
	if probe == nil {
		probe = h.realProbe
	}
	started := time.Now()
	res, err := probe(ctx, p)
	tv.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		tv.Message = err.Error()
		h.Logger.Warn("llm test failed", "slot", slot, "host", p.Host(), "model", p.Model, "error", err)
		return tv
	}
	tv.OK, tv.Model, tv.Message = true, res.Model, "Connected. The model answered."
	return tv
}

func (h *Handler) runEmbeddingTest(ctx context.Context, tv *testView, p settings.Provider) *testView {
	probe := h.ProbeEmbedding
	if probe == nil {
		probe = func(ctx context.Context, p settings.Provider) error {
			_, err := embedclient.New(p.BaseURL, p.APIKey, p.Model, &http.Client{Timeout: h.Timeout}).Embed(ctx, []string{"ping"})
			return err
		}
	}
	started := time.Now()
	err := probe(ctx, p)
	tv.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		tv.Message = err.Error()
		h.Logger.Warn("embedding test failed", "host", p.Host(), "model", p.Model, "error", err)
		return tv
	}
	tv.OK, tv.Model = true, p.Model
	tv.Message = fmt.Sprintf("Connected. The model returned a %d-dimension vector.", embedclient.Dimensions)
	return tv
}

func (h *Handler) realProbe(ctx context.Context, p settings.Provider) (llm.Result, error) {
	c := llm.New(p.BaseURL, p.APIKey, p.Model, &http.Client{Timeout: h.Timeout})
	return c.Complete(ctx, []llm.Message{
		{Role: "system", Content: "Reply with the single word OK."},
		{Role: "user", Content: "ping"},
	})
}

func (h *Handler) render(w http.ResponseWriter, r *http.Request, status int, data pageData) {
	data.Presets = presets
	h.renderPage(w, r, status, "page.html", data)
}

// draftsOf is the person's number, 0 for a signed-in page without a person, and
// "" while signing in, when nobody knows yet who it will be.
func draftsOf(r *http.Request, page string) string {
	p, ok := personOf(r)
	if !ok && page == signInTemplate {
		return ""
	}
	return strconv.FormatInt(p.ID, 10)
}

// renderPage executes a clone of the page set with this request's theme, so
// the shared set itself is never executed (html/template cannot clone a set
// after it has run).
func (h *Handler) renderPage(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	theme, lang, pageAcct := themeOf(r), langOf(r), r.URL.Query().Get("account")
	acct := currentAccount(r) // the menu's account: this page's, else the remembered one
	client, isClient := clientOf(r)
	t, err := pages.Clone()
	if err == nil {
		pk := h.newPickers(r)
		t.Funcs(template.FuncMap{"theme": func() string { return theme }, "accounts": pk.accountOptions, "inboxes": pk.inboxOptions,
			"lang": func() string { return lang }, "person": func() string { return personName(r) }, "draftsOf": func() string { return draftsOf(r, name) }, "T": func(s string, args ...any) string { return tr(lang, s, args...) },
			"th": func(s string) template.HTML { return markThai(lang, s) }, "thaiAttr": func(s string) template.HTMLAttr { return thaiAttr(lang, s) },
			"pageAccount": func() string { return pageAcct }, "spendWarnings": func() []capView {
				if isClient { // caps are Pronto's, and name other businesses
					return nil
				}
				return h.spendWarnings(lang)
			},
			// The menu is drawn twice (sidebar and phone menu); count once.
			"navCounts": sync.OnceValue(func() navCounts {
				if isClient { // the counts are of pages clients do not have
					return navCounts{}
				}
				return h.menuCounts(r.Context(), acct)
			}),
			"hasTeam": func() bool { return h.People != nil }, "hasInbox": func() bool { return h.Inbox != nil },
			"staff":  func() bool { return isClient && client.Role == people.RoleStaff },
			"client": func() bool { return isClient }, "canSwitch": func() bool { return !isClient || len(client.Accounts) > 1 },
			"navAccount": func() int64 { return acct }, "navHref": navHrefFunc(acct),
			"navOpen": navOpenFunc(foldedGroups(r))})
		var buf bytes.Buffer
		if err = t.ExecuteTemplate(&buf, name, data); err == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			switch name {
			case signInTemplate:
			case inboxTemplate:
				w.Header().Set("Content-Security-Policy", inboxCSP)
			default:
				w.Header().Set("Content-Security-Policy", partsCSP)
			}
			w.WriteHeader(status)
			_, _ = buf.WriteTo(w)
			return
		}
	}
	h.Logger.Error("render admin page", "page", name, "error", err)
	http.Error(w, "page could not be shown", http.StatusInternalServerError)
}

// Identifier verifies a Cloudflare Access token (cfaccess.Verifier).
type Identifier interface {
	Verify(ctx context.Context, token string) (cfaccess.Identity, error)
}

type actorKey struct{}

// record logs one change to the audit trail. Failure only loses history,
// so it is logged and the change stands.
func (h *Handler) record(r *http.Request, acct int64, action, summary string, before any) {
	if h.Events == nil {
		return
	}
	if err := h.Events.Record(context.WithoutCancel(r.Context()), audit.Event{AccountID: acct, Actor: actor(r), Action: action, Summary: summary, Before: before}); err != nil {
		h.Logger.Error("admin change not recorded", "account_id", acct, "action", action, "error", err)
	}
}

// sharedActor is the actor of anyone signed in with the shared password: it
// names no person.
const sharedActor = "admin password" // same as inventory.SharedActor (TestInventory_SharedActorMatchesStore)

// actor is who made a change: the email of the person signed in as themselves
// or through Cloudflare Access, else sharedActor.
func actor(r *http.Request) string {
	if a, ok := r.Context().Value(actorKey{}).(string); ok && a != "" {
		return a
	}
	return sharedActor
}

func (h *Handler) isOwner(email string) bool {
	for _, o := range h.Owners {
		if o == email {
			return true
		}
	}
	return false
}

// requireAuth admits the Pronto team, in this order:
//   - With Cloudflare Access in front of /admin (AdminAccess set), a verified
//     Access sign-in for an owner email: no password. A present but invalid
//     Access token is refused.
//   - A personal session (People set) that has passed its code.
//   - The shared password over Basic Auth, e.g. through the SSH tunnel.
//
// A person verified by Access who is not an owner is refused, or with People
// set may go on only with their own session: never with the shared password.
// With People set, a browser opening a page or posting a form without a password
// is sent to sign in: a password prompt after a post would collect the person's
// own password. /admin?basic=1 still asks for the shared one. A session that
// cannot be read admits nobody.
func (h *Handler) requireAuth(next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(h.Password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outsider := false
		if h.AdminAccess != nil {
			if tok := r.Header.Get(cfaccess.Header); tok != "" {
				id, err := h.AdminAccess.Verify(r.Context(), tok)
				switch {
				case err != nil:
					h.Logger.Warn("admin: invalid cloudflare access token", "remote_addr", r.RemoteAddr)
					http.Error(w, "your Cloudflare sign-in could not be verified; reload the page", http.StatusForbidden)
					return
				case h.isOwner(id.Email):
					next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, id.Email)))
					return
				case h.People == nil:
					h.Logger.Warn("admin: signed-in person is not an owner", "remote_addr", r.RemoteAddr)
					http.Error(w, id.Email+" is not an owner of this admin page", http.StatusForbidden)
					return
				}
				outsider = true
			}
		}
		user, pass, ok := r.BasicAuth()
		if h.People != nil {
			sess, signedIn, err := h.sessionFor(r, people.SideTeam)
			if err != nil {
				unreadable(w)
				return
			}
			asksPassword := r.Method == http.MethodGet && r.URL.Path == "/admin" && r.URL.Query().Get("basic") == "1"
			switch {
			case signedIn && sess.CodeOK:
				next.ServeHTTP(w, withPerson(r, sess.Person))
				return
			case outsider:
				h.Logger.Warn("admin: signed-in person is not an owner", "remote_addr", r.RemoteAddr)
				http.Redirect(w, r, signInPath, http.StatusSeeOther)
				return
			case !asksPassword && (opensPage(r) || postsWithoutPassword(r)):
				if signedIn {
					http.Redirect(w, r, codeStepPath(sess.Person), http.StatusSeeOther)
				} else {
					signInAgain(w, r)
				}
				return
			}
		}
		// Each attempt is reserved before the password is compared, under the
		// limiter's lock, so parallel guesses cannot pass the limit. A right
		// password gives the attempt back.
		var done func(attempt)
		if ok {
			var retry int
			if done, retry = h.reserveLogin(ratelimit.PrefixKey(ratelimit.ClientIP(r))); done == nil {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				http.Error(w, "too many wrong passwords; wait and try again", http.StatusTooManyRequests)
				return
			}
		}
		got := sha256.Sum256([]byte(pass))
		good := ok && user == Username && subtle.ConstantTimeCompare(got[:], want[:]) == 1
		switch {
		case done == nil:
		case good:
			done(attemptRight)
		default:
			done(attemptWrong)
		}
		if !good {
			if ok {
				h.Logger.Warn("admin login failed", "remote_addr", r.RemoteAddr)
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="Pronto AI admin", charset="UTF-8"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// opensPage reports a browser asking to see a page, with no password offered.
func opensPage(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Authorization") == "" && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// postsWithoutPassword reports a form sent with no password offered.
func postsWithoutPassword(r *http.Request) bool {
	return r.Method == http.MethodPost && r.Header.Get("Authorization") == ""
}

// attempt is how one reserved sign-in try ended.
type attempt int

const (
	attemptWrong     attempt = iota // the password was wrong: it stays counted
	attemptRight                    // given back, and the address is remembered
	attemptUnchecked                // no password was checked: given back only
)

// reserveLogin takes one password attempt for the address key before the
// password is compared. done reports the outcome (see attempt). done is nil
// when the attempt is refused; retry is then the Retry-After in seconds.
//
// When the per-address table is full (an attacker filled it with other
// addresses), the address is not tracked: its password is still checked,
// so the owner gets in, and a wrong one is bounded by the all-address cap
// below, which is one key and always tracked.
func (h *loginLimiter) reserveLogin(key string) (done func(attempt), retry int) {
	h.setPeriods()
	undoIP, err := h.loginFails.Reserve(key, loginMaxFails)
	tracked := err == nil
	switch {
	case errors.Is(err, ratelimit.ErrFull):
		undoIP = func() {}
	case err != nil:
		return nil, retryAfter(&h.loginFails, key)
	}
	// Only a tracked known address skips the all-address cap: an untracked
	// one has no per-address limit, so it must always pay into the cap
	// (someone behind the owner's NAT could otherwise guess freely).
	var undoAll func()
	if !tracked || !h.knownGood(key) {
		if undoAll, err = h.loginFailsAll.Reserve("all", loginMaxFailsAll); err != nil {
			undoIP() // this attempt was never checked
			return nil, retryAfter(&h.loginFailsAll, "all")
		}
	}
	return func(outcome attempt) {
		if outcome == attemptWrong {
			return
		}
		undoIP()
		if undoAll != nil {
			undoAll()
		}
		if outcome == attemptRight {
			h.rememberGood(key)
		}
	}, 0
}

// retryAfter is the whole seconds left for a key that is at its limit, rounded
// up so that whoever waits them gets in. At least 1: the window may have ended
// since the refusal.
func retryAfter(l *ratelimit.Limiter, key string) int {
	return max(1, int((l.Remaining(key)+time.Second-1)/time.Second))
}

// knownGood reports whether key signed in with the right password within goodIPTTL.
func (h *loginLimiter) knownGood(key string) bool {
	h.goodMu.Lock()
	defer h.goodMu.Unlock()
	at, ok := h.goodIPs[key]
	return ok && time.Since(at) < goodIPTTL
}

// rememberGood records a right password from key. Only right passwords add
// to the list, and it keeps at most maxGoodIPs (the oldest goes first).
func (h *loginLimiter) rememberGood(key string) {
	h.goodMu.Lock()
	defer h.goodMu.Unlock()
	if h.goodIPs == nil {
		h.goodIPs = map[string]time.Time{}
	}
	if _, ok := h.goodIPs[key]; !ok && len(h.goodIPs) >= maxGoodIPs {
		oldest := ""
		for k, at := range h.goodIPs {
			if oldest == "" || at.Before(h.goodIPs[oldest]) {
				oldest = k
			}
		}
		delete(h.goodIPs, oldest)
	}
	h.goodIPs[key] = time.Now()
}

// reserveForgot counts one request for a reset link; ok is false when there
// were too many, with the Retry-After in seconds.
func (l *loginLimiter) reserveForgot(key string) (retry int, ok bool) {
	l.setPeriods()
	undo, err := l.forgotFrom.Reserve(key, maxForgotFrom)
	switch {
	case errors.Is(err, ratelimit.ErrFull):
		undo = func() {} // not tracked: the overall count still bounds it
	case err != nil:
		return retryAfter(&l.forgotFrom, key), false
	}
	if _, err := l.forgotAll.Reserve("all", maxForgotAll); err != nil {
		undo()
		return retryAfter(&l.forgotAll, "all"), false
	}
	return 0, true
}

// csp allows only our own script files (no inline scripts, no eval) and
// enforces Trusted Types, so even our own script cannot turn text into HTML.
// img-src data: is for the Pronto favicon; the wordmark is inline svg. Every
// answer has it, except the pages that use Web Awesome (partsCSP).
const csp = "default-src 'none'; img-src data:; script-src 'self'; style-src 'unsafe-inline'; form-action 'self'; " +
	"frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types 'none'"

// partsCSP is csp for a page that uses Web Awesome: its stylesheet and icon
// file come from this address, and its template library, lit-html, may make the
// one Trusted Types policy of that name. Text still cannot become HTML anywhere
// else, and no request may go to another host. The sign-in pages do not get it.
const partsCSP = "default-src 'none'; img-src 'self' data:; script-src 'self'; style-src 'self' 'unsafe-inline'; form-action 'self'; " +
	"frame-ancestors 'none'; base-uri 'none'; require-trusted-types-for 'script'; trusted-types lit-html"

// serveScript returns the embedded admin script.
func serveScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write(adminJS)
}

func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
