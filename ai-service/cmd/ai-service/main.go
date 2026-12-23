// Command ai-service is the AI brain for Chatwoot: it receives Agent Bot
// webhooks, answers customers with an LLM and hands off to humans.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // the distroless image has no zoneinfo; TIMEZONE needs it

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/admin"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/alerts"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/audit"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/autoresolve"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/bot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/cfaccess"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/commentecho"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/comments"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/config"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/corrections"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/desk"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/embed"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/gaps"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/handoff"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/images"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/knowledge"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/leads"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/llm"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/mcp"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/media"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/nudge"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/oauth"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/pdftext"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/pending"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/places"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratings"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/recentchat"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/referral"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/sales"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/schedule"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/server"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/settings"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/spend"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/trace"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/webfetch"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/websync"
)

func main() {
	// A PDF is read in a child copy of this program (see internal/pdftext).
	if pdftext.IsChild() {
		os.Exit(pdftext.RunChild(os.Stdin, os.Stdout))
	}
	if err := run(); err != nil {
		slog.Error("ai-service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.FromEnv()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))
	slog.SetDefault(logger)
	if err != nil {
		return err
	}

	// Env gives the initial provider settings; a saved settings file wins.
	store, err := settings.Open(cfg.SettingsPath, settings.Defaults(cfg))
	if err != nil {
		return err
	}
	current := store.Get()
	if err := current.Fallback.Validate(); err != nil {
		logger.Warn("fallback provider incomplete, fallback disabled", "error", err)
	}
	if !current.Primary.Configured() {
		logger.Warn("no LLM provider configured: every chat is handed to a human until one is set on /admin")
	}
	completer := &llm.Switch{}
	completer.Set(settings.NewCompleter(current, cfg.LLMTimeout, logger))
	// The query rewrite can run on a smaller, faster model (REWRITE_MODEL).
	rewriteLLM := &llm.Switch{}
	rewriteLLM.Set(settings.NewCompleter(settings.RewriteSettings(current, cfg.RewriteModel), cfg.LLMTimeout, logger))
	embedder := &embed.Switch{}
	embedder.Set(settings.NewEmbedder(current, cfg.LLMTimeout))

	kb, profiles, closeKB, err := openKnowledge(cfg, embedder, logger)
	if err != nil {
		return err
	}
	defer closeKB()
	// AI spend: every model call's tokens go to ai_usage (needs the database).
	usageWriter, spendMonitor := startSpend(cfg, profiles, logger)
	rec := spendRecorder(usageWriter)
	if kb != nil && rec != nil {
		kb.Embedder = &spend.Embedder{Next: embedder, Purpose: spend.PurposeEmbedding, Rec: rec}
	}
	// Assign only when set: a nil pointer in an interface is not a nil interface.
	var retriever bot.Retriever
	var botProfiles bot.Profiles
	var adminProfiles profile.Store
	var rewriter bot.QueryRewriter
	var usage bot.UsageRecorder
	var mcpStore *mcp.Postgres
	var oauthStore *oauth.Postgres
	var imageStore images.Store // nil interface without a database
	var botHours bot.Hours
	var adminHours schedule.Store
	if kb != nil {
		imagePG := &images.Postgres{Pool: profiles.Pool}
		imageStore = imagePG
		// Removed pictures are erased for good after images.RemovedKeepDays.
		go images.RunPurge(context.Background(), imagePG, time.Hour, logger.With("component", "images"))
		hours := &schedule.Postgres{Pool: profiles.Pool}
		botHours, adminHours = hours, hours
		mcpStore = &mcp.Postgres{Pool: profiles.Pool}
		oauthStore = &oauth.Postgres{Pool: profiles.Pool}
		retriever, botProfiles, adminProfiles, usage = kb, profiles, profiles, kb
		rewriter = &bot.LLMRewriter{LLM: metered(rewriteLLM, rec, spend.PurposeRewrite, 0)}
	}

	// Tracing: assign the interface only when on (a nil pointer is not a nil interface).
	var tracer bot.Tracer
	var exporter *trace.Exporter
	if cfg.TracingEnabled() {
		release := buildRelease()
		exporter = trace.NewExporter(trace.Config{
			BaseURL: cfg.LangfuseBaseURL, PublicKey: cfg.LangfusePublicKey, SecretKey: cfg.LangfuseSecretKey,
			PseudonymKey: trace.PseudonymKey(cfg.WebhookSecret),
			Text:         cfg.TraceText, Environment: cfg.TraceEnvironment, Release: release,
		}, logger)
		tracer = exporter
		logger.Info("langfuse tracing on", "host", hostOf(cfg.LangfuseBaseURL), "text", cfg.TraceText, "release", release)
	}

	// Website pages kept in sync with the knowledge base (checked every 10 min for due pages).
	var webSyncer *websync.Syncer
	if kb != nil {
		webSyncer = &websync.Syncer{Store: &websync.Postgres{Pool: profiles.Pool}, Knowledge: kb, Fetcher: &webfetch.Fetcher{},
			Events: adminEvents(profiles, cfg.AuditRetentionDays), Logger: logger.With("component", "websync"), Location: cfg.Location}
	}

	var historyReader bot.HistoryReader
	var staff bot.StaffDirectory
	var reader *chatwoot.Reader
	if cfg.ChatwootReaderToken != "" {
		reader = chatwoot.NewReader(cfg.ChatwootBaseURL, cfg.ChatwootReaderToken, nil)
		historyReader, staff = reader, reader
		logger.Info("chat recall and workload assignment on")
	}
	// Paid chats and payment slips for the sales dashboard (needs the database).
	saleStore := salesStore(profiles)
	saleRecorder := startSales(saleStore, reader, chatwoot.New(cfg.ChatwootBaseURL, cfg.ChatwootBotToken, nil), logger)
	// Private replies sent from the comment queue, until Meta's echo of each
	// reaches its Chatwoot chat; the bot then adds the comment-lead note.
	commentEchoes := &commentecho.Echoes{}
	alertSettings := openAlertSettings(cfg, logger)
	monitor := startAlerts(cfg, alertSettings, logger)
	leadStore := leadsStore(profiles)       // who asked about price, for /admin → Leads
	adStore := referralStore(cfg, profiles) // which ad each Messenger chat came from (#155, #156)
	b := bot.New(bot.Options{
		Chatwoot:          chatwoot.New(cfg.ChatwootBaseURL, cfg.ChatwootBotToken, nil),
		LLM:               metered(completer, rec, spend.PurposeReply, 0),
		Knowledge:         retriever,
		Inventory:         botInventory(profiles),
		Usage:             usage,
		Profiles:          botProfiles,
		Hours:             botHours,
		Rewriter:          rewriter,
		Fetcher:           attachmentFetcher(cfg),
		Transcriber:       liveTranscriber{store: store, model: cfg.TranscribeModel, rec: rec},
		StickerLLM:        metered(rewriteLLM, rec, spend.PurposeSticker, 0),
		NoteLLM:           metered(rewriteLLM, rec, spend.PurposeNote, 0),
		HistoryReader:     historyReader,
		Staff:             staff,
		CommentEchoes:     commentEchoes,
		Images:            imageStore,
		Corrections:       staffCorrections(cfg, mcpStore, profiles, reader),
		Sales:             botSales(saleStore),
		Leads:             botLeads(leadStore),
		ChatLinks:         botChatLinks(adStore),
		Tracer:            tracer,
		History:           memory.NewHistory(cfg.HistoryLimit, 24*time.Hour, nil),
		Handoff:           handoff.New(cfg.HandoffKeywords),
		SystemPrompt:      cfg.SystemPrompt,
		HandoffMessage:    cfg.HandoffMessage,
		FailureMessage:    cfg.FailureMessage,
		AttachmentMessage: cfg.AttachmentMessage,
		WomanMessages:     config.WomanMessages(),
		Location:          cfg.Location,
		ReplyDelay:        cfg.ReplyDelay,
		TypingSpeed:       cfg.TypingSpeed,
		TypingMax:         cfg.TypingMax,
		ReplyLimit:        cfg.Alerts.ReplyLimit,
		ReplyLimitWindow:  cfg.Alerts.ReplyLimitWindow,
		ReplyLimits:       alertSettings.ReplyLimitFor,
		Alerts:            monitor,
		Logger:            logger,
		// Primary + fallback calls, plus Chatwoot API calls.
		Timeout: 2*cfg.LLMTimeout + 30*time.Second,
	}, cfg.Workers, cfg.QueueSize)
	b.Start(context.Background())
	startAutoResolve(cfg, reader, logger)
	nudgeSettings := openNudgeSettings(cfg, logger)
	startNudge(cfg, nudgeSettings, reader, botHours, metered(rewriteLLM, rec, spend.PurposeNudge, 0), followUpPictures{b}, logger)
	if webSyncer != nil {
		go webSyncer.Run(context.Background(), 10*time.Minute)
	}

	chats := recentchat.New(time.Now()) // who chatted lately, for comment auto-send
	h := &server.Handler{
		Secret: cfg.WebhookSecret,
		Queue:  b,
		Seen:   memory.NewSeen(30*time.Minute, nil),
		Logger: logger,
		Chats:  chats,
	}
	if saleRecorder != nil {
		h.Sales = saleRecorder
	}
	placeStore := placesStore(profiles)
	if placeStore != nil {
		h.Places = &places.Recorder{Store: placeStore}
	}
	mux := h.Routes()
	var commentKnowledge comments.Retriever // nil interface without a knowledge base
	if kb != nil {
		commentKnowledge = kb
	}
	commentQueue := startComments(cfg, profiles, adminProfiles, metered(completer, rec, spend.PurposeComment, cfg.MetaAccountID), commentKnowledge,
		commentReviewer(cfg, current, metered(completer, rec, spend.PurposeCommentReview, cfg.MetaAccountID), rec, logger), commentEchoes, chats, mux, logger)
	startReferrals(cfg, adStore, mux, logger)
	var srvMCP *mcp.Server // nil while MCP is off
	switch {
	case !cfg.MCPEnabled:
		logger.Info("mcp off: set MCP_ENABLED=true to let AI tools use the knowledge base")
	case mcpStore == nil || cfg.AdminPassword == "":
		logger.Warn("mcp off: it needs DATABASE_URL and ADMIN_PASSWORD (tokens are managed on /admin)")
	default:
		// MCP for AI tools: bearer-token auth inside, no /admin password.
		srvMCP = &mcp.Server{
			Knowledge: kb, Tokens: mcpStore, Audit: mcpStore, Tester: b,
			Location: cfg.Location, Logger: logger.With("component", "mcp"), Version: "1",
			Profiles: adminProfiles, Sources: webStore(profiles), Checker: mcpChecker(webSyncer),
			Events: adminEvents(profiles, cfg.AuditRetentionDays), Pending: pendingStore(profiles),
			AdminURL: adminBaseURL(cfg.MCPPublicURL),
		}
		// OAuth lets Claude and ChatGPT apps connect with a sign-in instead of
		// a pasted token. It needs the public https address of /mcp.
		if strings.HasPrefix(cfg.MCPPublicURL, "https://") || strings.HasPrefix(cfg.MCPPublicURL, "http://127.0.0.1:") {
			as := &oauth.Server{Resource: cfg.MCPPublicURL, Password: cfg.AdminPassword,
				Store: oauthStore, Logger: logger.With("component", "oauth")}
			if cfg.CFAccessAUD != "" {
				// Team members signed in through Cloudflare Access approve apps; no password.
				as.Access = &cfaccess.Verifier{TeamDomain: cfg.CFAccessTeamDomain, AUD: cfg.CFAccessAUD}
				as.Owners = cfg.Owners
				logger.Info("mcp oauth approvals by team members (cloudflare access)", "team_domain", hostOf(cfg.CFAccessTeamDomain))
			}
			as.Routes(mux)
			srvMCP.ResourceMetadata = as.MetadataURL()
			logger.Info("mcp oauth on", "issuer", as.Issuer())
		} else {
			logger.Info("mcp oauth off: set MCP_PUBLIC_URL to the https address of /mcp")
		}
		mux.Handle("/mcp", srvMCP)
		logger.Info("mcp on", "path", "/mcp")
	}
	signIn, err := newPeople(cfg, profiles, logger)
	if err != nil {
		return err
	}
	pool := inboxTurns(cfg, logger)
	chatUsers := newIdentity(cfg, profiles, pool, logger)
	if chatUsers != nil {
		go chatUsers.Run(context.Background())
	}
	var adminPage *admin.Handler // nil while /admin is off
	if cfg.AdminPassword != "" {
		adminPage = &admin.Handler{
			Password: cfg.AdminPassword, Store: store, Switch: completer, Embedder: embedder,
			Rewrite: rewriteLLM, RewriteModel: cfg.RewriteModel,
			Knowledge: kb, Profiles: adminProfiles, Images: imageStore, Tester: b, Location: cfg.Location, Timeout: cfg.LLMTimeout,
			Tokens: mcpTokens(mcpStore), Apps: oauthApps(oauthStore), MCPURL: cfg.MCPPublicURL,
			TeamSignIn: cfg.CFAccessAUD != "", Owners: cfg.Owners, AdminAccess: adminAccess(cfg),
			Events: adminEvents(profiles, cfg.AuditRetentionDays),
			Web:    webStore(profiles), WebSync: webSyncer, Places: adminPlaces(placeStore), Logger: logger,
			Pending: pendingStore(profiles), Approver: adminApprover(srvMCP),
			Comments: commentQueue, Hours: adminHours,
			Gaps: adminGaps(reader), ChatwootURL: cfg.ChatwootPublicURL,
			Ratings: adminRatings(profiles), Replies: adminReplies(reader),
			Sales:  adminSales(saleStore),
			Alerts: monitor, AlertSettings: alertSettings, SlackConfigured: cfg.Alerts.SlackWebhookURL != "",
			Spend:     adminSpend(profiles, spendMonitor),
			Leads:     adminLeads(leadStore),
			Inventory: adminInventory(profiles),
			Ads:       adminAds(adStore),
			Nudge:     nudgeSettings, NudgeReady: reader != nil,
			People: signIn,
			Inbox:  adminInbox(cfg, profiles, leadStore, pool, logger.With("component", "inbox")),
		}
		if chatUsers != nil { // a nil pointer in the interface would not be nil
			adminPage.ChatUsers = chatUsers
		}
		adminPage.Routes(mux)
	} else {
		logger.Info("admin page disabled: set ADMIN_PASSWORD to enable /admin")
	}
	servers := []*http.Server{httpServer(cfg, cfg.ListenAddr, mux)}
	// The config allows APP_LISTEN_ADDR only with sign-in and /admin on.
	if cfg.AppListenAddr != "" {
		servers = append(servers, appServer(cfg, adminPage))
		logger.Info("client address listening", "addr", cfg.AppListenAddr, "public_host", hostOf(cfg.AppPublicURL))
	}
	listeners, err := listen(servers)
	if err != nil {
		return err
	}
	logger.Info("ai-service listening", "addr", cfg.ListenAddr,
		"primary_model", current.Primary.Model, "rewrite_model", settings.RewriteSettings(current, cfg.RewriteModel).Primary.Model, "fallback_enabled", current.Fallback.Configured(),
		"admin_enabled", cfg.AdminPassword != "", "people_sign_in", signIn != nil, "workers", cfg.Workers,
		"knowledge_enabled", kb != nil, "embedding_model", embedder.Model())

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	// Stop taking webhooks first, then drain queued jobs.
	err = serve(stop, servers, listeners, logger, func(ctx context.Context) error {
		if signIn == nil {
			return nil
		}
		return signIn.Close(ctx) // the reset emails still being sent
	})
	b.Close()
	if usageWriter != nil {
		usageWriter.Close() // after the bot, so the last calls are counted
	}
	exporter.Close() // after the bot, so the last turns are sent
	return err
}

// liveTranscriber builds the transcriber from the saved provider settings on
// every call, so a key changed on /admin applies without a restart.
type liveTranscriber struct {
	store *settings.Store
	model string
	rec   spend.Recorder // nil: AI spend off
}

func (t liveTranscriber) Transcribe(ctx context.Context, audio []byte, filename, hint string) (string, error) {
	p := t.store.Get().Primary
	tr := &media.Transcriber{BaseURL: p.BaseURL, APIKey: p.APIKey, Model: t.model, Prompt: hint}
	text, err := tr.Transcribe(ctx, audio, filename)
	if err == nil && t.rec != nil {
		t.rec.Record(spend.Event{AccountID: spend.AccountFrom(ctx), Purpose: spend.PurposeTranscription, Model: t.model,
			InputTokens: tr.Used.InputTokens, OutputTokens: tr.Used.OutputTokens, AudioSeconds: tr.Used.Seconds, At: time.Now()})
	}
	return text, err
}

// attachmentFetcher downloads customer files from Chatwoot only. Inside
// Docker the bot reaches Chatwoot over plain http by a service name, while
// attachment links carry the public address (CHATWOOT_PUBLIC_URL).
func attachmentFetcher(cfg config.Config) *media.Fetcher {
	// Plain http only for a Docker service name (no dot), never a public host
	// set to http by mistake: that keeps failing closed.
	host := hostOf(cfg.ChatwootBaseURL)
	name, _, _ := strings.Cut(host, ":")
	internalHTTP := strings.HasPrefix(cfg.ChatwootBaseURL, "http://") && name != "" && !strings.Contains(name, ".")
	f := &media.Fetcher{Host: host, MaxBytes: 10 << 20, AllowHTTP: internalHTTP}
	if pub := hostOf(cfg.ChatwootPublicURL); pub != "" && !strings.EqualFold(pub, f.Host) {
		f.PublicHost = pub
		if internalHTTP {
			f.HostScheme = "http"
		}
	}
	return f
}

// adminBaseURL is the public scheme and host of /admin, taken from
// MCP_PUBLIC_URL (both are served by this process). It is empty unless that
// address is https (or local http for development), so a review link never
// points to an unexpected place.
func adminBaseURL(mcpURL string) string {
	u, err := url.Parse(mcpURL)
	if err != nil || u.Host == "" || u.User != nil {
		return ""
	}
	if u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "127.0.0.1") {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return ""
}

// openKnowledge connects the knowledge base and business profiles when
// DATABASE_URL is set. Without it the bot answers from the system prompt only.
func openKnowledge(cfg config.Config, embedder embed.Embedder, logger *slog.Logger) (*knowledge.Service, *profile.Postgres, func(), error) {
	if cfg.DatabaseURL == "" {
		logger.Info("knowledge base and business profiles disabled: set DATABASE_URL to enable them")
		return nil, nil, func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pg, err := knowledge.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, nil, err
	}
	if embedder.Model() == "" {
		logger.Warn("knowledge base on, but no embeddings provider: set one on /admin so the bot can search it")
	}
	return &knowledge.Service{
		Store: pg, Embedder: embedder,
		TopK: cfg.RAGTopK, MinScore: cfg.RAGMinScore, ChunkRunes: cfg.RAGChunkRunes,
	}, &profile.Postgres{Pool: pg.Pool}, pg.Pool.Close, nil
}

// startComments serves the Facebook Page comment webhook and scores new
// comments in the background, when the Meta settings and a database are set.
// It returns the admin queue, or nil (a nil interface) when off.
func startComments(cfg config.Config, db *profile.Postgres, profiles profile.Store, completer llm.Completer,
	kb comments.Retriever, reviewer comments.Reviewer, echoes *commentecho.Echoes, chats comments.ChatChecker, mux *http.ServeMux, logger *slog.Logger) admin.CommentQueue {
	if !cfg.CommentsEnabled() {
		logger.Info("page comments off: set META_APP_SECRET, META_VERIFY_TOKEN and META_PAGE_ID to collect Facebook comments")
		return nil
	}
	if db == nil {
		logger.Warn("page comments off: they need DATABASE_URL")
		return nil
	}
	log := logger.With("component", "comments")
	store := &comments.Postgres{Pool: db.Pool}
	(&comments.Webhook{AppSecret: cfg.MetaAppSecret, VerifyToken: cfg.MetaVerifyToken, PageID: cfg.MetaPageID,
		AccountID: cfg.MetaAccountID, Store: store, Logger: log}).Routes(mux)
	var graph *comments.Graph
	var posts comments.PostReader // nil: drafts without the post
	if cfg.MetaPageToken != "" {
		graph = &comments.Graph{BaseURL: "https://graph.facebook.com/" + cfg.MetaGraphVersion,
			PageID: cfg.MetaPageID, PageToken: cfg.MetaPageToken}
		posts = &comments.PostCache{Reader: graph}
	} else {
		log.Warn("page comment replies off: set META_PAGE_TOKEN to send them; drafts are written without the post")
	}
	worker := &comments.Worker{Store: store, Scorer: &comments.Scorer{LLM: completer, Profiles: profiles, Knowledge: kb, Logger: log},
		Logger: log, Timeout: cfg.LLMTimeout, Reviewer: reviewer, Profiles: profiles, Posts: posts}
	if jev, ok := reviewer.(*comments.JevReviewer); ok {
		worker.Sorter = jev // Jev sorts, the LLM writes (owner, 2026-11-13)
		log.Info("comment sorter: jev", "skip_other_at", comments.SkipOtherAt)
	}
	q := &comments.Queue{Store: store, Posts: posts, PublicText: cfg.CommentPublicReply, Echoes: echoes,
		Hours: &schedule.Postgres{Pool: db.Pool}}
	if graph != nil {
		q.Sender, q.Public = graph, graph
	}
	if cfg.CommentAutoSend && q.CanSend() {
		q.AutoSend, q.Chats = true, chats
		worker.AutoSend = q // owner, 2026-11-14: Jev sends the safest replies itself
	} else if cfg.CommentAutoSend {
		log.Warn("comment auto-send off: it needs META_PAGE_TOKEN")
	}
	go worker.Run(context.Background(), 20*time.Second)
	log.Info("page comments on", "path", comments.WebhookPath, "account_id", cfg.MetaAccountID, "sending", q.CanSend(),
		"public_reply", q.PublicReply() != "", "auto_send", q.AutoSend)
	return q
}

// referralStore keeps referrals and chat links when the Messenger
// pass-through is on and there is a database; otherwise nil, and no
// Messenger ids are kept.
func referralStore(cfg config.Config, profiles *profile.Postgres) *referral.Postgres {
	if profiles == nil || !cfg.MessengerProxyEnabled() {
		return nil
	}
	return &referral.Postgres{Pool: profiles.Pool}
}

// botChatLinks and adminAds keep a nil store a nil interface, which turns
// chat linking and the ad views off.
func botChatLinks(s *referral.Postgres) bot.ChatLinker {
	if s == nil {
		return nil
	}
	return s
}

func adminAds(s *referral.Postgres) admin.AdSources {
	if s == nil {
		return nil
	}
	return s
}

// startReferrals serves the Messenger pass-through in front of Chatwoot and
// keeps where each chat came from (#155), when it is configured and there is
// a database. Old referrals and chat links are deleted daily.
func startReferrals(cfg config.Config, store *referral.Postgres, mux *http.ServeMux, logger *slog.Logger) {
	if !cfg.MessengerProxyEnabled() {
		logger.Info("messenger referrals off: set MESSENGER_APP_SECRET and CHATWOOT_MESSENGER_URL to keep which ad brought each chat")
		return
	}
	if store == nil {
		logger.Warn("messenger referrals off: they need DATABASE_URL")
		return
	}
	log := logger.With("component", "referrals")
	(&referral.Proxy{AppSecret: cfg.MessengerAppSecret, Upstream: cfg.ChatwootMessengerURL,
		Timeout: 8 * time.Second, Store: store, Logger: log}).Routes(mux)
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			n, err := store.Prune(ctx, time.Now())
			if err == nil {
				var m int64
				m, err = store.PruneChats(ctx, time.Now())
				n += m
			}
			if err != nil {
				log.Warn("prune messenger referrals failed", "error", err)
			} else if n > 0 {
				log.Info("old messenger referrals deleted", "count", n)
			}
			cancel()
			time.Sleep(24 * time.Hour)
		}
	}()
	log.Info("messenger referrals on", "path", referral.WebhookPath, "upstream_host", cfg.ChatwootMessengerURL.Host)
}

