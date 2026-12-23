// The sign-in pages and the personal session behind them. The same pages serve
// the Pronto team at /admin and clients on their own address; signInRoutes is
// told which side it is. The pages are open to anyone, work without script (it
// only adds Copy and Show password), and use no cookie but their own.
//
// The session cookie holds a random token; only its hash is stored. The flows
// and their limits are in internal/people, the per-address limits in admin.go.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"context"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/cfaccess"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratelimit"
)

const (
	sessionCookieName = "pronto_session"
	signInPath        = "/admin/signin"
	signInTemplate    = "signin.html" // the one page kind without Web Awesome
	// maxSignInForm bounds what a stranger can make us read.
	maxSignInForm = 8 << 10
)

type personKey struct{}

// personOf is who is signed in as themselves; false for the shared password and
// Cloudflare Access.
func personOf(r *http.Request) (people.Person, bool) {
	p, ok := r.Context().Value(personKey{}).(people.Person)
	return p, ok
}

// personName is what the menu calls them, "" for no person.
func personName(r *http.Request) string {
	p, ok := personOf(r)
	if !ok {
		return ""
	}
	if p.Name != "" {
		return p.Name
	}
	return p.Email
}

// withPerson marks the request as p's, also for the change history.
func withPerson(r *http.Request, p people.Person) *http.Request {
	ctx := context.WithValue(r.Context(), personKey{}, p)
	return r.WithContext(context.WithValue(ctx, actorKey{}, p.Email))
}

// sessionFor is the request's session, when it belongs on this side. It may
// still be waiting for its code. An error means it could not be read, which is
// not the same as there being none: the cookie must be kept.
func (h *Handler) sessionFor(r *http.Request, side people.Side) (people.Session, bool, error) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return people.Session{}, false, nil
	}
	read := h.People.Store.Session
	if refreshes(r) {
		read = h.People.Store.PeekSession
	}
	sess, err := read(r.Context(), people.HashToken(c.Value), time.Now())
	switch {
	case errors.Is(err, people.ErrNotFound):
		return people.Session{}, false, nil
	case err != nil:
		h.Logger.Error("admin: session not read", "error", err)
		return people.Session{}, false, err
	}
	return sess, side.Admits(sess.Person.Role), nil
}

// unreadable answers a request whose session could not be read.
func unreadable(w http.ResponseWriter) {
	http.Error(w, "your sign-in could not be checked; try again in a moment", http.StatusInternalServerError)
}

// requirePerson admits only a finished personal session of this side. It does
// not check cross-origin posts or which business the person may use: the
// caller does.
func (h *Handler) requirePerson(side people.Side, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok, err := h.sessionFor(r, side)
		switch {
		case err != nil:
			unreadable(w)
		case !ok:
			http.Redirect(w, r, signInPath, http.StatusSeeOther)
		case !sess.CodeOK:
			http.Redirect(w, r, codeStepPath(sess.Person), http.StatusSeeOther)
		default:
			next.ServeHTTP(w, withPerson(r, sess.Person))
		}
	})
}

// codeStepPath is the page a session waiting for its code goes to.
func codeStepPath(p people.Person) string {
	if p.HasCode {
		return "/admin/signin/code"
	}
	return "/admin/signin/setup"
}

// sessionCookie is Secure everywhere but on this machine. Behind the tunnel the
// request arrives without TLS, so r.TLS cannot decide it.
func sessionCookie(r *http.Request, token string, maxAge int) *http.Cookie {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	return &http.Cookie{Name: sessionCookieName, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: !local, SameSite: http.SameSiteStrictMode}
}

// signInPages serves the open pages of one side.
type signInPages struct {
	h    *Handler
	side people.Side
}

