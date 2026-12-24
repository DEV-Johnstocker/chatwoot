// The people who sign in to Pronto, their sessions and their one-time links.
// The rules that guard them belong to the Store, so that two requests arriving
// together cannot both get past one.
// Issue: DEV-Johnstocker/chatwoot#1
package people

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/liquid"
)

// Role says what a person may do. A person has exactly one.
type Role string

const (
	RoleTeam  Role = "team" // runs the platform
	RoleOwner Role = "client_owner"
	RoleStaff Role = "client_staff"
)

// The kinds of one-time link.
const (
	LinkInvite = "invite"
	LinkReset  = "reset"
)

// How long a session lasts: unused, and in all. The team reaches every
// business, so its limits are the shorter ones.
const (
	ClientIdleLimit = 7 * 24 * time.Hour
	ClientMaxAge    = 30 * 24 * time.Hour
	TeamIdleLimit   = 12 * time.Hour
	TeamMaxAge      = 7 * 24 * time.Hour
	// CodeStepLimit is how long a session may wait for its code.
	CodeStepLimit = 10 * time.Minute
)

// Person is one row of pronto_users.
type Person struct {
	ID       int64
	Email    string
	Name     string
	Role     Role
	Accounts []int64 // empty for team: they reach every business
	HasCode  bool    // one-time code set up
	Active   bool    // has set a password and is not disabled
	LastSeen time.Time
	// InviteExpired is set by List only: they have no password yet and no
	// invitation link that still works.
	InviteExpired bool
}

// MayUse reports whether the person may act for the business.
func (p Person) MayUse(account int64) bool {
	if !p.Active || account <= 0 {
		return false
	}
	return p.Role == RoleTeam || slices.Contains(p.Accounts, account)
}

const maxName = 100 // characters, as in schema v30