// commentReviewer is the shadow reviewer of drafted comment replies, or nil
// (a nil interface) when COMMENT_REVIEWER=off. It records what it would do
// and sends only through auto-send (COMMENT_AUTO_SEND=on).
func commentReviewer(cfg config.Config, current settings.LLM, completer llm.Completer, rec spend.Recorder, logger *slog.Logger) comments.Reviewer {
	switch cfg.CommentReviewer {
	case "jev":
		logger.Info("comment reviewer (shadow): jev", "model", cfg.TypeSafeModel)
		return &comments.JevReviewer{APIKey: cfg.TypeSafeAPIKey, Model: cfg.TypeSafeModel}
	case "llm":
		if cfg.CommentReviewModel == "" {
			logger.Info("comment reviewer (shadow): main model")
			return &comments.LLMReviewer{LLM: completer}
		}
		sw := &llm.Switch{}
		sw.Set(settings.NewCompleter(settings.RewriteSettings(current, cfg.CommentReviewModel), cfg.LLMTimeout, logger))
		logger.Info("comment reviewer (shadow): llm", "model", cfg.CommentReviewModel)
		return &comments.LLMReviewer{LLM: metered(sw, rec, spend.PurposeCommentReview, cfg.MetaAccountID), Model: cfg.CommentReviewModel}
	}
	return nil
}

