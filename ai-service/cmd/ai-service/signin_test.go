package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/admin"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/config"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/identity"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/mail"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
)

// Sign-in as wired into the program. Issue: DEV-Johnstocker/chatwoot#1

func signInConfig() config.Config {
	return config.Config{AdminPassword: "correct horse battery", DatabaseURL: "postgres://db/ai",
		SecretKey: make([]byte, 32), AppListenAddr: "127.0.0.1:0", LLMTimeout: time.Second,
		AppPublicURL: "https://app.example.com", AdminPublicURL: "https://team.example.com", SMTPPort: "587"}
}

func TestPeople_OffWithoutKey(t *testing.T) {
	// Arrange
	cfg := signInConfig()
	cfg.SecretKey, cfg.AppListenAddr = nil, ""

	// Act
	service, err := newPeople(cfg, &profile.Postgres{}, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	(&admin.Handler{Password: cfg.AdminPassword, People: service, Logger: slog.New(slog.DiscardHandler)}).Routes(mux)

	// Assert: /admin asks for the shared password, as it did before people.
	if err != nil || service != nil {
		t.Fatalf("service %v, %v", service, err)
	}
	for path, want := range map[string]int{"/admin": 401, "/admin/team": 404, "/admin/signin": 404, "/admin/welcome": 404, "/admin/forgot": 404} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Accept", "text/html")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
}

func TestPeople_Wired(t *testing.T) {
	// Arrange
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	// Act
	service, err := newPeople(signInConfig(), &profile.Postgres{}, logger)

	// Assert
	if err != nil || service == nil || service.Store == nil || service.Sealer == nil ||
		service.AppURL != "https://app.example.com" || service.TeamURL != "https://team.example.com" {
		t.Fatalf("%+v %v", service, err)
	}
	if service.Mail != nil || strings.Count(logs.String(), `"level":"WARN"`) != 1 {
		t.Fatalf("without SMTP: mailer %v, log %s", service.Mail, logs.String())
	}
}

func TestPeople_Mailer(t *testing.T) {
	// Arrange
	cfg := signInConfig()
	cfg.SMTPAddress, cfg.SMTPUsername, cfg.SMTPPassword = "smtp.example.com", "pronto", "word"
	cfg.MailFrom = "no-reply@example.com"

	// Act
	service, err := newPeople(cfg, &profile.Postgres{}, slog.New(slog.DiscardHandler))

	// Assert
	want := mail.SMTP{Addr: "smtp.example.com:587", Username: "pronto", Password: "word", From: "no-reply@example.com"}
	if err != nil || service.Mail != people.Mailer(want) {
		t.Fatalf("%v", err)
	}
}

func TestIdentity_OnlyWithTokenAndSignIn(t *testing.T) {
	// Arrange
	on := signInConfig()
	on.ChatwootBaseURL, on.ChatwootPlatformToken = "http://chatwoot.example.com", "platform-secret"
	noToken, noSignIn := on, on
	noToken.ChatwootPlatformToken, noSignIn.SecretKey = "", nil
	withReader := on
	withReader.ChatwootReaderToken = "reader-secret"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	// Act
	service := newIdentity(on, &profile.Postgres{}, nil, logger)
	offs := []any{newIdentity(noToken, &profile.Postgres{}, nil, logger) == nil, newIdentity(noSignIn, &profile.Postgres{}, nil, logger) == nil, newIdentity(on, nil, nil, logger) == nil}

	reading := newIdentity(withReader, &profile.Postgres{}, nil, logger)

	// Assert
	if reading.Inboxes == nil || service.Inboxes != nil {
		t.Error("the list of inboxes comes from the reader, when there is one")
	}
	if service == nil || service.Store == nil || service.Platform == nil || service.Logger == nil {
		t.Fatalf("%+v", service)
	}
	for i, off := range offs {
		if off != true {
			t.Errorf("case %d is on", i)
		}
	}
	if strings.Count(logs.String(), `"level":"WARN"`) != 2 || strings.Contains(logs.String(), "platform-secret") {
		t.Errorf("log %s", logs.String())
	}
}

func TestReaderInboxes(t *testing.T) {
	// Arrange
	code, body := http.StatusOK, `{"payload":[{"id":31},{"id":32}]}`
	cw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/accounts/3/inboxes" {
			t.Errorf("asked %s", r.URL.Path)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	defer cw.Close()
	list := readerInboxes(config.Config{ChatwootBaseURL: cw.URL, ChatwootReaderToken: "reader-secret"}, nil)

	// Act
	ids, err := list(context.Background(), 3)
	code, body = http.StatusUnauthorized, `{"error":"You are not authorized to access this account"}`
	_, refused := list(context.Background(), 3)
	body = `{"error":"Invalid Access Token"}`
	_, noToken := list(context.Background(), 3)
	code = http.StatusBadGateway
	_, down := list(context.Background(), 3)

	// Assert
	if err != nil || !slices.Equal(ids, []int64{31, 32}) {
		t.Errorf("%v %v", ids, err)
	}
	if !errors.Is(refused, identity.ErrNotConnected) || down == nil || errors.Is(down, identity.ErrNotConnected) || noToken == nil || errors.Is(noToken, identity.ErrNotConnected) {
		t.Errorf("refused %v, down %v, without the reader's token %v", refused, down, noToken)
	}
}

// running starts both addresses as run does, and returns their URLs.
func running(t *testing.T) (main, app string, listeners []net.Listener, stop chan os.Signal, done chan error) {
	t.Helper()
	cfg := signInConfig()
	logger := slog.New(slog.DiscardHandler)
	h := &admin.Handler{Password: cfg.AdminPassword, Logger: logger,
		People: &people.Service{Store: peopletest.NewStore(), Logger: logger}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {})
	servers := []*http.Server{httpServer(cfg, "127.0.0.1:0", mux), appServer(cfg, h)}
	listeners, err := listen(servers)
	if err != nil {
		t.Fatal(err)
	}
	stop, done = make(chan os.Signal, 1), make(chan error, 1)
	closed := make(chan struct{})
	go func() {
		done <- serve(stop, servers, listeners, logger, func(ctx context.Context) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("no deadline")
			}
			close(closed)
			return nil
		})
		select {
		case <-closed:
		default:
			t.Error("the sign-in service was not closed")
		}
	}()
	return "http://" + listeners[0].Addr().String(), "http://" + listeners[1].Addr().String(), listeners, stop, done
}

