// The sign-in flows: password, one-time code, invitation and reset. The Store
// keeps the rules that must hold once; this file decides what each answer says,
// so that a refusal does not tell who has an account.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"context"
	"errors"
	"log/slog"
	"net/mail"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/ratelimit"
)

// Mailer sends one plain-text email. Its errors are logged, so they must not
// carry the recipient, the subject or the body.
type Mailer interface {
	Send(ctx context.Context, to, subject, body string) error
}

// Side is the address a person is signing in at.
type Side string

const (
	SideTeam   Side = "team"   // /admin, for the Pronto team
	SideClient Side = "client" // the client address
)

// Admits reports whether the role belongs on this side.
func (s Side) Admits(role Role) bool {
	switch s {
	case SideTeam:
		return role == RoleTeam
	case SideClient:
		return role == RoleOwner || role == RoleStaff
	}
	return false
}

const (
	inviteTTL = 7 * 24 * time.Hour
	resetTTL  = time.Hour

	maxEmail = 320 // the database's limit (schema v30)

	// hashWait is how long a request waits for its turn to hash a password.
	hashWait = 3 * time.Second
	// mailTimeout bounds sending, and the whole of Forgot.
	mailTimeout = 30 * time.Second

	sessionCodeTries = 5 // wrong codes before a session ends
	// Both count in fixed hours, not a rolling one.
	hourlyWrongCodes  = 20 // wrong codes per person, across sessions
	hourlyResetEmails = 3  // reset emails per person
)

var (
	ErrBadSignIn    = errors.New("wrong email or password")
	ErrBadCode      = errors.New("wrong code")
	ErrTooManyCodes = errors.New("too many wrong codes, sign in again")
	// ErrHourlyCodes is the person's limit: signing in again does not help.
	ErrHourlyCodes = errors.New("too many wrong codes, try again in an hour")
)

// Service runs the flows. Use it by pointer: it keeps the hourly counts.
type Service struct {
	Store   Store
	Sealer  *Sealer
	Mail    Mailer // nil: links are shown to the inviter instead of sent
	AppURL  string // client address, no trailing slash
	TeamURL string // the /admin address, no trailing slash
	Logger  *slog.Logger
	Now     func() time.Time

	// Tests replace these: a real hash takes too long to run many of them.
	hashPassword  func(ctx context.Context, pw string) (string, error)
	checkPassword func(ctx context.Context, hash, pw string) (bool, error)

	once       sync.Once
	hourly     ratelimit.Limiter
	background sync.WaitGroup // Forgot's work

	mu sync.Mutex
	// pending holds the code secret offered to each session that is setting
	// one up, so the page shows the same one after a typing mistake. It is
	// never read from the database: another session must not learn it.
	pending map[[32]byte]pendingSecret
}

type pendingSecret struct {
	secret []byte
	at     time.Time
}

// SignInResult is a new session, and the step it still has to take.
type SignInResult struct {
	Token     string
	NeedCode  bool // enter a code from the app
	SetUpCode bool // set the app up first
}

// InviteResult says how the invitation reaches the person.
type InviteResult struct {
	UserID int64  // whose invitation it is, for the change history
	Link   string // to hand over, when no email was sent
	Sent   bool
	Added  bool // the person signs in already; they only gained the business
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Service) limits() *ratelimit.Limiter {
	s.once.Do(func() { s.hourly.Period = time.Hour })
	return &s.hourly
}

// SignIn checks the password and opens a session. Every refusal is
// ErrBadSignIn after one password check, so neither the answer nor its delay
// shows which emails have an account.
func (s *Service) SignIn(ctx context.Context, email, password string, side Side) (SignInResult, error) {
	p, stored, err := s.Store.ByEmail(ctx, email)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return SignInResult{}, err
	}
	ok, err := s.check(ctx, stored, password)
	if err != nil {
		return SignInResult{}, err
	}
	if !ok || !p.Active || !side.Admits(p.Role) {
		return SignInResult{}, ErrBadSignIn
	}

	var result SignInResult
	codeOK, age := true, ClientMaxAge
	if p.Role == RoleTeam {
		codeOK, age = false, CodeStepLimit
		result.NeedCode, result.SetUpCode = p.HasCode, !p.HasCode
	}
	token, hash := NewToken()
	err = s.Store.NewSession(ctx, p.ID, stored, hash, codeOK, age)
	if errors.Is(err, ErrNotFound) { // reset or disabled since the check
		return SignInResult{}, ErrBadSignIn
	}
	if err != nil {
		return SignInResult{}, err
	}
	result.Token = token
	return result, nil
}