// cleanName is ErrName for a name that is missing, too long, or holds signs
// that show nothing or change the order of the text around it. The two joiners
// (U+200C, U+200D) stay: Persian and several Indian scripts need them. A template
// is refused too: Chatwoot writes the name into a message when somebody starts a
// video call there, and runs it (lib/integrations/dyte/processor_service.rb).
func cleanName(name string, role Role) (string, error) {
	name = strings.TrimSpace(name)
	hidden := func(r rune) bool { // the two joiners are part of how some scripts are written
		return r != '\u200c' && r != '\u200d' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
			unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxName ||
		!strings.ContainsFunc(name, unicode.IsLetter) || strings.ContainsFunc(name, hidden) || liquid.Has(name) {
		return "", ErrName
	}
	if role != RoleTeam && saysPronto(name) {
		return "", ErrNameReserved
	}
	return name, nil
}

// lookalikes are the Cyrillic and Greek letters that pass for those of Pronto
// in one of their two cases. There is no full table of such letters here: the
// Team page shows the email beside the name.
var lookalikes = strings.NewReplacer(
	"\u0440", "p", "\u0433", "r", "\u043e", "o", "\u043f", "n", "\u0442", "t", // Cyrillic
	"\u03c1", "p", "\u03bf", "o", "\u03bd", "n", "\u03b7", "n", "\u03c4", "t") // Greek

// saysPronto reports whether Pronto is a word of the name, however it is
// written: a client's person must not pass for the Pronto team. Its two Thai
// spellings count anywhere, because Thai has no spaces between words.
func saysPronto(name string) bool {
	plain := strings.Map(func(r rune) rune {
		if unicode.IsMark(r) || r == '\u200c' || r == '\u200d' {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKD.String(name))
	words := strings.FieldsFunc(lookalikes.Replace(plain), func(r rune) bool { return !unicode.IsLetter(r) })
	return slices.Contains(words, "pronto") || strings.Contains(plain, "พรอนโต") || strings.Contains(plain, "โปรนโต")
}

// Session is a signed-in browser.
type Session struct {
	Person Person
	CodeOK bool // the second step has passed
}

// None of these carries an email, so they are safe to log.
var (
	ErrNotFound       = errors.New("not found")
	ErrInvalid        = errors.New("invalid value")
	ErrRoleConflict   = errors.New("this person already has another role")
	ErrLinkUsed       = errors.New("this link has already been used or replaced")
	ErrLastTeam       = errors.New("the last team person cannot be disabled")
	ErrCodeAlreadySet = errors.New("a one-time code is already set up")
	ErrHasPassword    = errors.New("this person already has a password")
	ErrName           = errors.New("the name is missing, too long or not plain text")
	ErrNameReserved   = errors.New("only the Pronto team may be called Pronto")
)

// Store keeps people, sessions and links.
type Store interface {
	// Invite adds a person, or adds a business to one with the same role. A
	// disabled person starts again with no password, no code and only this
	// business. The account is ignored for the team.
	Invite(ctx context.Context, email string, role Role, account int64, by string) (Person, error)
	// ByEmail returns no password hash for a disabled person.
	ByEmail(ctx context.Context, email string) (p Person, passwordHash string, err error)
	// List gives that business's people plus the team. Each comes with all
	// their Accounts, so it is for the Pronto team only.
	List(ctx context.Context, account int64) ([]Person, error)
	// Emails gives the email of each id that exists, disabled people included.
	// It is for the Pronto team only.
	Emails(ctx context.Context, ids []int64) (map[int64]string, error)
	// ClientEmails gives those of the emails, in lower case, that belong to a
	// person with a client role, disabled people included. All others, the
	// Pronto team's above all, are left out: a client may see the ones given.
	ClientEmails(ctx context.Context, emails []string) ([]string, error)
	Disable(ctx context.Context, id int64) error // also ends their sessions and links
	RemoveFromAccount(ctx context.Context, id, account int64) error

	// NewSession needs the hash the password was checked against, so that a
	// sign-in with a password that has just been reset gets no session.
	NewSession(ctx context.Context, userID int64, passwordHash string, hash [32]byte, codeOK bool, maxAge time.Duration) error
	// UpgradeSession marks the code step passed under a new token. It works
	// once, and its lifetime starts again at now.
	UpgradeSession(ctx context.Context, old, new [32]byte, now time.Time) error
	Session(ctx context.Context, hash [32]byte, now time.Time) (Session, error)
	// PeekSession is Session without counting as use: for what an open page
	// asks by itself, which must not keep a forgotten sign-in alive.
	PeekSession(ctx context.Context, hash [32]byte, now time.Time) (Session, error)
	EndSession(ctx context.Context, hash [32]byte) error
	CountCodeTry(ctx context.Context, hash [32]byte) (tries int, err error)

	// NewLink replaces the person's unused links of the same kind.
	NewLink(ctx context.Context, userID int64, kind string, hash [32]byte, by string, ttl time.Duration) error
	// NewInviteLink is NewLink for someone still to set a password, checked in
	// one step with it: a disabled person is ErrNotFound and one with a
	// password ErrHasPassword. It enables nobody.
	NewInviteLink(ctx context.Context, userID int64, hash [32]byte, by string, ttl time.Duration) (Person, error)
	Link(ctx context.Context, hash [32]byte) (p Person, kind string, err error) // reads only
	// UseLink sets the name and the password, ends every session of the person and voids
	// their other links.
	UseLink(ctx context.Context, hash [32]byte, name, passwordHash string) (Person, error)
	// SetName changes what customers and colleagues see. Someone disabled is
	// ErrNotFound.
	SetName(ctx context.Context, id int64, name string) error

	// SaveTOTP stores a code secret that is not confirmed yet. It never
	// replaces a confirmed one: a stolen password alone must not.
	SaveTOTP(ctx context.Context, id int64, sealed []byte) error
	// ConfirmTOTP takes the sealed secret the code was checked against. It is
	// false when that one is no longer waiting.
	ConfirmTOTP(ctx context.Context, id int64, sealed []byte, step int64) (bool, error)
	TOTP(ctx context.Context, id int64) (sealed []byte, lastStep int64, err error)
	AcceptTOTPStep(ctx context.Context, id, step int64) (bool, error) // false when the step was already used
	SaveBackupCodes(ctx context.Context, id int64, hashes [][32]byte) error
	UseBackupCode(ctx context.Context, id int64, hash [32]byte) (bool, error)
	ClearCode(ctx context.Context, id int64) error // lost phone: drops the secret, backup codes and sessions
}