// webStore is the website pages store, or nil without a database.
func webStore(p *profile.Postgres) websync.Store {
	if p == nil {
		return nil
	}
	return &websync.Postgres{Pool: p.Pool}
}

// pendingStore keeps AI-app edits waiting for approval, or nil without a database.
func pendingStore(p *profile.Postgres) pending.Store {
	if p == nil {
		return nil
	}
	return &pending.Postgres{Pool: p.Pool}
}

// salesStore keeps sales, or nil without a database.
func salesStore(p *profile.Postgres) *sales.Postgres {
	if p == nil {
		return nil
	}
	return &sales.Postgres{Pool: p.Pool}
}

// startSales watches conversation updates for the "paid" label and staff
// #paid notes; nil without a database. The reader (optional) credits each
// sale to the bot or staff; notes (the bot token) confirms a #paid note.
func startSales(st *sales.Postgres, reader *chatwoot.Reader, notes sales.Notes, logger *slog.Logger) *sales.Recorder {
	if st == nil {
		return nil
	}
	rec := &sales.Recorder{Store: st, Notes: notes, Logger: logger.With("component", "sales")}
	if reader != nil {
		rec.Messages = reader
	}
	rec.Start(context.Background())
	return rec
}

// botSales and adminSales keep a nil store a nil interface.
func botSales(st *sales.Postgres) bot.SlipRecorder {
	if st == nil {
		return nil
	}
	return st
}

