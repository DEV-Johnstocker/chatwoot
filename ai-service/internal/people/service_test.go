package people

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// memStore is a Store in memory with the rules the flows lean on. Methods the
// flows do not use stay nil and panic.
type memStore struct {
	Store

	mu        sync.Mutex
	people    map[int64]*memPerson
	sessions  map[[32]byte]*memSession
	links     map[[32]byte]*memLink
	totpReads int
	ended     int   // calls to EndSession
	noBackup  error // SaveBackupCodes fails with it
}

type memPerson struct {
	Person
	disabled bool
	password string
	sealed   []byte
	step     int64
	backup   map[[32]byte]bool // true once used
}

type memSession struct {
	user   int64
	codeOK bool
	tries  int
	maxAge time.Duration
}

type memLink struct {
	user int64
	kind string
	ttl  time.Duration
	used bool
}

func newMemStore() *memStore {
	return &memStore{people: map[int64]*memPerson{}, sessions: map[[32]byte]*memSession{}, links: map[[32]byte]*memLink{}}
}

// add puts in a person. A password makes them active.
func (m *memStore) add(email string, role Role, password string) *memPerson {
	p := &memPerson{Person: Person{ID: int64(len(m.people) + 1), Email: email, Role: role}, backup: map[[32]byte]bool{}}
	if password != "" {
		p.password, p.Active = "h:"+password, true
	}
	m.people[p.ID] = p
	return p
}

func (m *memStore) byEmail(email string) *memPerson {
	for _, p := range m.people {
		if p.Email == strings.ToLower(strings.TrimSpace(email)) {
			return p
		}
	}
	return nil
}

func (m *memStore) Invite(_ context.Context, email string, role Role, account int64, _ string) (Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.byEmail(email)
	if p == nil {
		p = m.add(strings.ToLower(strings.TrimSpace(email)), role, "")
	}
	if p.Role != role {
		return Person{}, ErrRoleConflict
	}
	p.Accounts = append(p.Accounts, account)
	return p.Person, nil
}

func (m *memStore) ByEmail(_ context.Context, email string) (Person, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.byEmail(email)
	switch {
	case p == nil:
		return Person{}, "", ErrNotFound
	case p.disabled:
		off := p.Person
		off.Active = false
		return off, "", nil
	}
	return p.Person, p.password, nil
}

func (m *memStore) NewSession(_ context.Context, id int64, password string, hash [32]byte, codeOK bool, maxAge time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.people[id]; p == nil || p.disabled || p.password == "" || p.password != password {
		return ErrNotFound
	}
	m.sessions[hash] = &memSession{user: id, codeOK: codeOK, maxAge: maxAge}
	return nil
}

func (m *memStore) Session(_ context.Context, hash [32]byte, _ time.Time) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[hash]
	if s == nil {
		return Session{}, ErrNotFound
	}
	return Session{Person: m.people[s.user].Person, CodeOK: s.codeOK}, nil
}

func (m *memStore) UpgradeSession(_ context.Context, old, fresh [32]byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[old]
	if s == nil || s.codeOK {
		return ErrNotFound
	}
	delete(m.sessions, old)
	s.codeOK = true
	m.sessions[fresh] = s
	return nil
}

func (m *memStore) EndSession(_ context.Context, hash [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ended++
	delete(m.sessions, hash)
	return nil
}

func (m *memStore) CountCodeTry(_ context.Context, hash [32]byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[hash]
	if s == nil {
		return 0, ErrNotFound
	}
	s.tries++
	return s.tries, nil
}

func (m *memStore) NewLink(_ context.Context, id int64, kind string, hash [32]byte, _ string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if l.user == id && l.kind == kind {
			l.used = true
		}
	}
	m.links[hash] = &memLink{user: id, kind: kind, ttl: ttl}
	return nil
}

func (m *memStore) readLink(hash [32]byte) (*memLink, error) {
	l := m.links[hash]
	switch {
	case l == nil:
		return nil, ErrNotFound
	case l.used:
		return nil, ErrLinkUsed
	}
	return l, nil
}

func (m *memStore) Link(_ context.Context, hash [32]byte) (Person, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.readLink(hash)
	if err != nil {
		return Person{}, "", err
	}
	return m.people[l.user].Person, l.kind, nil
}

func (m *memStore) UseLink(_ context.Context, hash [32]byte, password string) (Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.readLink(hash)
	if err != nil {
		return Person{}, err
	}
	l.used = true
	p := m.people[l.user]
	p.password, p.Active = password, true
	return p.Person, nil
}

func (m *memStore) SaveTOTP(_ context.Context, id int64, sealed []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.people[id]
	if p.HasCode {
		return ErrCodeAlreadySet
	}
	p.sealed, p.step = slices.Clone(sealed), 0
	return nil
}

func (m *memStore) ConfirmTOTP(_ context.Context, id int64, sealed []byte, step int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.people[id]
	if p.HasCode || !bytes.Equal(p.sealed, sealed) {
		return false, nil
	}
	p.HasCode, p.step = true, step
	return true, nil
}