// signInView is what signin.html shows.
type signInView struct {
	Step string // which page
	Team bool
	// Shared offers the shared admin password.
	Shared bool
	// Error and Notice name a message; the template words it.
	Error, Notice string
	Wait          int  // minutes until the limiter lets this address try again
	Mail          bool // a reset link can be sent
	Email         string
	Name          string // the welcome page: what customers may see
	Token         string // the welcome link's
	Backup        bool   // the code page asks for a backup code
	Invite        *inviteView
	Key           []string      // the key to type into an app, in groups of four
	QR            template.HTML // AppLink as a picture; "" when it cannot be drawn
	AppLink       template.URL
	Codes         []string
	Home          string
	Back          string // where the language switch returns; "" hides it
}

// inviteView is what an invitation is to.
type inviteView struct {
	Team     bool
	Business string // "" when not known
	Owner    bool
}

// signInRoutes registers the open pages, and the files every page loads: they
// hold nothing private. People must be set.
func (h *Handler) signInRoutes(mux *http.ServeMux, side people.Side) {
	s := &signInPages{h: h, side: side}
	protect := http.NewCrossOriginProtection()
	open := func(pattern string, f http.HandlerFunc) {
		mux.Handle(pattern, secureHeaders(protect.Handler(f)))
	}
	open("GET /admin/signin", s.showSignIn)
	open("POST /admin/signin", s.signIn)
	open("GET /admin/signin/code", s.showCode)
	open("POST /admin/signin/code", s.code)
	open("GET /admin/signin/setup", s.showSetup)
	open("POST /admin/signin/setup", s.setup)
	open("GET /admin/welcome", s.showWelcome)
	open("POST /admin/welcome", s.welcome)
	open("GET /admin/forgot", s.showForgot)
	open("POST /admin/forgot", s.forgot)
	open("POST /admin/signout", s.signOut)
	open("POST /admin/signin/lang", s.setLang)
	open("GET /admin/static/admin.js", serveScript)
	for _, a := range uiAssets { // for the pages behind the sign-in
		open("GET "+a.path, a.ServeHTTP)
	}
}

func (s *signInPages) render(w http.ResponseWriter, r *http.Request, status int, v signInView) {
	v.Team = s.side == people.SideTeam
	v.Shared = v.Team && !s.outsider(r)
	v.Mail = s.h.People.Mail != nil
	s.h.renderPage(w, r, status, signInTemplate, v)
}

// outsider reports a person verified by Cloudflare Access who is not an owner:
// the shared password is not for them (requireAuth).
func (s *signInPages) outsider(r *http.Request) bool {
	tok := r.Header.Get(cfaccess.Header)
	if s.h.AdminAccess == nil || tok == "" {
		return false
	}
	id, err := s.h.AdminAccess.Verify(r.Context(), tok)
	return err == nil && !s.h.isOwner(id.Email)
}

// home is where a signed-in person of this side starts.
func (s *signInPages) home() string {
	if s.side == people.SideClient {
		return "/admin/inventory"
	}
	return "/admin"
}