func adminSales(st *sales.Postgres) sales.Store {
	if st == nil {
		return nil
	}
	return st
}

// staffCorrections turns staff "#fix" notes into FAQs on /admin → Approvals.
// It is on only when that page can apply them: MCP on, with its database and
// the admin password (the same conditions as srvMCP below).
func staffCorrections(cfg config.Config, mcpStore *mcp.Postgres, profiles *profile.Postgres, reader *chatwoot.Reader) bot.Corrector {
	st := pendingStore(profiles)
	if !cfg.MCPEnabled || mcpStore == nil || cfg.AdminPassword == "" || st == nil {
		return nil
	}
	svc := &corrections.Service{Pending: st}
	if reader != nil {
		svc.Messages = reader
	}
	return svc
}

// adminApprover keeps a nil MCP server a nil interface (approvals off).
func adminApprover(s *mcp.Server) admin.Approver {
	if s == nil || s.Pending == nil {
		return nil
	}
	return s
}

// adminEvents is the admin change log, or nil without a database.
func adminEvents(p *profile.Postgres, retentionDays int) audit.Store {
	if p == nil {
		return nil
	}
	return &audit.Postgres{Pool: p.Pool, RetentionDays: retentionDays}
}

// placesStore remembers Chatwoot account and inbox names, or nil without a database.
func placesStore(p *profile.Postgres) *places.Postgres {
	if p == nil {
		return nil
	}
	return &places.Postgres{Pool: p.Pool}
}