func status(url string) int {
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := client.Get(url)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func TestAppServer_Separate(t *testing.T) {
	// Arrange
	main, app, _, stop, done := running(t)

	// Act
	signIn, appHealth, appTeam, health := status(app+"/admin/signin"), status(app+"/healthz"), status(app+"/admin/team"), status(main+"/healthz")
	stop <- syscall.SIGTERM
	err := <-done

	// Assert
	if signIn != 200 || appHealth != 404 || appTeam != 404 || health != 200 {
		t.Fatalf("signin %d, app healthz %d, app team %d, main healthz %d", signIn, appHealth, appTeam, health)
	}
	if err != nil || status(app+"/admin/signin") != 0 || status(main+"/healthz") != 0 {
		t.Fatalf("still serving after the stop: %v", err)
	}
}

func TestAppServer_StopsWhenTheOtherFails(t *testing.T) {
	// Arrange
	main, app, listeners, _, done := running(t)
	if status(app+"/admin/signin") != 200 || status(main+"/healthz") != 200 {
		t.Fatal("not serving")
	}

	// Act: the main listener dies.
	_ = listeners[0].Close()
	err := <-done

	// Assert
	if err == nil || status(app+"/admin/signin") != 0 {
		t.Fatalf("the client address outlived the main one: %v", err)
	}
}

func TestListen_EitherPortTaken(t *testing.T) {
	// Arrange
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	cfg := signInConfig()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	_ = free.Close()

	// Act: the client address's port is the one taken.
	listeners, err := listen([]*http.Server{httpServer(cfg, addr, nil), httpServer(cfg, taken.Addr().String(), nil)})
	_, mainErr := listen([]*http.Server{httpServer(cfg, taken.Addr().String(), nil)})

	// Assert: each fails naming its variable, and the first port is given back.
	if err == nil || listeners != nil || !strings.HasPrefix(err.Error(), "APP_LISTEN_ADDR: ") {
		t.Fatalf("%v %v", listeners, err)
	}
	if mainErr == nil || !strings.HasPrefix(mainErr.Error(), "LISTEN_ADDR: ") {
		t.Fatalf("%v", mainErr)
	}
	again, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("the first port is still held: %v", err)
	}
	_ = again.Close()
}

func TestAppServer_SameTimeouts(t *testing.T) {
	// Arrange
	cfg := signInConfig()
	cfg.AppListenAddr = ":8090"

	// Act
	app := appServer(cfg, &admin.Handler{People: &people.Service{Store: peopletest.NewStore()}})
	main := httpServer(cfg, ":8080", nil)

	// Assert
	if app.Addr != ":8090" || app.ReadHeaderTimeout != main.ReadHeaderTimeout || app.ReadTimeout != main.ReadTimeout ||
		app.WriteTimeout != main.WriteTimeout || main.WriteTimeout != 47*time.Second {
		t.Fatalf("app %+v", app)
	}
}