func (s *Service) check(ctx context.Context, hash, pw string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, hashWait)
	defer cancel()
	if s.checkPassword != nil {
		return s.checkPassword(ctx, hash, pw)
	}
	return CheckPassword(ctx, hash, pw)
}

func (s *Service) hash(ctx context.Context, pw string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, hashWait)
	defer cancel()
	if s.hashPassword != nil {
		return s.hashPassword(ctx, pw)
	}
	return HashPassword(ctx, pw)
}

// Code takes the second step with a code from the app or a backup code, and
// gives the session a new token.
func (s *Service) Code(ctx context.Context, token, code string) (newToken string, err error) {
	old := HashToken(token)
	sess, err := s.Store.Session(ctx, old, s.now())
	if err != nil {
		return "", err
	}
	// Without a confirmed code there is nothing to check against.
	if sess.CodeOK || !sess.Person.HasCode {
		return "", ErrNotFound
	}
	id := sess.Person.ID
	code = stripSpaces(code)
	err = s.tryCode(ctx, old, id, func() (bool, error) {
		if isAppCode(code) {
			return s.acceptAppCode(ctx, id, code)
		}
		return s.Store.UseBackupCode(ctx, id, HashBackupCode(code))
	})
	if err != nil {
		return "", err
	}
	return s.upgrade(ctx, old)
}

// tryCode counts a try against the session and the person, then runs check.
// Only a wrong code costs the person anything.
func (s *Service) tryCode(ctx context.Context, session [32]byte, id int64, check func() (bool, error)) error {
	// Reserved first, so requests arriving together cannot all get in under
	// the limit.
	undo, err := s.limits().Reserve("code:"+strconv.FormatInt(id, 10), hourlyWrongCodes)
	if err != nil {
		s.log().Warn("sign-in code refused: too many this hour", "user_id", id)
		return ErrHourlyCodes
	}
	wrong := false
	defer func() {
		if !wrong {
			undo()
		}
	}()

	tries, err := s.Store.CountCodeTry(ctx, session)
	if err != nil {
		return err
	}
	if tries > sessionCodeTries {
		return s.endTries(ctx, session, id)
	}
	ok, err := check()
	if err != nil || ok {
		return err
	}
	wrong = true
	if tries == sessionCodeTries {
		return s.endTries(ctx, session, id)
	}
	s.log().Info("wrong sign-in code", "user_id", id)
	return ErrBadCode
}

// endTries signs out a session that has used up its tries.
func (s *Service) endTries(ctx context.Context, session [32]byte, id int64) error {
	if err := s.Store.EndSession(ctx, session); err != nil {
		return err
	}
	s.log().Warn("sign-in ended after wrong codes", "user_id", id)
	return ErrTooManyCodes
}

func (s *Service) acceptAppCode(ctx context.Context, id int64, code string) (bool, error) {
	sealed, last, err := s.Store.TOTP(ctx, id)
	if err != nil {
		return false, err
	}
	secret, err := s.Sealer.Open(sealed, id)
	if err != nil {
		return false, err
	}
	step, ok := CheckTOTP(secret, code, s.now(), last)
	if !ok {
		return false, nil
	}
	return s.Store.AcceptTOTPStep(ctx, id, step)
}

// upgrade marks the code step passed under a new token.
func (s *Service) upgrade(ctx context.Context, old [32]byte) (string, error) {
	token, hash := NewToken()
	if err := s.Store.UpgradeSession(ctx, old, hash, s.now()); err != nil {
		return "", err
	}
	return token, nil
}

// stripSpaces drops the spaces apps and people put into a code.
func stripSpaces(code string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code)
}

// isAppCode tells an authenticator code from a backup code by its shape.
func isAppCode(code string) bool {
	return len(code) == 6 && strings.Trim(code, "0123456789") == ""
}

// settingUp is a session that waits for its code and has none set up yet. A
// person with a code gets ErrCodeAlreadySet: a stolen password alone must not
// be able to set up another app.
func (s *Service) settingUp(ctx context.Context, hash [32]byte) (Person, error) {
	sess, err := s.Store.Session(ctx, hash, s.now())
	switch {
	case err != nil:
		return Person{}, err
	case sess.Person.HasCode:
		return Person{}, ErrCodeAlreadySet
	case sess.CodeOK:
		return Person{}, ErrNotFound
	}
	return sess.Person, nil
}