// form reads a small posted form, or answers 415 or 400. Both come before
// anything is counted or looked up.
func (s *signInPages) form(w http.ResponseWriter, r *http.Request) bool {
	if !plainForm(w, r) {
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSignInForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *signInPages) keep(w http.ResponseWriter, r *http.Request, token string) {
	age := people.ClientMaxAge
	if s.side == people.SideTeam {
		age = people.TeamMaxAge
	}
	http.SetCookie(w, sessionCookie(r, token, int(age.Seconds())))
}

// toSignIn drops the cookie and returns to the start, saying why if given.
func (s *signInPages) toSignIn(w http.ResponseWriter, r *http.Request, why string) {
	http.SetCookie(w, sessionCookie(r, "", -1))
	to := signInPath
	if why != "" {
		to += "?why=" + why
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// failed answers an error that has no place on the current form.
func (s *signInPages) failed(w http.ResponseWriter, r *http.Request, v signInView, err error) {
	s.h.Logger.Error("admin: sign-in step failed", "step", v.Step, "error", err)
	v.Error = "down"
	s.render(w, r, http.StatusInternalServerError, v)
}

func (s *signInPages) signInView() signInView {
	return signInView{Step: "signin", Back: signInPath}
}

// tooMany answers an attempt the limiter refused for retry seconds. Nothing was
// looked up, so it is the same for an email with an account and one without.
func (s *signInPages) tooMany(w http.ResponseWriter, r *http.Request, v signInView, retry int) {
	w.Header().Set("Retry-After", strconv.Itoa(retry))
	v.Error, v.Wait = "limit", waitMinutes(retry)
	s.render(w, r, http.StatusTooManyRequests, v)
}

// waitMinutes rounds up: whoever waits as long as we say gets in.
func waitMinutes(seconds int) int {
	return max(1, (seconds+59)/60)
}

func (s *signInPages) showSignIn(w http.ResponseWriter, r *http.Request) {
	v := s.signInView()
	sess, ok, err := s.h.sessionFor(r, s.side)
	switch {
	case err != nil:
		s.failed(w, r, v, err)
		return
	case ok && sess.CodeOK:
		http.Redirect(w, r, s.home(), http.StatusSeeOther)
		return
	}
	v.Notice = r.URL.Query().Get("why")
	s.render(w, r, http.StatusOK, v)
}

func (s *signInPages) signIn(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	v := s.signInView()
	v.Email = r.PostForm.Get("email")
	// Counted before the password is checked, as for the shared password.
	done, retry := s.h.loginsFor(s.side).reserveLogin(ratelimit.PrefixKey(ratelimit.ClientIP(r)))
	if done == nil {
		s.tooMany(w, r, v, retry)
		return
	}
	res, err := s.h.People.SignIn(r.Context(), v.Email, r.PostForm.Get("password"), s.side)
	// Only a password that was checked and found wrong costs a try.
	switch {
	case err == nil:
		done(attemptRight)
	case errors.Is(err, people.ErrBadSignIn):
		done(attemptWrong)
	default:
		done(attemptUnchecked)
	}
	switch {
	case errors.Is(err, people.ErrBadSignIn):
		s.h.Logger.Warn("admin: sign-in refused", "remote_addr", r.RemoteAddr)
		v.Error = "bad"
		s.render(w, r, http.StatusUnprocessableEntity, v)
	case errors.Is(err, people.ErrBusy):
		v.Error = "busy"
		s.render(w, r, http.StatusServiceUnavailable, v)
	case err != nil:
		s.failed(w, r, v, err)
	default:
		s.keep(w, r, res.Token)
		to := s.home()
		switch {
		case res.NeedCode:
			to = "/admin/signin/code"
		case res.SetUpCode:
			to = "/admin/signin/setup"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

// waiting is the session on a code page. Anyone else is sent on their way and
// ok is false.
func (s *signInPages) waiting(w http.ResponseWriter, r *http.Request, path string) (token string, ok bool) {
	sess, signedIn, err := s.h.sessionFor(r, s.side)
	switch {
	case err != nil:
		s.failed(w, r, signInView{Step: "code"}, err)
	case !signedIn:
		s.toSignIn(w, r, "")
	case sess.CodeOK:
		http.Redirect(w, r, s.home(), http.StatusSeeOther)
	case codeStepPath(sess.Person) != path:
		http.Redirect(w, r, codeStepPath(sess.Person), http.StatusSeeOther)
	default:
		c, _ := r.Cookie(sessionCookieName) // there: the session was read from it
		return c.Value, true
	}
	return "", false
}

// codeFailed answers what went wrong on a code page.
func (s *signInPages) codeFailed(w http.ResponseWriter, r *http.Request, v signInView, err error) {
	switch {
	case errors.Is(err, people.ErrNotFound):
		s.toSignIn(w, r, "")
	case errors.Is(err, people.ErrTooManyCodes):
		s.toSignIn(w, r, "codes")
	case errors.Is(err, people.ErrHourlyCodes):
		s.toSignIn(w, r, "hour")
	case errors.Is(err, people.ErrCodeAlreadySet):
		http.Redirect(w, r, "/admin/signin/code", http.StatusSeeOther)
	case errors.Is(err, people.ErrBadCode):
		v.Error = "code"
		s.render(w, r, http.StatusUnprocessableEntity, v)
	default:
		s.failed(w, r, v, err)
	}
}

func codeView(backup bool) signInView {
	return signInView{Step: "code", Backup: backup, Back: "/admin/signin/code"}
}

func (s *signInPages) showCode(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.waiting(w, r, "/admin/signin/code"); ok {
		s.render(w, r, http.StatusOK, codeView(r.URL.Query().Get("backup") == "1"))
	}
}

func (s *signInPages) code(w http.ResponseWriter, r *http.Request) {
	token, ok := s.waiting(w, r, "/admin/signin/code")
	if !ok || !s.form(w, r) {
		return
	}
	next, err := s.h.People.Code(r.Context(), token, r.PostForm.Get("code"))
	if err != nil {
		s.codeFailed(w, r, codeView(r.PostForm.Get("backup") == "1"), err)
		return
	}
	s.keep(w, r, next)
	http.Redirect(w, r, s.home(), http.StatusSeeOther)
}

// setupView shows the session's key, the same one each time.
func (s *signInPages) setupView(ctx context.Context, token string) (signInView, error) {
	v := signInView{Step: "setup", Back: "/admin/signin/setup"}
	text, link, err := s.h.People.StartCodeSetup(ctx, token)
	if err != nil {
		return v, err
	}
	for ; len(text) > 4; text = text[4:] {
		v.Key = append(v.Key, text[:4])
	}
	v.Key = append(v.Key, text)
	// html/template blocks the otpauth scheme. This address is safe to allow:
	// people.TOTPURL built it, with the email escaped.
	v.AppLink = template.URL(link)
	if v.QR, err = qrSVG(link); err != nil {
		// The key and the button still work. The error stays out of the log:
		// it is about the link, which holds the secret.
		s.h.Logger.Error("admin: QR code not drawn")
	}
	return v, nil
}

func (s *signInPages) showSetup(w http.ResponseWriter, r *http.Request) {
	token, ok := s.waiting(w, r, "/admin/signin/setup")
	if !ok {
		return
	}
	v, err := s.setupView(r.Context(), token)
	if err != nil {
		s.codeFailed(w, r, v, err)
		return
	}
	s.render(w, r, http.StatusOK, v)
}

func (s *signInPages) setup(w http.ResponseWriter, r *http.Request) {
	token, ok := s.waiting(w, r, "/admin/signin/setup")
	if !ok || !s.form(w, r) {
		return
	}
	next, backup, err := s.h.People.FinishCodeSetup(r.Context(), token, r.PostForm.Get("code"))
	if errors.Is(err, people.ErrBadCode) {
		v, viewErr := s.setupView(r.Context(), token)
		if viewErr != nil {
			err = viewErr
		}
		s.codeFailed(w, r, v, err)
		return
	}
	if err != nil {
		s.codeFailed(w, r, signInView{Step: "setup"}, err)
		return
	}
	s.keep(w, r, next)
	// No language switch: leaving this page loses the codes.
	s.render(w, r, http.StatusOK, signInView{Step: "codes", Codes: backup, Home: s.home()})
}

// link reads a welcome link without using it: mail scanners open links too. A
// link for the other side reads as gone.
func (s *signInPages) link(w http.ResponseWriter, r *http.Request, token string) (signInView, bool) {
	v := signInView{Step: "welcome", Token: token, Back: "/admin/welcome"}
	p, kind, err := s.h.People.Store.Link(r.Context(), people.HashToken(token))
	switch {
	case errors.Is(err, people.ErrNotFound) || errors.Is(err, people.ErrLinkUsed):
		s.gone(w, r, token)
	case err != nil:
		s.failed(w, r, signInView{Step: "gone"}, err)
	case !s.side.Admits(p.Role):
		s.gone(w, r, token)
	default:
		v.Email, v.Name = p.Email, p.Name
		if kind == people.LinkInvite {
			v.Invite = s.invitation(r.Context(), p)
		}
		return v, true
	}
	return v, false
}

// invitation says what the person was invited to. A business we have no name
// for is left out: our number for it means nothing to them.
func (s *signInPages) invitation(ctx context.Context, p people.Person) *inviteView {
	v := &inviteView{Team: p.Role == people.RoleTeam, Owner: p.Role == people.RoleOwner}
	if v.Team || s.h.Places == nil {
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	known, err := s.h.Places.Accounts(ctx)
	if err != nil {
		s.h.Logger.Warn("list accounts failed", "error", err)
		return v
	}
	var names []string
	for _, pl := range onlyPlaces(known, p.Accounts) {
		if pl.Name != "" {
			names = append(names, pl.Name)
		}
	}
	v.Business = strings.Join(names, ", ")
	return v
}

// gone answers every link that does not work the same way. The token is the one
// the visitor came with, for the language switch to return with.
func (s *signInPages) gone(w http.ResponseWriter, r *http.Request, token string) {
	s.render(w, r, http.StatusGone, signInView{Step: "gone", Token: token, Back: "/admin/welcome"})
}

func (s *signInPages) showWelcome(w http.ResponseWriter, r *http.Request) {
	if v, ok := s.link(w, r, r.URL.Query().Get("t")); ok {
		s.render(w, r, http.StatusOK, v)
	}
}

func (s *signInPages) welcome(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	token := r.PostForm.Get("t")
	v, ok := s.link(w, r, token)
	if !ok {
		return
	}
	v.Name = r.PostForm.Get("name")
	err := s.h.People.SetPassword(r.Context(), token, v.Name, r.PostForm.Get("password"))
	switch {
	case errors.Is(err, people.ErrName):
		v.Error = "name"
		s.render(w, r, http.StatusUnprocessableEntity, v)
	case errors.Is(err, people.ErrNameReserved):
		v.Error = "reserved"
		s.render(w, r, http.StatusUnprocessableEntity, v)
	case errors.Is(err, people.ErrPasswordLength):
		v.Error = "password"
		s.render(w, r, http.StatusUnprocessableEntity, v)
	case errors.Is(err, people.ErrBusy):
		v.Error = "busy"
		s.render(w, r, http.StatusServiceUnavailable, v)
	case errors.Is(err, people.ErrNotFound) || errors.Is(err, people.ErrLinkUsed):
		s.gone(w, r, token)
	case err != nil:
		s.failed(w, r, v, err)
	default:
		s.toSignIn(w, r, "password") // the reset ended every session
	}
}

// forgotView says so when there is no mail: no link could arrive, whoever asks.
func (s *signInPages) forgotView() signInView {
	v := signInView{Step: "forgot", Back: "/admin/forgot"}
	if s.h.People.Mail == nil {
		v.Notice = "nomail"
	}
	return v
}

func (s *signInPages) showForgot(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, http.StatusOK, s.forgotView())
}

// forgot answers the same page whether or not the email has an account. It does
// not repeat the email, so the two answers are the same to the byte.
func (s *signInPages) forgot(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	v := s.forgotView()
	if retry, ok := s.h.loginsFor(s.side).reserveForgot(ratelimit.PrefixKey(ratelimit.ClientIP(r))); !ok {
		s.tooMany(w, r, v, retry)
		return
	}
	s.h.People.Forgot(r.Context(), r.PostForm.Get("email"), s.side)
	if s.h.People.Mail != nil {
		v.Step = "sent"
	}
	s.render(w, r, http.StatusOK, v)
}

func (s *signInPages) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		// The cookie stays while the session may live on, to try again with.
		err := s.h.People.Store.EndSession(r.Context(), people.HashToken(c.Value))
		if err != nil && !errors.Is(err, people.ErrNotFound) {
			s.failed(w, r, signInView{Step: "signout"}, err)
			return
		}
	}
	s.toSignIn(w, r, "")
}

// setLang is the language switch of these pages; the menu's needs a sign-in.
func (s *signInPages) setLang(w http.ResponseWriter, r *http.Request) {
	if !s.form(w, r) {
		return
	}
	saveLang(w, r)
	to := backPath(r.PostForm.Get("back"))
	// The welcome page is nothing without its link.
	if t := r.PostForm.Get("t"); to == "/admin/welcome" && t != "" {
		to += "?t=" + url.QueryEscape(t)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