func (m *memStore) TOTP(_ context.Context, id int64) ([]byte, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.totpReads++
	p := m.people[id]
	if p.sealed == nil {
		return nil, 0, ErrNotFound
	}
	return p.sealed, p.step, nil
}

func (m *memStore) AcceptTOTPStep(_ context.Context, id, step int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.people[id]
	if p.step >= step {
		return false, nil
	}
	p.step = step
	return true, nil
}

func (m *memStore) SaveBackupCodes(_ context.Context, id int64, hashes [][32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.noBackup != nil {
		return m.noBackup
	}
	p := m.people[id]
	p.backup = map[[32]byte]bool{}
	for _, h := range hashes {
		p.backup[h] = false
	}
	return nil
}

func (m *memStore) UseBackupCode(_ context.Context, id int64, hash [32]byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	used, ok := m.people[id].backup[hash]
	if !ok || used {
		return false, nil
	}
	m.people[id].backup[hash] = true
	return true, nil
}

type sentMail struct{ to, subject, body string }

type memMailer struct {
	mu    sync.Mutex
	sent  []sentMail
	fail  error
	block chan struct{} // when set, Send waits for it
	limit time.Duration // how far off the last context's deadline was
	dead  bool          // the last context had already ended
}

func (m *memMailer) Send(ctx context.Context, to, subject, body string) error {
	if m.block != nil {
		<-m.block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		m.limit = time.Until(deadline)
	}
	m.dead = ctx.Err() != nil
	if m.fail != nil {
		return m.fail
	}
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}

// flows is a Service over fakes, with a clock the test moves and a password
// hash that costs nothing.
type flows struct {
	*Service
	db     *memStore
	mail   *memMailer
	log    *bytes.Buffer
	clock  time.Time
	checks int
	hashes int
}

const (
	appURL    = "https://app.example.com"
	teamURL   = "https://team.example.com"
	goodPW    = "correct horse battery"
	wrongCode = "000000x" // no code and no backup code looks like this
)

func newFlows(t *testing.T) *flows {
	t.Helper()
	sealer, err := NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	f := &flows{db: newMemStore(), mail: &memMailer{}, log: &bytes.Buffer{}, clock: time.Unix(1_800_000_000, 0)}
	f.Service = &Service{
		Store: f.db, Sealer: sealer, Mail: f.mail, AppURL: appURL, TeamURL: teamURL,
		Logger: slog.New(slog.NewJSONHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:    func() time.Time { return f.clock },
		hashPassword: func(_ context.Context, pw string) (string, error) {
			f.hashes++
			if len(pw) < MinPasswordRunes {
				return "", ErrPasswordLength
			}
			return "h:" + pw, nil
		},
		checkPassword: func(_ context.Context, hash, pw string) (bool, error) {
			f.checks++
			return hash == "h:"+pw, nil
		},
	}
	return f
}

// enrolled adds an active team person with a confirmed code and returns the
// secret of their app.
func (f *flows) enrolled(email string) (*memPerson, []byte) {
	p := f.db.add(email, RoleTeam, goodPW)
	secret := NewTOTPSecret()
	p.sealed, p.HasCode = f.Sealer.Seal(secret, p.ID), true
	return p, secret
}

// appCode is what the person's app shows now.
func (f *flows) appCode(secret []byte) string {
	return totpCode(secret, f.clock.Unix()/totpStepSeconds)
}

func (f *flows) signedIn(t *testing.T, email string, side Side) SignInResult {
	t.Helper()
	got, err := f.SignIn(context.Background(), email, goodPW, side)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// linkToken takes the token out of a welcome link.
func linkToken(t *testing.T, link, base string) string {
	t.Helper()
	token, ok := strings.CutPrefix(link, base+"/admin/welcome?t=")
	if !ok || token == "" {
		t.Fatalf("link %q does not start with %s/admin/welcome?t=", link, base)
	}
	return token
}

// mailedLink is the link of the last email.
func (f *flows) mailedLink(t *testing.T) string {
	t.Helper()
	if len(f.mail.sent) == 0 {
		t.Fatal("no email sent")
	}
	for _, word := range strings.Fields(f.mail.sent[len(f.mail.sent)-1].body) {
		if strings.HasPrefix(word, "https://") {
			return word
		}
	}
	t.Fatal("no link in the email")
	return ""
}

func TestSignIn_SameAnswerForEveryFailure(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("team@example.com", RoleTeam, goodPW)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.db.add("staff@example.com", RoleStaff, goodPW)
	f.db.add("gone@example.com", RoleOwner, goodPW).disabled = true
	f.db.add("invited@example.com", RoleOwner, "")
	for _, c := range []struct {
		name, email, password string
		side                  Side
	}{
		{"unknown email", "nobody@example.com", goodPW, SideClient},
		{"wrong password", "owner@example.com", "wrong horse battery", SideClient},
		{"disabled person", "gone@example.com", goodPW, SideClient},
		{"invited, no password", "invited@example.com", "", SideClient},
		{"owner on the team side", "owner@example.com", goodPW, SideTeam},
		{"staff on the team side", "staff@example.com", goodPW, SideTeam},
		{"team on the client side", "team@example.com", goodPW, SideClient},
		{"no side", "team@example.com", goodPW, Side("")},
	} {
		f.checks = 0

		// Act
		got, err := f.SignIn(context.Background(), c.email, c.password, c.side)

		// Assert
		if !errors.Is(err, ErrBadSignIn) || got != (SignInResult{}) {
			t.Errorf("%s: %+v, %v", c.name, got, err)
		}
		if f.checks != 1 || len(f.db.sessions) != 0 {
			t.Errorf("%s: %d password checks, %d sessions", c.name, f.checks, len(f.db.sessions))
		}
	}
}

func TestSignIn_ClientGetsAFullSession(t *testing.T) {
	for _, role := range []Role{RoleOwner, RoleStaff} {
		// Arrange
		f := newFlows(t)
		f.db.add("owner@example.com", role, goodPW)

		// Act
		got := f.signedIn(t, "Owner@example.com", SideClient)

		// Assert
		s := f.db.sessions[HashToken(got.Token)]
		if got.NeedCode || got.SetUpCode || s == nil || !s.codeOK || s.maxAge != ClientMaxAge {
			t.Fatalf("%s: %+v %+v", role, got, s)
		}
	}
}

func TestSignIn_PasswordChangedMeanwhile(t *testing.T) {
	// Arrange: a reset lands between the check and the new session.
	f := newFlows(t)
	p := f.db.add("owner@example.com", RoleOwner, goodPW)
	f.checkPassword = func(context.Context, string, string) (bool, error) {
		p.password = "h:another"
		return true, nil
	}

	// Act
	got, err := f.SignIn(context.Background(), p.Email, goodPW, SideClient)

	// Assert
	if !errors.Is(err, ErrBadSignIn) || got.Token != "" || len(f.db.sessions) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestPasswordWaits_AreBounded(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.db.links[HashToken("t")] = &memLink{user: 1, kind: LinkReset}
	var waits []time.Duration
	busy := func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("waits for ever")
		}
		waits = append(waits, time.Until(deadline))
		return ErrBusy
	}
	f.checkPassword = func(ctx context.Context, _, _ string) (bool, error) { return false, busy(ctx) }
	f.hashPassword = func(ctx context.Context, _ string) (string, error) { return "", busy(ctx) }

	// Act
	_, errSignIn := f.SignIn(context.Background(), "owner@example.com", goodPW, SideClient)
	errSet := f.SetPassword(context.Background(), "t", goodPW)

	// Assert
	if !errors.Is(errSignIn, ErrBusy) || !errors.Is(errSet, ErrBusy) || f.db.links[HashToken("t")].used {
		t.Fatalf("sign in=%v set=%v", errSignIn, errSet)
	}
	for _, wait := range waits {
		if wait > 3*time.Second || wait < 2*time.Second {
			t.Errorf("wait %v, want 3s", wait)
		}
	}
}

func TestSignIn_TeamNeedsCode(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	_, secret := f.enrolled("team@example.com")
	f.db.add("new@example.com", RoleTeam, goodPW)

	// Act
	first := f.signedIn(t, "team@example.com", SideTeam)
	fresh := f.signedIn(t, "new@example.com", SideTeam)
	before := *f.db.sessions[HashToken(first.Token)]
	token, err := f.Code(ctx, first.Token, f.appCode(secret))

	// Assert
	if !first.NeedCode || first.SetUpCode || !fresh.SetUpCode || fresh.NeedCode || before.codeOK || before.maxAge != CodeStepLimit {
		t.Fatalf("first=%+v new=%+v session=%+v", first, fresh, before)
	}
	if err != nil || token == "" || token == first.Token || !f.db.sessions[HashToken(token)].codeOK {
		t.Fatalf("code: %q %v", token, err)
	}
	if _, err := f.Code(ctx, first.Token, f.appCode(secret)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("first token after the code: %v", err)
	}
}

func TestCode_FiveTries(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	_, secret := f.enrolled("team@example.com")
	token := f.signedIn(t, "team@example.com", SideTeam).Token

	// Six plain digits that are none of the codes accepted now.
	step := f.clock.Unix() / totpStepSeconds
	valid := []string{totpCode(secret, step-1), totpCode(secret, step), totpCode(secret, step+1)}
	digits := "000000"
	for n := 1; slices.Contains(valid, digits); n++ {
		digits = fmt.Sprintf("%06d", n)
	}

	// Act
	var errs []error
	for _, code := range []string{digits, wrongCode, digits, wrongCode, digits} {
		_, err := f.Code(ctx, token, code)
		errs = append(errs, err)
	}
	after, errRight := f.Code(ctx, token, f.appCode(secret))

	// Assert
	for i, err := range errs[:4] {
		if !errors.Is(err, ErrBadCode) {
			t.Errorf("try %d: %v", i+1, err)
		}
	}
	if !errors.Is(errs[4], ErrTooManyCodes) || f.db.ended != 1 || len(f.db.sessions) != 0 {
		t.Fatalf("fifth=%v ended=%d sessions=%d", errs[4], f.db.ended, len(f.db.sessions))
	}
	if after != "" || !errors.Is(errRight, ErrNotFound) {
		t.Fatalf("right code afterwards: %q %v", after, errRight)
	}
}

func TestCode_Replay(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	_, secret := f.enrolled("team@example.com")
	one := f.signedIn(t, "team@example.com", SideTeam).Token
	two := f.signedIn(t, "team@example.com", SideTeam).Token
	code := f.appCode(secret)

	// Act: typed as apps show it.
	_, err1 := f.Code(ctx, one, " "+code[:3]+" "+code[3:]+" ")
	_, err2 := f.Code(ctx, two, code)

	// Assert
	if err1 != nil || !errors.Is(err2, ErrBadCode) || f.db.sessions[HashToken(two)].codeOK {
		t.Fatalf("first=%v replay=%v", err1, err2)
	}
}

func TestCode_Backup(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p, _ := f.enrolled("team@example.com")
	codes, hashes := NewBackupCodes()
	if err := f.db.SaveBackupCodes(ctx, p.ID, hashes); err != nil {
		t.Fatal(err)
	}
	one := f.signedIn(t, "team@example.com", SideTeam).Token
	two := f.signedIn(t, "team@example.com", SideTeam).Token

	// Act
	token, err1 := f.Code(ctx, one, strings.ToUpper(strings.ReplaceAll(codes[0], "-", " ")))
	_, err2 := f.Code(ctx, two, codes[0])

	// Assert
	if err1 != nil || token == "" || !errors.Is(err2, ErrBadCode) {
		t.Fatalf("first=%v again=%v", err1, err2)
	}
}

// wrong spends n wrong codes over as many sessions as they need.
func (f *flows) wrong(t *testing.T, email string, n int) {
	t.Helper()
	var token string
	for i := range n {
		if i%4 == 0 {
			token = f.signedIn(t, email, SideTeam).Token
		}
		if _, err := f.Code(context.Background(), token, wrongCode); !errors.Is(err, ErrBadCode) {
			t.Fatalf("wrong code %d: %v", i+1, err)
		}
	}
}

func TestCode_TwentyWrongAnHour(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p, secret := f.enrolled("team@example.com")
	codes, hashes := NewBackupCodes()
	if err := f.db.SaveBackupCodes(ctx, p.ID, hashes); err != nil {
		t.Fatal(err)
	}
	_, other := f.enrolled("other@example.com")
	f.wrong(t, p.Email, 19)
	// Right codes cost nothing.
	for range 3 {
		f.clock = f.clock.Add(time.Minute)
		if _, err := f.Code(ctx, f.signedIn(t, p.Email, SideTeam).Token, f.appCode(secret)); err != nil {
			t.Fatal(err)
		}
	}
	f.wrong(t, p.Email, 1)
	f.clock = f.clock.Add(time.Minute)
	token := f.signedIn(t, p.Email, SideTeam).Token
	reads, step := f.db.totpReads, p.step

	// Act
	_, errApp := f.Code(ctx, token, f.appCode(secret))
	_, errBackup := f.Code(ctx, token, codes[0])
	_, errOther := f.Code(ctx, f.signedIn(t, "other@example.com", SideTeam).Token, f.appCode(other))

	// Assert
	if !errors.Is(errApp, ErrTooManyCodes) || !errors.Is(errBackup, ErrTooManyCodes) || errOther != nil {
		t.Fatalf("app=%v backup=%v other person=%v", errApp, errBackup, errOther)
	}
	if f.db.totpReads != reads+1 || p.step != step || p.backup[HashBackupCode(codes[0])] || f.db.sessions[HashToken(token)].codeOK {
		t.Fatal("a code was checked beyond the limit")
	}
}

func TestCode_OnlyWhileWaiting(t *testing.T) {
	// Arrange: a client's session, and a team session with no code yet but a
	// secret that was never confirmed.
	f := newFlows(t)
	ctx := context.Background()
	f.db.add("owner@example.com", RoleOwner, goodPW)
	p := f.db.add("new@example.com", RoleTeam, goodPW)
	secret := NewTOTPSecret()
	p.sealed = f.Sealer.Seal(secret, p.ID)
	client := f.signedIn(t, "owner@example.com", SideClient).Token
	fresh := f.signedIn(t, "new@example.com", SideTeam).Token

	// Act
	_, errClient := f.Code(ctx, client, f.appCode(secret))
	_, errNew := f.Code(ctx, fresh, f.appCode(secret))
	_, errUnknown := f.Code(ctx, "unknown", f.appCode(secret))

	// Assert
	if !errors.Is(errClient, ErrNotFound) || !errors.Is(errNew, ErrNotFound) || !errors.Is(errUnknown, ErrNotFound) {
		t.Fatalf("client=%v new=%v unknown=%v", errClient, errNew, errUnknown)
	}
	if f.db.sessions[HashToken(fresh)].codeOK || p.step != 0 {
		t.Fatal("an unconfirmed secret let someone in")
	}
}

// secretOf decodes what StartCodeSetup shows.
func secretOf(t *testing.T, text string) []byte {
	t.Helper()
	secret, err := b32.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestCodeSetup(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.db.add("new@example.com", RoleTeam, goodPW)
	token := f.signedIn(t, p.Email, SideTeam).Token

	// Act
	text, link, errStart := f.StartCodeSetup(ctx, token)
	secret := secretOf(t, text)
	_, _, errWrong := f.FinishCodeSetup(ctx, token, wrongCode)
	// The page shows the same secret again after a typing mistake.
	again, _, errAgain := f.StartCodeSetup(ctx, token)
	code := f.appCode(secret)
	done, backup, errFinish := f.FinishCodeSetup(ctx, token, code[:3]+" "+code[3:])

	// Assert
	u, err := url.Parse(link)
	if errStart != nil || err != nil || u.Query().Get("secret") != text || !strings.Contains(link, p.Email) {
		t.Fatalf("start: %v %q", errStart, link)
	}
	if !errors.Is(errWrong, ErrBadCode) || errAgain != nil || again != text {
		t.Fatalf("wrong=%v again=%v same=%v", errWrong, errAgain, again == text)
	}
	if errFinish != nil || !p.HasCode || done == token || !f.db.sessions[HashToken(done)].codeOK || len(f.db.sessions) != 1 {
		t.Fatalf("finish: %q %v", done, errFinish)
	}
	if len(backup) != backupCodeCount || len(p.backup) != backupCodeCount {
		t.Fatalf("%d codes shown, %d stored", len(backup), len(p.backup))
	}
	if stored, err := f.Sealer.Open(p.sealed, p.ID); err != nil || !bytes.Equal(stored, secret) {
		t.Fatal("the stored secret is not the one shown")
	}
	// The code that finished setup cannot sign in again; a backup code can.
	next := f.signedIn(t, p.Email, SideTeam).Token
	if _, err := f.Code(ctx, next, code); !errors.Is(err, ErrBadCode) {
		t.Fatalf("replay of the setup code: %v", err)
	}
	if _, err := f.Code(ctx, next, backup[0]); err != nil {
		t.Fatalf("backup code: %v", err)
	}
}

func TestCodeSetup_OtherSessionGetsItsOwnSecret(t *testing.T) {
	// Arrange: someone with the password looks at the setup page first.
	f := newFlows(t)
	ctx := context.Background()
	f.db.add("new@example.com", RoleTeam, goodPW)
	first := f.signedIn(t, "new@example.com", SideTeam).Token
	second := f.signedIn(t, "new@example.com", SideTeam).Token

	// Act
	seen, _, err1 := f.StartCodeSetup(ctx, first)
	mine, _, err2 := f.StartCodeSetup(ctx, second)
	_, _, errSeen := f.FinishCodeSetup(ctx, first, f.appCode(secretOf(t, seen)))

	// Assert: only the last secret stored can be confirmed, and it was never
	// shown to the first session.
	if err1 != nil || err2 != nil || seen == mine || !errors.Is(errSeen, ErrBadCode) {
		t.Fatalf("%v %v same=%v finish=%v", err1, err2, seen == mine, errSeen)
	}
}

func TestCodeSetup_OnlyOnce(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p, secret := f.enrolled("team@example.com")
	saved := slices.Clone(p.sealed)
	waiting := f.signedIn(t, p.Email, SideTeam).Token
	done, err := f.Code(ctx, f.signedIn(t, p.Email, SideTeam).Token, f.appCode(secret))
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"waiting for the code": waiting, "signed in": done} {
		// Act
		text, link, errStart := f.StartCodeSetup(ctx, token)
		fresh, backup, errFinish := f.FinishCodeSetup(ctx, token, f.appCode(secret))

		// Assert
		if !errors.Is(errStart, ErrCodeAlreadySet) || !errors.Is(errFinish, ErrCodeAlreadySet) || text+link+fresh != "" || backup != nil {
			t.Errorf("%s: start=%v finish=%v", name, errStart, errFinish)
		}
	}
	if !bytes.Equal(p.sealed, saved) || len(p.backup) != 0 {
		t.Fatal("the saved secret or codes changed")
	}
}

func TestCodeSetup_OnlyWhileWaiting(t *testing.T) {
	// Arrange: a client's session has no code step.
	f := newFlows(t)
	ctx := context.Background()
	p := f.db.add("owner@example.com", RoleOwner, goodPW)
	token := f.signedIn(t, p.Email, SideClient).Token
	before := maps.Clone(p.backup)

	// Act
	_, _, errStart := f.StartCodeSetup(ctx, token)
	_, _, errFinish := f.FinishCodeSetup(ctx, token, "123456")
	_, _, errUnknown := f.StartCodeSetup(ctx, "unknown")

	// Assert
	if !errors.Is(errStart, ErrNotFound) || !errors.Is(errFinish, ErrNotFound) || !errors.Is(errUnknown, ErrNotFound) {
		t.Fatalf("start=%v finish=%v unknown=%v", errStart, errFinish, errUnknown)
	}
	if p.sealed != nil || p.HasCode || !reflect.DeepEqual(before, p.backup) {
		t.Fatal("something was stored")
	}
}

func TestCodeSetup_Limits(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.db.add("new@example.com", RoleTeam, goodPW)
	var last []error
	for range 4 {
		token := f.signedIn(t, p.Email, SideTeam).Token
		if _, _, err := f.StartCodeSetup(ctx, token); err != nil {
			t.Fatal(err)
		}
		// Act
		for range 5 {
			_, _, err := f.FinishCodeSetup(ctx, token, wrongCode)
			last = append(last, err)
		}
	}
	token := f.signedIn(t, p.Email, SideTeam).Token
	text, _, err := f.StartCodeSetup(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	_, _, errRight := f.FinishCodeSetup(ctx, token, f.appCode(secretOf(t, text)))

	// Assert: the fifth try ends a session, and the twenty-first is not checked.
	if !errors.Is(last[3], ErrBadCode) || !errors.Is(last[4], ErrTooManyCodes) || f.db.ended != 4 {
		t.Fatalf("fourth=%v fifth=%v ended=%d", last[3], last[4], f.db.ended)
	}
	if !errors.Is(errRight, ErrTooManyCodes) || p.HasCode {
		t.Fatalf("beyond the limit: %v", errRight)
	}
}

func TestCodeSetup_BackupCodesNotSaved(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.db.add("new@example.com", RoleTeam, goodPW)
	token := f.signedIn(t, p.Email, SideTeam).Token
	text, _, err := f.StartCodeSetup(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	f.db.noBackup = errors.New("database gone")

	// Act
	done, backup, err := f.FinishCodeSetup(ctx, token, f.appCode(secretOf(t, text)))

	// Assert: the person now has a code but no backup codes, so it is logged.
	if err == nil || done != "" || backup != nil {
		t.Fatalf("token=%q codes=%d err=%v", done, len(backup), err)
	}
	if log := f.log.String(); !strings.Contains(log, `"level":"ERROR","msg":"backup codes not saved","user_id":1}`) {
		t.Fatalf("log: %s", log)
	}
}

func TestClose_WaitsForBackgroundMail(t *testing.T) {
	// Arrange: a reset email that is still being sent.
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.mail.block = make(chan struct{})
	f.Forgot(context.Background(), "owner@example.com", SideClient)
	over, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	early := f.Close(over)
	close(f.mail.block)
	err := f.Close(context.Background())

	// Assert
	if !errors.Is(early, context.Canceled) || err != nil || len(f.mail.sent) != 1 {
		t.Fatalf("early=%v then=%v sent=%d", early, err, len(f.mail.sent))
	}
}

func TestLimits_CountPerHour(t *testing.T) {
	// Arrange
	f := newFlows(t)

	// Act
	period := f.limits().Period

	// Assert
	if period != time.Hour {
		t.Fatalf("period %v", period)
	}
}

func TestLink_OpeningDoesNotUseIt(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.Mail = nil
	ctx := context.Background()
	got, err := f.Invite(ctx, "owner@example.com", RoleOwner, 1, "team@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token := linkToken(t, got.Link, appURL)
	for range 3 {
		if _, _, err := f.Store.Link(ctx, HashToken(token)); err != nil {
			t.Fatal(err)
		}
	}

	// Act
	err = f.SetPassword(ctx, token, goodPW)
	again := f.SetPassword(ctx, token, goodPW)

	// Assert
	if err != nil || !errors.Is(again, ErrLinkUsed) {
		t.Fatalf("set=%v again=%v", err, again)
	}
}

func TestSetPassword_Refused(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.db.add("owner@example.com", RoleOwner, "")
	f.db.links[HashToken("good")] = &memLink{user: p.ID, kind: LinkInvite}
	f.db.links[HashToken("used")] = &memLink{user: p.ID, kind: LinkInvite, used: true}

	// Act
	unknown := f.SetPassword(ctx, "junk", goodPW)
	used := f.SetPassword(ctx, "used", goodPW)
	hashed := f.hashes
	short := f.SetPassword(ctx, "good", "short")

	// Assert: a junk token costs no hashing.
	if !errors.Is(unknown, ErrNotFound) || !errors.Is(used, ErrLinkUsed) || hashed != 0 {
		t.Fatalf("unknown=%v used=%v hashes=%d", unknown, used, hashed)
	}
	if !errors.Is(short, ErrPasswordLength) || p.password != "" || f.db.links[HashToken("good")].used {
		t.Fatalf("short=%v", short)
	}
}

func TestSetPassword_RealHash(t *testing.T) {
	// Arrange: the Service as main wires it, with real password hashing.
	f := newFlows(t)
	f.hashPassword, f.checkPassword = nil, nil
	ctx := context.Background()
	p := f.db.add("owner@example.com", RoleOwner, "")
	f.db.links[HashToken("good")] = &memLink{user: p.ID, kind: LinkInvite}

	// Act
	errSet := f.SetPassword(ctx, "good", goodPW)
	got, errSignIn := f.SignIn(ctx, p.Email, goodPW, SideClient)

	// Assert
	if errSet != nil || errSignIn != nil || got.Token == "" || !strings.HasPrefix(p.password, "pbkdf2-sha256$") {
		t.Fatalf("set=%v sign in=%v", errSet, errSignIn)
	}
}

func TestInvite_Sent(t *testing.T) {
	for _, c := range []struct {
		role Role
		base string
	}{{RoleOwner, appURL}, {RoleStaff, appURL}, {RoleTeam, teamURL}} {
		// Arrange
		f := newFlows(t)

		// Act
		got, err := f.Invite(context.Background(), " New@Example.com ", c.role, 1, "team@example.com")

		// Assert
		if err != nil || got != (InviteResult{Sent: true}) || len(f.mail.sent) != 1 {
			t.Fatalf("%s: %+v %v", c.role, got, err)
		}
		token := linkToken(t, f.mailedLink(t), c.base)
		l := f.db.links[HashToken(token)]
		if l == nil || l.kind != LinkInvite || l.ttl != 7*24*time.Hour {
			t.Fatalf("%s: link %+v", c.role, l)
		}
		m := f.mail.sent[0]
		thai, english := strings.Index(m.body, "คุณได้รับเชิญ"), strings.Index(m.body, "You have been invited")
		if m.to != "new@example.com" || !strings.Contains(m.subject, "Pronto") || thai < 0 || english < thai || strings.Contains(m.body, "team@example.com") {
			t.Fatalf("%s: %+v", c.role, m)
		}
		if f.mail.limit <= 0 || f.mail.limit > 30*time.Second {
			t.Fatalf("send deadline %v", f.mail.limit)
		}
	}
}

func TestInvite_NoMailerReturnsLink(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.Mail = nil

	// Act
	got, err := f.Invite(context.Background(), "owner@example.com", RoleOwner, 1, "team@example.com")

	// Assert
	if err != nil || got.Sent || got.Added {
		t.Fatalf("%+v %v", got, err)
	}
	if f.db.links[HashToken(linkToken(t, got.Link, appURL))] == nil {
		t.Fatal("the link is not stored")
	}
}

func TestInvite_MailFails(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.mail.fail = errors.New("mail: rcpt: server answered 550")

	// Act
	got, err := f.Invite(context.Background(), "owner@example.com", RoleOwner, 7, "team@example.com")

	// Assert
	if err != nil || got.Sent || got.Added {
		t.Fatalf("%+v %v", got, err)
	}
	linkToken(t, got.Link, appURL)
	if log := f.log.String(); !strings.Contains(log, `"level":"ERROR"`) || !strings.Contains(log, `"user_id":1`) || !strings.Contains(log, `"account_id":7`) {
		t.Fatalf("log: %s", log)
	}
}

func TestInvite_ActivePersonIsAdded(t *testing.T) {
	// Arrange
	f := newFlows(t)
	p := f.db.add("owner@example.com", RoleOwner, goodPW)

	// Act
	got, err := f.Invite(context.Background(), p.Email, RoleOwner, 2, "team@example.com")

	// Assert
	if err != nil || got != (InviteResult{Added: true}) || len(f.db.links) != 0 || len(f.mail.sent) != 0 || !slices.Contains(p.Accounts, 2) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestService_InviteRefused(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)

	// Act
	got, err := f.Invite(context.Background(), "owner@example.com", RoleTeam, 0, "team@example.com")

	// Assert
	if !errors.Is(err, ErrRoleConflict) || got != (InviteResult{}) || len(f.db.links) != 0 || len(f.mail.sent) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func (f *flows) forgot(email string, side Side) {
	f.Forgot(context.Background(), email, side)
	f.background.Wait()
}

func TestForgot(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("team@example.com", RoleTeam, goodPW)

	// Act
	f.forgot(" Team@example.com", SideTeam)

	// Assert
	l := f.db.links[HashToken(linkToken(t, f.mailedLink(t), teamURL))]
	if l == nil || l.kind != LinkReset || l.ttl != time.Hour {
		t.Fatalf("link %+v", l)
	}
	m := f.mail.sent[0]
	thai, english := strings.Index(m.body, "ตั้งรหัสผ่านใหม่"), strings.Index(m.body, "new password")
	if m.to != "team@example.com" || thai < 0 || english < thai {
		t.Fatalf("%+v", m)
	}
}

func TestForgot_Silent(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.db.add("gone@example.com", RoleOwner, goodPW).disabled = true
	f.db.add("invited@example.com", RoleOwner, "")

	// Act
	f.forgot("nobody@example.com", SideClient)
	f.forgot("gone@example.com", SideClient)
	f.forgot("invited@example.com", SideClient)
	f.forgot("owner@example.com", SideTeam)

	// Assert
	if len(f.mail.sent) != 0 || len(f.db.links) != 0 {
		t.Fatalf("%d emails, %d links", len(f.mail.sent), len(f.db.links))
	}
}

func TestForgot_ReturnsBeforeTheWork(t *testing.T) {
	// Arrange: a mailer that does not answer, and a request that is over.
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.mail.block = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act: this would hang if Forgot sent the email itself.
	f.Forgot(ctx, "owner@example.com", SideClient)
	close(f.mail.block)
	f.background.Wait()

	// Assert
	if len(f.mail.sent) != 1 || f.mail.dead || f.mail.limit <= 0 || f.mail.limit > 30*time.Second {
		t.Fatalf("sent=%d dead=%v deadline=%v", len(f.mail.sent), f.mail.dead, f.mail.limit)
	}
}

func TestForgot_ThreeAnHour(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.add("owner@example.com", RoleOwner, goodPW)
	f.db.add("other@example.com", RoleOwner, goodPW)
	for range 3 {
		f.forgot("owner@example.com", SideClient)
	}
	last := linkToken(t, f.mailedLink(t), appURL)

	// Act
	f.forgot("owner@example.com", SideClient)

	// Assert: the refused request leaves the last link working.
	if len(f.mail.sent) != 3 || len(f.db.links) != 3 || f.db.links[HashToken(last)].used {
		t.Fatalf("%d emails, %d links", len(f.mail.sent), len(f.db.links))
	}
	f.forgot("other@example.com", SideClient)
	if len(f.mail.sent) != 4 {
		t.Fatal("one person's limit stopped another")
	}
}

func TestForgot_NoMailer(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.Mail = nil
	f.db.add("owner@example.com", RoleOwner, goodPW)

	// Act
	f.forgot("owner@example.com", SideClient)

	// Assert
	if log := f.log.String(); !strings.Contains(log, `"level":"WARN"`) || !strings.Contains(log, `"user_id":1`) || len(f.db.links) != 0 {
		t.Fatalf("links=%d log: %s", len(f.db.links), log)
	}
}

func TestLogs_NoSecrets(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	const email, password = "quiet.otter@example.com", "a very private password"
	var secrets []string
	keep := func(values ...string) { secrets = append(secrets, values...) }
	keep("quiet.otter", "example.com", password, "wrong horse battery")

	// Act: every flow, with its failures.
	invited, err := f.Invite(ctx, email, RoleTeam, 0, "admin@example.com")
	if err != nil || !invited.Sent {
		t.Fatal(invited, err)
	}
	link := f.mailedLink(t)
	welcome := linkToken(t, link, teamURL)
	keep(link, welcome)
	_ = f.SetPassword(ctx, "junk-token-value", password)
	if err := f.SetPassword(ctx, welcome, password); err != nil {
		t.Fatal(err)
	}
	_, _ = f.SignIn(ctx, email, "wrong horse battery", SideTeam)
	first, err := f.SignIn(ctx, email, password, SideTeam)
	if err != nil {
		t.Fatal(err)
	}
	text, otp, err := f.StartCodeSetup(ctx, first.Token)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = f.FinishCodeSetup(ctx, first.Token, "918273")
	code := f.appCode(secretOf(t, text))
	token, backup, err := f.FinishCodeSetup(ctx, first.Token, code)
	if err != nil {
		t.Fatal(err)
	}
	keep(first.Token, token, text, otp, code, "918273")
	keep(backup...)
	second, err := f.SignIn(ctx, email, password, SideTeam)
	if err != nil {
		t.Fatal(err)
	}
	keep(second.Token)
	for range 5 {
		_, _ = f.Code(ctx, second.Token, wrongCode)
	}
	f.forgot(email, SideTeam)
	keep(f.mailedLink(t))
	f.mail.fail = errors.New("mail: rcpt: server answered 550")
	f.forgot(email, SideTeam)
	_, _ = f.Invite(ctx, "second@example.com", RoleOwner, 1, email)
	f.Mail = nil
	f.forgot(email, SideTeam)

	// Assert
	log := f.log.String()
	if strings.Count(log, "\n") < 4 {
		t.Fatalf("expected the flows to log: %s", log)
	}
	for _, secret := range secrets {
		if strings.Contains(log, secret) {
			t.Errorf("log carries %q:\n%s", secret, log)
		}
	}
}
