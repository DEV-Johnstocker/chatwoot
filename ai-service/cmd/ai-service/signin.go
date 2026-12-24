// Each person's own sign-in, and the two HTTP servers: the main one and the
// address clients use (admin.Handler.AppRoutes), which serves nothing else.
// Issue: DEV-Johnstocker/chatwoot#1
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/admin"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/config"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/mail"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// shutdownWait is how long requests, and then queued mail, have to finish.
const shutdownWait = 20 * time.Second

// newPeople builds the sign-in service; nil when sign-in is off, which leaves
// /admin with the shared password only.
func newPeople(cfg config.Config, db *profile.Postgres, logger *slog.Logger) (*people.Service, error) {
	if !cfg.PeopleSignIn() {
		return nil, nil
	}
	sealer, err := people.NewSealer(cfg.SecretKey)
	if err != nil {
		return nil, err
	}
	s := &people.Service{
		Store: &people.Postgres{Pool: db.Pool}, Sealer: sealer,
		AppURL: cfg.AppPublicURL, TeamURL: cfg.AdminPublicURL,
		Logger: logger.With("component", "people"),
	}
	// Assign only when set: a zero value in the interface would be a mailer.
	if cfg.SMTPAddress != "" {
		s.Mail = mail.SMTP{Addr: net.JoinHostPort(cfg.SMTPAddress, cfg.SMTPPort),
			Username: cfg.SMTPUsername, Password: cfg.SMTPPassword, From: cfg.MailFrom}
	} else {
		logger.Warn("sign-in mail off: set SMTP_ADDRESS and MAIL_FROM; invitation links are shown to the inviter and password reset emails are not sent")
	}
	return s, nil
}

// newIdentity gives people their own Chatwoot users; nil without a platform
// token or without sign-in, and the Inbox is then read-only.
func newIdentity(cfg config.Config, db *profile.Postgres, pool *turns.Pool, logger *slog.Logger) *identity.Service {
	if cfg.ChatwootPlatformToken == "" {
		return nil
	}
	if !cfg.PeopleSignIn() || db == nil {
		logger.Warn("chat replies as oneself off: CHATWOOT_PLATFORM_TOKEN needs PRONTO_SECRET_KEY and DATABASE_URL")
		return nil
	}
	s := &identity.Service{Store: &identity.Postgres{Pool: db.Pool},
		Platform: chatwoot.NewPlatform(cfg.ChatwootBaseURL, cfg.ChatwootPlatformToken).Through(pool.Through),
		Logger:   logger.With("component", "identity")}
	if cfg.ChatwootReaderToken != "" {
		s.Inboxes = readerInboxes(cfg, pool)
	}
	return s
}

// readerInboxes lists a business's inboxes as the Inbox page sees them.
func readerInboxes(cfg config.Config, pool *turns.Pool) func(context.Context, int64) ([]int64, error) {
	reader := chatwoot.NewInboxReader(cfg.ChatwootBaseURL, cfg.ChatwootReaderToken, pool)
	return func(ctx context.Context, account int64) ([]int64, error) {
		all, err := reader.Inboxes(ctx, account)
		if errors.Is(err, inbox.ErrNotConnected) {
			return nil, fmt.Errorf("%w (%w)", identity.ErrNotConnected, err)
		}
		ids := make([]int64, 0, len(all))
		for _, i := range all {
			ids = append(ids, i.ID)
		}
		return ids, err
	}
}

// httpServer is one of the service's servers; both take the same time limits.
func httpServer(cfg config.Config, addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// The admin test chat waits for a full bot reply (the bot Timeout).
		WriteTimeout: 2*cfg.LLMTimeout + 45*time.Second,
	}
}

// appServer is the client address. h.People must be set.
func appServer(cfg config.Config, h *admin.Handler) *http.Server {
	mux := http.NewServeMux()
	h.AppRoutes(mux)
	return httpServer(cfg, cfg.AppListenAddr, mux)
}

// listenVars names the setting behind each server, in the order run lists
// them: the main one, then the client address.
var listenVars = []string{"LISTEN_ADDR", "APP_LISTEN_ADDR"}

// listen opens every server's port before any of them serves, so a port that
// cannot be had stops the start.
func listen(servers []*http.Server) ([]net.Listener, error) {
	var listeners []net.Listener
	for i, s := range servers {
		l, err := net.Listen("tcp", s.Addr)
		if err != nil {
			for _, open := range listeners {
				_ = open.Close()
			}
			return nil, fmt.Errorf("%s: %w", listenVars[i], err)
		}
		listeners = append(listeners, l)
	}
	return listeners, nil
}

// serve runs the servers until a signal arrives or one of them fails, then
// stops them all against one deadline and runs after with what is left of it.
// It returns the failure.
func serve(stop <-chan os.Signal, servers []*http.Server, listeners []net.Listener, logger *slog.Logger,
	after func(context.Context) error) error {
	failed := make(chan error, len(servers))
	for i, s := range servers {
		go func() { failed <- s.Serve(listeners[i]) }()
	}
	var err error
	select {
	case err = <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	case sig := <-stop:
		logger.Info("shutting down", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	stopped := make(chan error, len(servers))
	for _, s := range servers {
		go func() { stopped <- s.Shutdown(ctx) }()
	}
	for range servers {
		if e := <-stopped; e != nil {
			logger.Warn("http shutdown", "error", e)
		}
	}
	if e := after(ctx); e != nil {
		logger.Warn("shutdown unfinished", "error", e)
	}
	return err
}
