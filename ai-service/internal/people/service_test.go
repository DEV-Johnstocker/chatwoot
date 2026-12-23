package people_test

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	// The fake store imports people, so these tests sit outside the package.
	. "github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people/peopletest"
)

// add puts in a person whose password, if any, the fake hash below accepts.
func (f *flows) add(email string, role Role, password string) *peopletest.Person {
	if password != "" {
		password = "h:" + password
	}
	return f.db.Add(email, role, password)
}

// wait lets Forgot's background work finish.
func (f *flows) wait(t *testing.T) {
	t.Helper()
	if err := f.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// flows is a Service over fakes, with a clock the test moves and a password
// hash that costs nothing.
type flows struct {
	*Service
	db     *peopletest.Store
	mail   *peopletest.Mailer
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
	f := &flows{db: peopletest.NewStore(), mail: &peopletest.Mailer{}, log: &bytes.Buffer{}, clock: time.Unix(1_800_000_000, 0)}
	f.Service = &Service{
		Store: f.db, Sealer: sealer, Mail: f.mail, AppURL: appURL, TeamURL: teamURL,
		Logger: slog.New(slog.NewJSONHandler(f.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:    func() time.Time { return f.clock },
	}
	f.SetHashers(func(_ context.Context, pw string) (string, error) {
		f.hashes++
		if len(pw) < MinPasswordRunes {
			return "", ErrPasswordLength
		}
		return "h:" + pw, nil
	}, func(_ context.Context, hash, pw string) (bool, error) {
		f.checks++
		return hash == "h:"+pw, nil
	})
	return f
}

// enrolled adds an active team person with a confirmed code and returns the
// secret of their app.
func (f *flows) enrolled(email string) (*peopletest.Person, []byte) {
	p := f.add(email, RoleTeam, goodPW)
	secret := NewTOTPSecret()
	p.Sealed, p.HasCode = f.Sealer.Seal(secret, p.ID), true
	return p, secret
}

// appCode is what the person's app shows now.
func (f *flows) appCode(secret []byte) string {
	return peopletest.AppCode(secret, f.clock)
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
	if len(f.mail.Sent) == 0 {
		t.Fatal("no email sent")
	}
	for _, word := range strings.Fields(f.mail.Sent[len(f.mail.Sent)-1].Body) {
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
	f.add("team@example.com", RoleTeam, goodPW)
	f.add("owner@example.com", RoleOwner, goodPW)
	f.add("staff@example.com", RoleStaff, goodPW)
	f.add("gone@example.com", RoleOwner, goodPW).Disabled = true
	f.add("invited@example.com", RoleOwner, "")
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
		if f.checks != 1 || len(f.db.Sessions) != 0 {
			t.Errorf("%s: %d password checks, %d sessions", c.name, f.checks, len(f.db.Sessions))
		}
	}
}

func TestSignIn_ClientGetsAFullSession(t *testing.T) {
	for _, role := range []Role{RoleOwner, RoleStaff} {
		// Arrange
		f := newFlows(t)
		f.add("owner@example.com", role, goodPW)

		// Act
		got := f.signedIn(t, "Owner@example.com", SideClient)

		// Assert
		s := f.db.Sessions[HashToken(got.Token)]
		if got.NeedCode || got.SetUpCode || s == nil || !s.CodeOK || s.MaxAge != ClientMaxAge {
			t.Fatalf("%s: %+v %+v", role, got, s)
		}
	}
}

func TestSignIn_PasswordChangedMeanwhile(t *testing.T) {
	// Arrange: a reset lands between the check and the new session.
	f := newFlows(t)
	p := f.add("owner@example.com", RoleOwner, goodPW)
	f.SetHashers(nil, func(context.Context, string, string) (bool, error) {
		p.Password = "h:another"
		return true, nil
	})

	// Act
	got, err := f.SignIn(context.Background(), p.Email, goodPW, SideClient)

	// Assert
	if !errors.Is(err, ErrBadSignIn) || got.Token != "" || len(f.db.Sessions) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestPasswordWaits_AreBounded(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.add("owner@example.com", RoleOwner, goodPW)
	f.db.Links[HashToken("t")] = &peopletest.Link{User: 1, Kind: LinkReset}
	var waits []time.Duration
	busy := func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Fatal("waits for ever")
		}
		waits = append(waits, time.Until(deadline))
		return ErrBusy
	}
	f.SetHashers(func(ctx context.Context, _ string) (string, error) { return "", busy(ctx) },
		func(ctx context.Context, _, _ string) (bool, error) { return false, busy(ctx) })

	// Act
	_, errSignIn := f.SignIn(context.Background(), "owner@example.com", goodPW, SideClient)
	errSet := f.SetPassword(context.Background(), "t", "Mali", goodPW)

	// Assert
	if !errors.Is(errSignIn, ErrBusy) || !errors.Is(errSet, ErrBusy) || f.db.Links[HashToken("t")].Used {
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
	f.add("new@example.com", RoleTeam, goodPW)

	// Act
	first := f.signedIn(t, "team@example.com", SideTeam)
	fresh := f.signedIn(t, "new@example.com", SideTeam)
	before := *f.db.Sessions[HashToken(first.Token)]
	token, err := f.Code(ctx, first.Token, f.appCode(secret))

	// Assert
	if !first.NeedCode || first.SetUpCode || !fresh.SetUpCode || fresh.NeedCode || before.CodeOK || before.MaxAge != CodeStepLimit {
		t.Fatalf("first=%+v new=%+v session=%+v", first, fresh, before)
	}
	if err != nil || token == "" || token == first.Token || !f.db.Sessions[HashToken(token)].CodeOK {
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
	valid := []string{peopletest.AppCode(secret, f.clock.Add(-30*time.Second)), f.appCode(secret), peopletest.AppCode(secret, f.clock.Add(30*time.Second))}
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
	if !errors.Is(errs[4], ErrTooManyCodes) || f.db.Ended != 1 || len(f.db.Sessions) != 0 {
		t.Fatalf("fifth=%v ended=%d sessions=%d", errs[4], f.db.Ended, len(f.db.Sessions))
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
	if err1 != nil || !errors.Is(err2, ErrBadCode) || f.db.Sessions[HashToken(two)].CodeOK {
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
	reads, step := f.db.TOTPReads, p.Step

	// Act
	_, errApp := f.Code(ctx, token, f.appCode(secret))
	_, errBackup := f.Code(ctx, token, codes[0])
	_, errOther := f.Code(ctx, f.signedIn(t, "other@example.com", SideTeam).Token, f.appCode(other))

	// Assert
	if !errors.Is(errApp, ErrHourlyCodes) || !errors.Is(errBackup, ErrHourlyCodes) || errors.Is(errApp, ErrTooManyCodes) || errOther != nil {
		t.Fatalf("app=%v backup=%v other person=%v", errApp, errBackup, errOther)
	}
	if f.db.TOTPReads != reads+1 || p.Step != step || p.Backup[HashBackupCode(codes[0])] || f.db.Sessions[HashToken(token)].CodeOK {
		t.Fatal("a code was checked beyond the limit")
	}
}

func TestCode_OnlyWhileWaiting(t *testing.T) {
	// Arrange: a client's session, and a team session with no code yet but a
	// secret that was never confirmed.
	f := newFlows(t)
	ctx := context.Background()
	f.add("owner@example.com", RoleOwner, goodPW)
	p := f.add("new@example.com", RoleTeam, goodPW)
	secret := NewTOTPSecret()
	p.Sealed = f.Sealer.Seal(secret, p.ID)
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
	if f.db.Sessions[HashToken(fresh)].CodeOK || p.Step != 0 {
		t.Fatal("an unconfirmed secret let someone in")
	}
}

// secretOf decodes what StartCodeSetup shows.
func secretOf(t *testing.T, text string) []byte {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestCodeSetup(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("new@example.com", RoleTeam, goodPW)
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
	if errFinish != nil || !p.HasCode || done == token || !f.db.Sessions[HashToken(done)].CodeOK || len(f.db.Sessions) != 1 {
		t.Fatalf("finish: %q %v", done, errFinish)
	}
	if len(backup) != BackupCodeCount || len(p.Backup) != BackupCodeCount {
		t.Fatalf("%d codes shown, %d stored", len(backup), len(p.Backup))
	}
	if stored, err := f.Sealer.Open(p.Sealed, p.ID); err != nil || !bytes.Equal(stored, secret) {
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
	f.add("new@example.com", RoleTeam, goodPW)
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
	saved := slices.Clone(p.Sealed)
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
	if !bytes.Equal(p.Sealed, saved) || len(p.Backup) != 0 {
		t.Fatal("the saved secret or codes changed")
	}
}

func TestCodeSetup_OnlyWhileWaiting(t *testing.T) {
	// Arrange: a client's session has no code step.
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("owner@example.com", RoleOwner, goodPW)
	token := f.signedIn(t, p.Email, SideClient).Token
	before := maps.Clone(p.Backup)

	// Act
	_, _, errStart := f.StartCodeSetup(ctx, token)
	_, _, errFinish := f.FinishCodeSetup(ctx, token, "123456")
	_, _, errUnknown := f.StartCodeSetup(ctx, "unknown")

	// Assert
	if !errors.Is(errStart, ErrNotFound) || !errors.Is(errFinish, ErrNotFound) || !errors.Is(errUnknown, ErrNotFound) {
		t.Fatalf("start=%v finish=%v unknown=%v", errStart, errFinish, errUnknown)
	}
	if p.Sealed != nil || p.HasCode || !reflect.DeepEqual(before, p.Backup) {
		t.Fatal("something was stored")
	}
}

func TestCodeSetup_Limits(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("new@example.com", RoleTeam, goodPW)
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
	if !errors.Is(last[3], ErrBadCode) || !errors.Is(last[4], ErrTooManyCodes) || f.db.Ended != 4 {
		t.Fatalf("fourth=%v fifth=%v ended=%d", last[3], last[4], f.db.Ended)
	}
	if !errors.Is(errRight, ErrHourlyCodes) || p.HasCode {
		t.Fatalf("beyond the limit: %v", errRight)
	}
}

func TestCodeSetup_BackupCodesNotSaved(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("new@example.com", RoleTeam, goodPW)
	token := f.signedIn(t, p.Email, SideTeam).Token
	text, _, err := f.StartCodeSetup(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	f.db.NoBackup = errors.New("database gone")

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
	f.add("owner@example.com", RoleOwner, goodPW)
	f.mail.Block = make(chan struct{})
	f.Forgot(context.Background(), "owner@example.com", SideClient)
	over, cancel := context.WithCancel(context.Background())
	cancel()

	// Act
	early := f.Close(over)
	close(f.mail.Block)
	err := f.Close(context.Background())

	// Assert
	if !errors.Is(early, context.Canceled) || err != nil || len(f.mail.Sent) != 1 {
		t.Fatalf("early=%v then=%v sent=%d", early, err, len(f.mail.Sent))
	}
}

func TestLimits_CountPerHour(t *testing.T) {
	// Arrange
	f := newFlows(t)

	// Act
	period := f.Period()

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
	err = f.SetPassword(ctx, token, "Mali", goodPW)
	again := f.SetPassword(ctx, token, "Mali", goodPW)

	// Assert
	if err != nil || !errors.Is(again, ErrLinkUsed) {
		t.Fatalf("set=%v again=%v", err, again)
	}
}

func TestSetPassword_Refused(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("owner@example.com", RoleOwner, "")
	f.db.Links[HashToken("good")] = &peopletest.Link{User: p.ID, Kind: LinkInvite}
	f.db.Links[HashToken("used")] = &peopletest.Link{User: p.ID, Kind: LinkInvite, Used: true}

	// Act
	unknown := f.SetPassword(ctx, "junk", "Mali", goodPW)
	used := f.SetPassword(ctx, "used", "Mali", goodPW)
	hashed := f.hashes
	short := f.SetPassword(ctx, "good", "Mali", "short")

	// Assert: a junk token costs no hashing.
	if !errors.Is(unknown, ErrNotFound) || !errors.Is(used, ErrLinkUsed) || hashed != 0 {
		t.Fatalf("unknown=%v used=%v hashes=%d", unknown, used, hashed)
	}
	if !errors.Is(short, ErrPasswordLength) || p.Password != "" || f.db.Links[HashToken("good")].Used {
		t.Fatalf("short=%v", short)
	}
}

func TestSetPassword_KeepsTheName(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("owner@example.com", RoleOwner, "")
	f.db.Links[HashToken("good")] = &peopletest.Link{User: p.ID, Kind: LinkInvite}

	// Act
	err := f.SetPassword(ctx, "good", "  มะลิ ใจดี ", goodPW)

	// Assert
	if err != nil || p.Name != "มะลิ ใจดี" || p.Password == "" {
		t.Fatalf("name %q: %v", p.Name, err)
	}
}

// What customers would see: names that are missing, too long or not plain.
var badNames = map[string]string{
	"missing":           "",
	"only spaces":       " \t ",
	"only invisible":    "\u200b\u2060",
	"no letter":         "- 7 -",
	"101 characters":    strings.Repeat("ก", 101),
	"a new line":        "Mali\nPronto",
	"a control sign":    "Mali\x07",
	"a deleted sign":    "Mali\x7f",
	"written backwards": "Mali\u202eotnorP",
	"a line separator":  "Mali\u2028Pronto",
	"broken text":       "Mali\xff",
	"a template":        "Mali {{contact.email}}",
	"a template tag":    "Mali {% for",
	"a hidden space":    "Ma\u200bli",
	"a hidden joiner":   "Ma\u2060li",
	"a byte order mark": "Mali\ufeff",
}

func TestSetPassword_BadNameChangesNothing(t *testing.T) {
	for name, given := range badNames {
		// Arrange
		f := newFlows(t)
		p := f.add("owner@example.com", RoleOwner, "")
		f.db.Links[HashToken("good")] = &peopletest.Link{User: p.ID, Kind: LinkInvite}

		// Act
		err := f.SetPassword(context.Background(), "good", given, goodPW)

		// Assert: no password was hashed for it either.
		if !errors.Is(err, ErrName) || p.Name != "" || p.Password != "" || f.db.Links[HashToken("good")].Used || f.hashes != 0 {
			t.Errorf("%s: %v, name %q", name, err, p.Name)
		}
	}
}

func TestSetName(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	p := f.add("owner@example.com", RoleOwner, "hash")
	longest := strings.Repeat("ก", 100)

	for _, given := range []string{" Mali ", "O'Brien 2", "नमस्\u200dते", "می\u200cخواهم", longest} {
		// Act
		err := f.SetName(ctx, p.Person, given)

		// Assert
		if err != nil || p.Name != strings.TrimSpace(given) {
			t.Errorf("%q: %q %v", given, p.Name, err)
		}
	}
	for name, given := range badNames {
		// Act
		err := f.SetName(ctx, p.Person, given)

		// Assert
		if !errors.Is(err, ErrName) || p.Name != longest {
			t.Errorf("%s: %v, name %q", name, err, p.Name)
		}
	}
	if err := f.SetName(ctx, Person{ID: 99}, "Mali"); !errors.Is(err, ErrNotFound) {
		t.Errorf("nobody: %v", err)
	}
}

// A client's person called Pronto could pass for us, to colleagues and to
// customers. Only that word is ours: other people's names are free.
func TestName_ProntoIsOurs(t *testing.T) {
	ctx := context.Background()
	for _, role := range []Role{RoleOwner, RoleStaff, RoleTeam} {
		for _, given := range []string{"Pronto", "PRONTO", "pronto team", "Mali (Pronto)", "Mali_Pronto", "Pron\u200dto", "Ｐｒｏｎｔｏ",
			"พรอนโต", "โปรนโต", "ทีมงานพรอนโต", "มะลิ โปรนโตซัพพอร์ต", "พร็อนโต้", "พรอน\u200cโต"} {
			// Arrange
			f := newFlows(t)
			p := f.add("person@example.com", role, "hash")
			p.Name = "Mali"
			password := p.Password
			f.db.Links[HashToken("good")] = &peopletest.Link{User: p.ID, Kind: LinkInvite}

			// Act
			byName := f.SetName(ctx, p.Person, given)
			after := p.Name
			byLink := f.SetPassword(ctx, "good", given, goodPW)

			// Assert
			if role == RoleTeam {
				if byName != nil || byLink != nil {
					t.Errorf("team %q: %v %v", given, byName, byLink)
				}
				continue
			}
			if !errors.Is(byName, ErrNameReserved) || !errors.Is(byLink, ErrNameReserved) || after != "Mali" || p.Password != password || f.db.Links[HashToken("good")].Used {
				t.Errorf("%s %q: %v %v, name %q", role, given, byName, byLink, after)
			}
		}
	}
	// Words that only contain it are names like any other.
	f := newFlows(t)
	p := f.add("person@example.com", RoleStaff, "hash")
	if err := f.SetName(ctx, p.Person, "Prontolino"); err != nil {
		t.Error(err)
	}
}

// Letters that show nothing or look like others do not get around the rule, and
// names in other scripts are still names.
func TestSetName_HiddenAndLookalikeLetters(t *testing.T) {
	ctx := context.Background()
	hidden := []string{"Pro\u00adnto", "Pro\u2063nto", "Pro\u034fnto", "Pro\u115fnto", "Pro\u3164nto", "Pro\ufe0fnto", "Pro\U000e0100nto", "Ma\u00adli"}
	reserved := []string{"Pr\u043ento", "\u0440ronto", "\u0420R\u041eNTO", "\u03a1r\u03bfnto team", "Pr\u00f3nto", "Pro\u0301nto", "P\u0433o\u043f\u0442o", "PRO\u039d\u03a4O"}
	names := []string{"พรชัย โตมร", "โปรด นนท์", "พร อนันต์", "สมชาย น้ำผึ้ง", "กุ๊กไก่ ปิ่น", "\u0645\u06cc\u200c\u062e\u0648\u0627\u0647\u0645", "Прохор Петров", "Πέτρος Νότου", "Prontosa", "José Núñez"}
	refused := func(names []string, want error) {
		for _, given := range names {
			// Arrange
			f := newFlows(t)
			p := f.add("person@example.com", RoleStaff, "hash")
			p.Name = "Mali"

			// Act
			err := f.SetName(ctx, p.Person, given)

			// Assert
			if !errors.Is(err, want) || p.Name != "Mali" {
				t.Errorf("%+q: %v, name %q", given, err, p.Name)
			}
		}
	}
	refused(hidden, ErrName)
	refused(reserved, ErrNameReserved)
	for _, given := range names {
		// Arrange
		f := newFlows(t)
		p := f.add("person@example.com", RoleStaff, "hash")

		// Act
		err := f.SetName(ctx, p.Person, given)

		// Assert
		if err != nil || p.Name != given {
			t.Errorf("%+q: %v, name %q", given, err, p.Name)
		}
	}
}

func TestSetPassword_RealHash(t *testing.T) {
	// Arrange: the Service as main wires it, with real password hashing.
	f := newFlows(t)
	f.SetHashers(nil, nil)
	ctx := context.Background()
	p := f.add("owner@example.com", RoleOwner, "")
	f.db.Links[HashToken("good")] = &peopletest.Link{User: p.ID, Kind: LinkInvite}

	// Act
	errSet := f.SetPassword(ctx, "good", "Mali", goodPW)
	got, errSignIn := f.SignIn(ctx, p.Email, goodPW, SideClient)

	// Assert
	if errSet != nil || errSignIn != nil || got.Token == "" || !strings.HasPrefix(p.Password, "pbkdf2-sha256$") {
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
		if err != nil || got != (InviteResult{UserID: 1, Sent: true}) || len(f.mail.Sent) != 1 {
			t.Fatalf("%s: %+v %v", c.role, got, err)
		}
		token := linkToken(t, f.mailedLink(t), c.base)
		l := f.db.Links[HashToken(token)]
		if l == nil || l.Kind != LinkInvite || l.TTL != 7*24*time.Hour {
			t.Fatalf("%s: link %+v", c.role, l)
		}
		m := f.mail.Sent[0]
		thai, english := strings.Index(m.Body, "คุณได้รับเชิญ"), strings.Index(m.Body, "You have been invited")
		if m.To != "new@example.com" || !strings.Contains(m.Subject, "Pronto") || thai < 0 || english < thai || strings.Contains(m.Body, "team@example.com") {
			t.Fatalf("%s: %+v", c.role, m)
		}
		if f.mail.Limit <= 0 || f.mail.Limit > 30*time.Second {
			t.Fatalf("send deadline %v", f.mail.Limit)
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
	if err != nil || got.UserID != 1 || got.Sent || got.Added {
		t.Fatalf("%+v %v", got, err)
	}
	if f.db.Links[HashToken(linkToken(t, got.Link, appURL))] == nil {
		t.Fatal("the link is not stored")
	}
}

func TestInvite_MailFails(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.mail.Fail = errors.New("mail: rcpt: server answered 550")

	// Act
	got, err := f.Invite(context.Background(), "owner@example.com", RoleOwner, 7, "team@example.com")

	// Assert
	if err != nil || got.UserID != 1 || got.Sent || got.Added {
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
	p := f.add("owner@example.com", RoleOwner, goodPW)

	// Act
	got, err := f.Invite(context.Background(), p.Email, RoleOwner, 2, "team@example.com")

	// Assert
	if err != nil || got != (InviteResult{UserID: p.ID, Added: true}) || len(f.db.Links) != 0 || len(f.mail.Sent) != 0 || !slices.Contains(p.Accounts, 2) {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestService_InviteRefused(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.add("owner@example.com", RoleOwner, goodPW)

	// Act
	got, err := f.Invite(context.Background(), "owner@example.com", RoleTeam, 0, "team@example.com")

	// Assert
	if !errors.Is(err, ErrRoleConflict) || got != (InviteResult{}) || len(f.db.Links) != 0 || len(f.mail.Sent) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestInvite_BadEmail(t *testing.T) {
	for _, email := range []string{"", "nobody", "a b@x", "@x.example", "a@", "a@x.example\r\nBcc: b@x.example", "a\n@x.example",
		"Somsri <a@x.example>", "<a@x.example>", "a@x.example, b@x.example", strings.Repeat("a", 311) + "@x.example"} {
		// Arrange
		f := newFlows(t)

		// Act
		got, err := f.Invite(context.Background(), email, RoleStaff, 1, "team@example.com")

		// Assert
		if !errors.Is(err, ErrInvalid) || got != (InviteResult{}) || len(f.db.People) != 0 || len(f.mail.Sent) != 0 {
			t.Errorf("%q: %+v %v, %d people", email, got, err, len(f.db.People))
		}
	}
}

func TestInvite_LinkNotStored(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.db.LinkErr = errors.New("database is down")

	// Act
	got, err := f.Invite(context.Background(), "new@example.com", RoleStaff, 1, "team@example.com")

	// Assert: the person is there, and the caller learns which.
	if err == nil || got != (InviteResult{UserID: 1}) || len(f.db.People) != 1 || len(f.mail.Sent) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestResend(t *testing.T) {
	// Arrange
	f := newFlows(t)
	p := f.db.Add("invited@example.com", RoleStaff, "")

	// Act
	got, err := f.Resend(context.Background(), p.ID, 7, "team@example.com")

	// Assert
	if err != nil || got != (InviteResult{UserID: p.ID, Sent: true}) || len(f.mail.Sent) != 1 || f.mail.Sent[0].To != p.Email {
		t.Fatalf("%+v %v %+v", got, err, f.mail.Sent)
	}
	l := f.db.Links[HashToken(linkToken(t, f.mailedLink(t), appURL))]
	if l == nil || l.User != p.ID || l.Kind != LinkInvite || l.TTL != 7*24*time.Hour {
		t.Fatalf("link %+v", l)
	}
}

func TestResend_MailFailsNamesTheAccount(t *testing.T) {
	// Arrange
	f := newFlows(t)
	p := f.db.Add("invited@example.com", RoleStaff, "")
	f.mail.Fail = errors.New("mail: rcpt: server answered 550")

	// Act
	got, err := f.Resend(context.Background(), p.ID, 7, "team@example.com")

	// Assert
	if err != nil || got.Sent {
		t.Fatalf("%+v %v", got, err)
	}
	if log := f.log.String(); !strings.Contains(log, `"user_id":1`) || !strings.Contains(log, `"account_id":7`) {
		t.Fatalf("log: %s", log)
	}
}

func TestResend_Refused(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.Mail = nil
	off := f.db.Add("off@example.com", RoleStaff, "")
	off.Disabled = true
	on := f.add("on@example.com", RoleStaff, goodPW)

	for id, want := range map[int64]error{off.ID: ErrNotFound, on.ID: ErrHasPassword, 99: ErrNotFound} {
		// Act
		got, err := f.Resend(context.Background(), id, 7, "team@example.com")

		// Assert
		if !errors.Is(err, want) || got != (InviteResult{}) {
			t.Errorf("person %d: %+v %v, want %v", id, got, err, want)
		}
	}
	if len(f.db.Links) != 0 || !off.Disabled {
		t.Fatalf("something changed: %d links, disabled %v", len(f.db.Links), off.Disabled)
	}
}

func (f *flows) forgot(email string, side Side) {
	f.Forgot(context.Background(), email, side)
	_ = f.Close(context.Background()) // cannot fail: the context never ends
}

func TestForgot(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.add("team@example.com", RoleTeam, goodPW)

	// Act
	f.forgot(" Team@example.com", SideTeam)

	// Assert
	l := f.db.Links[HashToken(linkToken(t, f.mailedLink(t), teamURL))]
	if l == nil || l.Kind != LinkReset || l.TTL != time.Hour {
		t.Fatalf("link %+v", l)
	}
	m := f.mail.Sent[0]
	thai, english := strings.Index(m.Body, "ตั้งรหัสผ่านใหม่"), strings.Index(m.Body, "new password")
	if m.To != "team@example.com" || thai < 0 || english < thai {
		t.Fatalf("%+v", m)
	}
}

func TestForgot_Silent(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.add("owner@example.com", RoleOwner, goodPW)
	f.add("gone@example.com", RoleOwner, goodPW).Disabled = true
	f.add("invited@example.com", RoleOwner, "")

	// Act
	f.forgot("nobody@example.com", SideClient)
	f.forgot("gone@example.com", SideClient)
	f.forgot("invited@example.com", SideClient)
	f.forgot("owner@example.com", SideTeam)

	// Assert
	if len(f.mail.Sent) != 0 || len(f.db.Links) != 0 {
		t.Fatalf("%d emails, %d links", len(f.mail.Sent), len(f.db.Links))
	}
}

func TestForgot_ReturnsBeforeTheWork(t *testing.T) {
	// Arrange: a mailer that does not answer, and a request that is over.
	f := newFlows(t)
	f.add("owner@example.com", RoleOwner, goodPW)
	f.mail.Block = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Act: this would hang if Forgot sent the email itself.
	f.Forgot(ctx, "owner@example.com", SideClient)
	close(f.mail.Block)
	f.wait(t)

	// Assert
	if len(f.mail.Sent) != 1 || f.mail.Dead || f.mail.Limit <= 0 || f.mail.Limit > 30*time.Second {
		t.Fatalf("sent=%d dead=%v deadline=%v", len(f.mail.Sent), f.mail.Dead, f.mail.Limit)
	}
}

func TestForgot_ThreeAnHour(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.add("owner@example.com", RoleOwner, goodPW)
	f.add("other@example.com", RoleOwner, goodPW)
	for range 3 {
		f.forgot("owner@example.com", SideClient)
	}
	last := linkToken(t, f.mailedLink(t), appURL)

	// Act
	f.forgot("owner@example.com", SideClient)

	// Assert: the refused request leaves the last link working.
	if len(f.mail.Sent) != 3 || len(f.db.Links) != 3 || f.db.Links[HashToken(last)].Used {
		t.Fatalf("%d emails, %d links", len(f.mail.Sent), len(f.db.Links))
	}
	f.forgot("other@example.com", SideClient)
	if len(f.mail.Sent) != 4 {
		t.Fatal("one person's limit stopped another")
	}
}

func TestForgot_NoMailer(t *testing.T) {
	// Arrange
	f := newFlows(t)
	f.Mail = nil
	f.add("owner@example.com", RoleOwner, goodPW)

	// Act
	f.forgot("owner@example.com", SideClient)

	// Assert
	if log := f.log.String(); !strings.Contains(log, `"level":"WARN"`) || !strings.Contains(log, `"user_id":1`) || len(f.db.Links) != 0 {
		t.Fatalf("links=%d log: %s", len(f.db.Links), log)
	}
}

func TestLogs_NoSecrets(t *testing.T) {
	// Arrange
	f := newFlows(t)
	ctx := context.Background()
	const email, password = "quiet.otter@example.com", "a very private password"
	var secrets []string
	keep := func(values ...string) { secrets = append(secrets, values...) }
	keep("quiet.otter", "example.com", password, "wrong horse battery", "Private Name")

	// Act: every flow, with its failures.
	invited, err := f.Invite(ctx, email, RoleTeam, 0, "admin@example.com")
	if err != nil || !invited.Sent {
		t.Fatal(invited, err)
	}
	link := f.mailedLink(t)
	welcome := linkToken(t, link, teamURL)
	keep(link, welcome)
	_ = f.SetPassword(ctx, "junk-token-value", "Private Name", password)
	if err := f.SetPassword(ctx, welcome, "Private Name", password); err != nil {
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
	f.mail.Fail = errors.New("mail: rcpt: server answered 550")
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