// StartCodeSetup gives the secret to type into an app, and the address behind
// its QR code. One session is always given the same one.
func (s *Service) StartCodeSetup(ctx context.Context, token string) (text, url string, err error) {
	hash := HashToken(token)
	p, err := s.settingUp(ctx, hash)
	if err != nil {
		return "", "", err
	}
	secret := s.pendingFor(hash)
	// Stored on every call: another session may have stored its own since.
	if err := s.Store.SaveTOTP(ctx, p.ID, s.Sealer.Seal(secret, p.ID)); err != nil {
		return "", "", err
	}
	return TOTPText(secret), TOTPURL(secret, p.Email), nil
}

// pendingFor returns the session's offered secret, making one if needed, and
// forgets those of sessions that can no longer be waiting.
func (s *Service) pendingFor(session [32]byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = map[[32]byte]pendingSecret{}
	}
	now := s.now()
	for k, p := range s.pending {
		if now.Sub(p.at) > CodeStepLimit {
			delete(s.pending, k)
		}
	}
	p, ok := s.pending[session]
	if !ok {
		p = pendingSecret{secret: NewTOTPSecret(), at: now}
		s.pending[session] = p
	}
	return p.secret
}

// FinishCodeSetup confirms the app with its first code, then gives the backup
// codes to show once and a new session token.
func (s *Service) FinishCodeSetup(ctx context.Context, token, code string) (newToken string, backup []string, err error) {
	old := HashToken(token)
	p, err := s.settingUp(ctx, old)
	if err != nil {
		return "", nil, err
	}
	err = s.tryCode(ctx, old, p.ID, func() (bool, error) { return s.confirmApp(ctx, p.ID, stripSpaces(code)) })
	if err != nil {
		return "", nil, err
	}
	s.mu.Lock()
	delete(s.pending, old)
	s.mu.Unlock()

	// Only now: codes saved before the app is confirmed could be someone
	// else's.
	backup, hashes := NewBackupCodes()
	if err := s.Store.SaveBackupCodes(ctx, p.ID, hashes); err != nil {
		// The app is confirmed by now, so this person has no backup codes.
		s.log().Error("backup codes not saved", "user_id", p.ID)
		return "", nil, err
	}
	newToken, err = s.upgrade(ctx, old)
	if err != nil {
		return "", nil, err
	}
	s.log().Info("one-time code set up", "user_id", p.ID)
	return newToken, backup, nil
}