// adminPlaces keeps a nil store a nil interface.
// mcpChecker keeps a nil syncer a nil interface (a typed nil would show the
// sync_source tool and then panic).
func mcpChecker(s *websync.Syncer) mcp.Checker {
	if s == nil {
		return nil
	}
	return s
}

func adminPlaces(p *places.Postgres) admin.Places {
	if p == nil {
		return nil
	}
	return p
}

// adminAccess is the /admin Access verifier, or nil (password only).
func adminAccess(cfg config.Config) admin.Identifier {
	if cfg.CFAccessAdminAUD == "" {
		return nil
	}
	return &cfaccess.Verifier{TeamDomain: cfg.CFAccessTeamDomain, AUD: cfg.CFAccessAdminAUD}
}

// oauthApps keeps a nil store a nil interface.
func oauthApps(p *oauth.Postgres) oauth.Store {
	if p == nil {
		return nil
	}
	return p
}

// mcpTokens keeps a nil store a nil interface, so the admin hides the page.
func mcpTokens(p *mcp.Postgres) mcp.Tokens {
	if p == nil {
		return nil
	}
	return p
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// startAutoResolve resolves chats the bot finished, every 15 minutes. It needs
// the reader token: the bot token cannot list conversations.
func startAutoResolve(cfg config.Config, reader *chatwoot.Reader, logger *slog.Logger) {
	if cfg.BotResolveAfter <= 0 || reader == nil {
		logger.Info("auto-resolve off: needs CHATWOOT_READER_TOKEN and BOT_RESOLVE_AFTER above 0")
		return
	}
	s := &autoresolve.Sweeper{
		List: reader, Chat: chatwoot.New(cfg.ChatwootBaseURL, cfg.ChatwootBotToken, nil),
		After: cfg.BotResolveAfter, Now: time.Now, Logger: logger.With("component", "autoresolve"),
	}
	logger.Info("auto-resolve on", "after", cfg.BotResolveAfter.String())
	go s.Run(context.Background(), 15*time.Minute)
}

// openNudgeSettings loads the owner's per-account follow-up settings
// (/admin/nudge), kept next to the AI provider settings on the data volume.
// BOT_NUDGE_* give the values until the owner saves an account. A damaged
// file turns every account off (bad entries only their account) and is logged.
func openNudgeSettings(cfg config.Config, logger *slog.Logger) *nudge.SettingsStore {
	path := filepath.Join(filepath.Dir(cfg.SettingsPath), "nudge-settings.json")
	s, err := nudge.OpenSettings(path, nudge.Defaults{After: cfg.BotNudgeAfter, Text: cfg.BotNudgeText,
		Write: cfg.BotNudgeWrite, Accounts: cfg.BotNudgeAccounts, ResolveAfter: cfg.BotResolveAfter})
	if err != nil {
		logger.Error("nudge settings: damaged file or entries are off", "error", err)
	}
	return s
}

// startNudge sends the one follow-up to quiet priced chats, every 15 minutes,
// to each account whose rule is on. Like auto-resolve it needs the reader
// token to list conversations. The writer uses the small (rewrite) model;
// an account's fixed text is its fallback.
func startNudge(cfg config.Config, rules *nudge.SettingsStore, reader *chatwoot.Reader, hours bot.Hours, small llm.Completer, pics nudge.Pictures, logger *slog.Logger) {
	if reader == nil {
		logger.Info("follow-up nudge off: needs CHATWOOT_READER_TOKEN")
		return
	}
	s := &nudge.Sweeper{
		List: reader, Chat: nudgeChat{Reader: reader, Client: chatwoot.New(cfg.ChatwootBaseURL, cfg.ChatwootBotToken, nil)},
		Rules: rules, Writer: &nudge.LLMWriter{LLM: small}, Pictures: pics,
		Now: time.Now, Logger: logger.With("component", "nudge"),
	}
	if hours != nil {
		s.Hours = hours
	}
	d := rules.Defaults()
	logger.Info("follow-up nudge ready: each account's setting on /admin/nudge",
		"default_after", d.After.String(), "default_accounts", d.Accounts, "default_written", d.Write)
	go s.Run(context.Background(), 15*time.Minute)
}

// followUpPictures lets a follow-up end with one ticked review picture; the
// bot sends it with its own token and its no-repeat rules.
type followUpPictures struct{ b *bot.Bot }

func (p followUpPictures) FollowUpPicture(ctx context.Context, acct int64, c nudge.Conversation) (bool, error) {
	return p.b.FollowUpPicture(ctx, acct, c.InboxID, c.ContactID, c.ID, bot.ChannelVerified(c.Channel, c.HmacVerified))
}

// nudgeChat reads messages with the reader token and writes with the bot
// token, so the follow-up is sent as the bot.
type nudgeChat struct {
	*chatwoot.Reader
	*chatwoot.Client
}

// adminGaps reads the gap report from Chatwoot with the reader token; without
// it the page shows how to turn it on (a nil interface, not a nil pointer).
func adminGaps(reader *chatwoot.Reader) admin.GapFinder {
	if reader == nil {
		return nil
	}
	return &gaps.Finder{Source: reader}
}

// adminRatings keeps reply ratings in the database; nil turns the page off.
func adminRatings(profiles *profile.Postgres) ratings.Store {
	if profiles == nil {
		return nil
	}
	return &ratings.Postgres{Pool: profiles.Pool}
}

// adminReplies lists recent bot replies with the reader token; nil without it.
func adminReplies(reader *chatwoot.Reader) admin.ReplyFeed {
	if reader == nil {
		return nil
	}
	return &ratings.Feed{Source: reader}
}

// openAlertSettings loads the owner's Alerts page settings, kept next to the
// AI provider settings on the data volume. The environment gives the values
// until the owner saves. A broken file is logged and the defaults are used, so
// the bot keeps answering; the next save on /admin/alerts replaces it.
func openAlertSettings(cfg config.Config, logger *slog.Logger) *alerts.SettingsStore {
	path := filepath.Join(filepath.Dir(cfg.SettingsPath), "alert-settings.json")
	s, err := alerts.OpenSettings(path, alerts.Defaults{SpikeShare: cfg.Alerts.HandoffSpikeShare,
		ReplyLimit: alerts.Limit{Max: cfg.Alerts.ReplyLimit, Window: cfg.Alerts.ReplyLimitWindow}})
	if err != nil {
		logger.Error("alert settings not loaded: using the defaults", "error", err)
	}
	return s
}

// startAlerts watches the bot for its own failures, checked every minute.
// Without a Slack webhook they show on /admin and in the log only.
func startAlerts(cfg config.Config, rules alerts.Rules, logger *slog.Logger) *alerts.Monitor {
	var n alerts.Notifier // nil interface without a webhook
	if cfg.Alerts.SlackWebhookURL != "" {
		n = alerts.Slack{URL: cfg.Alerts.SlackWebhookURL}
	}
	m := alerts.New(alerts.Options{Notifier: n, Label: cfg.Alerts.Environment, SpikeShare: cfg.Alerts.HandoffSpikeShare,
		Rules: rules, Location: cfg.Location, Logger: logger.With("component", "alerts")})
	logger.Info("bot alerts on", "slack", n != nil, "reply_limit", cfg.Alerts.ReplyLimit, "reply_limit_window", cfg.Alerts.ReplyLimitWindow.String())
	go m.Run(context.Background(), time.Minute)
	return m
}

// leadsStore keeps the lead list in the database; nil without one.
func leadsStore(profiles *profile.Postgres) *leads.Postgres {
	if profiles == nil {
		return nil
	}
	return &leads.Postgres{Pool: profiles.Pool}
}

// botLeads and adminLeads keep a nil store a nil interface, which turns
// lead recording and the Leads page off.
func botLeads(s *leads.Postgres) bot.LeadRecorder {
	if s == nil {
		return nil
	}
	return s
}

// adminInventory keeps a nil store a nil interface, which turns the
// Inventory & prices page off (no database).
// botInventory gives the bot each business's live items; nil (no
// database) leaves inventory out of replies.
func botInventory(profiles *profile.Postgres) bot.InventoryReader {
	if profiles == nil {
		return nil
	}
	return &inventory.Postgres{Pool: profiles.Pool}
}

func adminInventory(profiles *profile.Postgres) admin.InventoryBook {
	if profiles == nil {
		return nil
	}
	return &inventory.Postgres{Pool: profiles.Pool}
}

// maxInboxFile is the largest file the Inbox passes on. Chatwoot takes files
// of up to 40 MB, more than the bot reads (attachmentFetcher).
const maxInboxFile = 40 << 20

// inboxTurns shares Chatwoot's threads between everything the Inbox does.
func inboxTurns(cfg config.Config, logger *slog.Logger) *turns.Pool {
	if cfg.ChatwootWebThreadsWrong && cfg.ChatwootReaderToken != "" {
		logger.Error("CHATWOOT_WEB_THREADS is missing or not 3 to 100; the Inbox takes it as the smallest. Set it to Chatwoot's RAILS_MAX_THREADS", "used", cfg.ChatwootWebThreads)
	}
	return turns.New(cfg.ChatwootWebThreads)
}

// adminInbox shows the chats; nil without the reader's token, which is what
// sees them. Without a database the customer column has fewer facts and nobody
// has chats of their own.
func adminInbox(cfg config.Config, profiles *profile.Postgres, stages *leads.Postgres, pool *turns.Pool, logger *slog.Logger) *admin.InboxPage {
	if cfg.ChatwootReaderToken == "" {
		return nil
	}
	files := attachmentFetcher(cfg)
	files.MaxBytes = maxInboxFile
	files.Through = pool.Through
	chats := inbox.NewService(chatwoot.NewInboxReader(cfg.ChatwootBaseURL, cfg.ChatwootReaderToken, pool))
	chats.Logger = logger
	page := &admin.InboxPage{Chats: chats, Files: files, Turns: pool}
	if stages != nil {
		page.Stages = stages
	}
	if profiles != nil {
		page.Users = &inbox.Postgres{Pool: profiles.Pool}
		page.Quotes = &inventory.Postgres{Pool: profiles.Pool}
		// Without a database nothing could tell a message that was sent already.
		page.Desk = &desk.Desk{Sends: &inbox.Postgres{Pool: profiles.Pool, Logger: logger}, Turns: pool, Logger: logger}
	}
	return page
}

func adminLeads(s *leads.Postgres) admin.LeadList {
	if s == nil {
		return nil
	}
	return s
}