// confirmApp checks the code against the stored secret and confirms exactly
// that one, so a secret swapped in between is not confirmed.
func (s *Service) confirmApp(ctx context.Context, id int64, code string) (bool, error) {
	sealed, _, err := s.Store.TOTP(ctx, id)
	if errors.Is(err, ErrNotFound) { // setup was never started
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := s.Sealer.Open(sealed, id)
	if err != nil {
		return false, err
	}
	step, ok := CheckTOTP(secret, code, s.now(), 0)
	if !ok {
		return false, nil
	}
	return s.Store.ConfirmTOTP(ctx, id, sealed, step)
}

// validEmail gives the stored spelling of one bare address that the database
// takes: no display name, no list, no line break.
func validEmail(email string) (string, bool) {
	email, ok := cleanEmail(email)
	a, err := mail.ParseAddress(email)
	return email, ok && err == nil && a.Address == email && utf8.RuneCountInString(email) <= maxEmail
}

// Invite adds a person, or a business to one, and gets them a link to set
// their password. It is ErrInvalid for anything but one email address. When
// the person was stored but their link was not, the error comes with a result
// that names them.
func (s *Service) Invite(ctx context.Context, email string, role Role, account int64, by string) (InviteResult, error) {
	email, ok := validEmail(email)
	if !ok {
		return InviteResult{}, ErrInvalid
	}
	p, err := s.Store.Invite(ctx, email, role, account, by)
	if err != nil {
		return InviteResult{}, err
	}
	if p.Active {
		return InviteResult{UserID: p.ID, Added: true}, nil
	}
	token, hash := NewToken()
	if err := s.Store.NewLink(ctx, p.ID, LinkInvite, hash, by, inviteTTL); err != nil {
		return InviteResult{UserID: p.ID}, err
	}
	return s.deliver(ctx, p, token, "account_id", account), nil
}

// Resend gets a person who has not set a password yet a new invitation link.
// Unlike Invite it changes nothing else, so it cannot bring back someone who
// was just disabled. account is the business it was asked from, for the log.
func (s *Service) Resend(ctx context.Context, id, account int64, by string) (InviteResult, error) {
	token, hash := NewToken()
	p, err := s.Store.NewInviteLink(ctx, id, hash, by, inviteTTL)
	if err != nil {
		return InviteResult{}, err
	}
	return s.deliver(ctx, p, token, "account_id", account), nil
}

// deliver emails the invitation, or returns the link to hand over when there is
// no mailer or it fails. logged adds to the line about a failed email.
func (s *Service) deliver(ctx context.Context, p Person, token string, logged ...any) InviteResult {
	link := s.welcomeURL(p.Role, token)
	if s.Mail == nil {
		return InviteResult{UserID: p.ID, Link: link}
	}
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()
	subject, body := inviteEmail(link)
	if err := s.Mail.Send(ctx, p.Email, subject, body); err != nil {
		s.log().Error("invitation email not sent", append([]any{"user_id", p.ID, "err", err}, logged...)...)
		return InviteResult{UserID: p.ID, Link: link}
	}
	return InviteResult{UserID: p.ID, Sent: true}
}

func (s *Service) welcomeURL(role Role, token string) string {
	base := s.AppURL
	if role == RoleTeam {
		base = s.TeamURL
	}
	return base + "/admin/welcome?t=" + token
}

// Forgot emails a reset link if the email has an active person on this side.
// It returns at once and says nothing, so neither the answer nor its delay
// shows whether there is one.
func (s *Service) Forgot(ctx context.Context, email string, side Side) {
	// The request ends before the work does.
	ctx = context.WithoutCancel(ctx)
	s.background.Go(func() {
		ctx, cancel := context.WithTimeout(ctx, mailTimeout)
		defer cancel()
		s.sendReset(ctx, email, side)
	})
}

// Close waits for the mail Forgot is still sending, until ctx ends.
func (s *Service) Close(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.background.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) sendReset(ctx context.Context, email string, side Side) {
	p, _, err := s.Store.ByEmail(ctx, email)
	switch {
	case errors.Is(err, ErrNotFound):
		return
	case err != nil:
		s.log().Error("password reset: person not read", "err", err)
		return
	case !p.Active || !side.Admits(p.Role):
		return
	case s.Mail == nil:
		s.log().Warn("password reset asked but no mail is set up", "user_id", p.ID)
		return
	}
	// Before NewLink, so a refused request leaves the last link working.
	if !s.limits().Allow("mail:"+strconv.FormatInt(p.ID, 10), hourlyResetEmails) {
		return
	}
	token, hash := NewToken()
	if err := s.Store.NewLink(ctx, p.ID, LinkReset, hash, p.Email, resetTTL); err != nil {
		s.log().Error("password reset: link not stored", "user_id", p.ID, "err", err)
		return
	}
	subject, body := resetEmail(s.welcomeURL(p.Role, token))
	if err := s.Mail.Send(ctx, p.Email, subject, body); err != nil {
		s.log().Error("password reset email not sent", "user_id", p.ID, "err", err)
	}
}

// SetPassword spends an invitation or reset link on a name and a new password.
// The link is read first, so a made-up token costs no hashing.
func (s *Service) SetPassword(ctx context.Context, linkToken, name, password string) error {
	link := HashToken(linkToken)
	p, _, err := s.Store.Link(ctx, link)
	if err != nil {
		return err
	}
	name, err = cleanName(name, p.Role)
	if err != nil {
		return err
	}
	hashed, err := s.hash(ctx, password)
	if err != nil {
		return err
	}
	_, err = s.Store.UseLink(ctx, link, name, hashed)
	return err
}

// SetName stores what a signed-in person wants to be called. Customers may see
// it, so someone whose Name is still empty is asked before their first reply.
func (s *Service) SetName(ctx context.Context, p Person, name string) error {
	name, err := cleanName(name, p.Role)
	if err != nil {
		return err
	}
	return s.Store.SetName(ctx, p.ID, name)
}
