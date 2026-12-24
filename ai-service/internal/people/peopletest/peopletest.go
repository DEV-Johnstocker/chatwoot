// Package peopletest holds in-memory stand-ins for what people.Service needs,
// shared by the tests of the service and of the pages that call it. Fields are
// read and set by tests directly; only the methods lock.
// Issue: DEV-Johnstocker/chatwoot#1
package peopletest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// Store is a Store in memory with the rules the flows lean on. Methods the
// flows do not use stay nil and panic.
type Store struct {
	people.Store

	mu         sync.Mutex
	People     map[int64]*Person
	Sessions   map[[32]byte]*Session
	Links      map[[32]byte]*Link
	TOTPReads  int
	EmailReads int   // calls to ByEmail
	Ended      int   // calls to EndSession
	NoBackup   error // SaveBackupCodes fails with it
	EmailErr   error // ByEmail fails with it
	SessionErr error // Session fails with it
	EndErr     error // EndSession fails with it
	ListErr    error // List fails with it
	LinkErr    error // NewLink fails with it
	EmailsErr  error // Emails and ClientEmails fail with it

	EmailsTimed bool // the last ClientEmails call had a time limit
}

type Person struct {
	people.Person
	Disabled bool
	Password string
	Sealed   []byte
	Step     int64
	Backup   map[[32]byte]bool // true once used
}

type Session struct {
	User     int64
	CodeOK   bool
	Tries    int
	MaxAge   time.Duration
	Uses     int       // how often Session read it
	LastSeen time.Time // tests set it; zero counts as never
}

type Link struct {
	User int64
	Kind string
	TTL  time.Duration
	Used bool
	// Expired is set by tests; no time passes here.
	Expired bool
}

func NewStore() *Store {
	return &Store{People: map[int64]*Person{}, Sessions: map[[32]byte]*Session{}, Links: map[[32]byte]*Link{}}
}

// Add puts in a person. A password hash makes them active.
func (m *Store) Add(email string, role people.Role, hash string) *Person {
	p := &Person{Person: people.Person{ID: int64(len(m.People) + 1), Email: email, Role: role}, Backup: map[[32]byte]bool{}}
	if hash != "" {
		p.Password, p.Active = hash, true
	}
	m.People[p.ID] = p
	return p
}

func (m *Store) byEmail(email string) *Person {
	for _, p := range m.People {
		if p.Email == strings.ToLower(strings.TrimSpace(email)) {
			return p
		}
	}
	return nil
}

func (m *Store) Invite(_ context.Context, email string, role people.Role, account int64, _ string) (people.Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.byEmail(email)
	if p == nil {
		p = m.Add(strings.ToLower(strings.TrimSpace(email)), role, "")
	}
	if p.Role != role {
		return people.Person{}, people.ErrRoleConflict
	}
	if role != people.RoleTeam && !slices.Contains(p.Accounts, account) {
		p.Accounts = append(p.Accounts, account)
	}
	return p.Person, nil
}

// List gives the account's people and the team, without disabled ones.
func (m *Store) List(_ context.Context, account int64) ([]people.Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ListErr != nil {
		return nil, m.ListErr
	}
	var out []people.Person
	for _, p := range m.People {
		if p.Disabled || (p.Role != people.RoleTeam && !slices.Contains(p.Accounts, account)) {
			continue
		}
		one := p.Person
		for _, s := range m.Sessions {
			if s.User == p.ID && s.CodeOK && s.LastSeen.After(one.LastSeen) {
				one.LastSeen = s.LastSeen
			}
		}
		one.InviteExpired = p.Password == "" && !m.invited(p.ID)
		out = append(out, one)
	}
	slices.SortFunc(out, func(a, b people.Person) int { return strings.Compare(a.Email, b.Email) })
	return out, nil
}

// invited reports an invitation link of the person that still works.
func (m *Store) invited(id int64) bool {
	for _, l := range m.Links {
		if l.User == id && l.Kind == people.LinkInvite && !l.Used && !l.Expired {
			return true
		}
	}
	return false
}

func (m *Store) Emails(_ context.Context, ids []int64) (map[int64]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.EmailsErr != nil {
		return nil, m.EmailsErr
	}
	out := map[int64]string{}
	for _, id := range ids {
		if p := m.People[id]; p != nil {
			out[id] = p.Email
		}
	}
	return out, nil
}

func (m *Store) ClientEmails(ctx context.Context, emails []string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, m.EmailsTimed = ctx.Deadline()
	if m.EmailsErr != nil {
		return nil, m.EmailsErr
	}
	var out []string
	for _, e := range emails {
		if p := m.byEmail(e); p != nil && (p.Role == people.RoleOwner || p.Role == people.RoleStaff) {
			out = append(out, p.Email)
		}
	}
	return out, nil
}

func (m *Store) Disable(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p == nil {
		return people.ErrNotFound
	}
	if p.Role == people.RoleTeam && p.Password != "" && !m.anotherTeam(id) {
		return people.ErrLastTeam
	}
	p.Disabled, p.Active = true, false
	m.endAll(id)
	for _, l := range m.Links {
		l.Used = l.Used || l.User == id
	}
	return nil
}

// anotherTeam reports a team person besides id who can sign in.
func (m *Store) anotherTeam(id int64) bool {
	for _, p := range m.People {
		if p.ID != id && p.Role == people.RoleTeam && p.Password != "" && !p.Disabled {
			return true
		}
	}
	return false
}

func (m *Store) endAll(id int64) {
	maps.DeleteFunc(m.Sessions, func(_ [32]byte, s *Session) bool { return s.User == id })
}

func (m *Store) RemoveFromAccount(_ context.Context, id, account int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p == nil || !slices.Contains(p.Accounts, account) {
		return people.ErrNotFound
	}
	p.Accounts = slices.DeleteFunc(slices.Clone(p.Accounts), func(a int64) bool { return a == account })
	return nil
}

func (m *Store) ClearCode(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p == nil {
		return people.ErrNotFound
	}
	p.HasCode, p.Sealed, p.Step, p.Backup = false, nil, 0, map[[32]byte]bool{}
	m.endAll(id)
	return nil
}

func (m *Store) ByEmail(_ context.Context, email string) (people.Person, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.EmailReads++
	if m.EmailErr != nil {
		return people.Person{}, "", m.EmailErr
	}
	p := m.byEmail(email)
	switch {
	case p == nil:
		return people.Person{}, "", people.ErrNotFound
	case p.Disabled:
		off := p.Person
		off.Active = false
		return off, "", nil
	}
	return p.Person, p.Password, nil
}

func (m *Store) NewSession(_ context.Context, id int64, password string, hash [32]byte, codeOK bool, maxAge time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.People[id]; p == nil || p.Disabled || p.Password == "" || p.Password != password {
		return people.ErrNotFound
	}
	m.Sessions[hash] = &Session{User: id, CodeOK: codeOK, MaxAge: maxAge}
	return nil
}

func (m *Store) Session(ctx context.Context, hash [32]byte, now time.Time) (people.Session, error) {
	m.mu.Lock()
	if s := m.Sessions[hash]; s != nil {
		s.Uses++
	}
	m.mu.Unlock()
	return m.PeekSession(ctx, hash, now)
}

func (m *Store) PeekSession(_ context.Context, hash [32]byte, _ time.Time) (people.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.SessionErr != nil {
		return people.Session{}, m.SessionErr
	}
	s := m.Sessions[hash]
	if s == nil {
		return people.Session{}, people.ErrNotFound
	}
	return people.Session{Person: m.People[s.User].Person, CodeOK: s.CodeOK}, nil
}

func (m *Store) UpgradeSession(_ context.Context, old, fresh [32]byte, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.Sessions[old]
	if s == nil || s.CodeOK {
		return people.ErrNotFound
	}
	delete(m.Sessions, old)
	s.CodeOK = true
	m.Sessions[fresh] = s
	return nil
}

func (m *Store) EndSession(_ context.Context, hash [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.EndErr != nil {
		return m.EndErr
	}
	m.Ended++
	delete(m.Sessions, hash)
	return nil
}

func (m *Store) CountCodeTry(_ context.Context, hash [32]byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.Sessions[hash]
	if s == nil {
		return 0, people.ErrNotFound
	}
	s.Tries++
	return s.Tries, nil
}

func (m *Store) NewLink(_ context.Context, id int64, kind string, hash [32]byte, _ string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.LinkErr != nil {
		return m.LinkErr
	}
	for _, l := range m.Links {
		if l.User == id && l.Kind == kind {
			l.Used = true
		}
	}
	m.Links[hash] = &Link{User: id, Kind: kind, TTL: ttl}
	return nil
}

func (m *Store) NewInviteLink(ctx context.Context, id int64, hash [32]byte, by string, ttl time.Duration) (people.Person, error) {
	m.mu.Lock()
	p := m.People[id]
	var err error
	switch {
	case p == nil || p.Disabled:
		err = people.ErrNotFound
	case p.Password != "":
		err = people.ErrHasPassword
	}
	m.mu.Unlock()
	if err != nil {
		return people.Person{}, err
	}
	if err := m.NewLink(ctx, id, people.LinkInvite, hash, by, ttl); err != nil {
		return people.Person{}, err
	}
	return p.Person, nil
}

func (m *Store) readLink(hash [32]byte) (*Link, error) {
	l := m.Links[hash]
	switch {
	case l == nil || l.Expired:
		return nil, people.ErrNotFound
	case l.Used:
		return nil, people.ErrLinkUsed
	}
	return l, nil
}

func (m *Store) Link(_ context.Context, hash [32]byte) (people.Person, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.readLink(hash)
	if err != nil {
		return people.Person{}, "", err
	}
	return m.People[l.User].Person, l.Kind, nil
}

func (m *Store) UseLink(_ context.Context, hash [32]byte, name, password string) (people.Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.readLink(hash)
	if err != nil {
		return people.Person{}, err
	}
	l.Used = true
	p := m.People[l.User]
	p.Name, p.Password, p.Active = name, password, true
	return p.Person, nil
}

func (m *Store) SetName(_ context.Context, id int64, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p == nil || p.Disabled {
		return people.ErrNotFound
	}
	p.Name = name
	return nil
}

func (m *Store) SaveTOTP(_ context.Context, id int64, sealed []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p.HasCode {
		return people.ErrCodeAlreadySet
	}
	p.Sealed, p.Step = slices.Clone(sealed), 0
	return nil
}

func (m *Store) ConfirmTOTP(_ context.Context, id int64, sealed []byte, step int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p.HasCode || !bytes.Equal(p.Sealed, sealed) {
		return false, nil
	}
	p.HasCode, p.Step = true, step
	return true, nil
}

func (m *Store) TOTP(_ context.Context, id int64) ([]byte, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.TOTPReads++
	p := m.People[id]
	if p.Sealed == nil {
		return nil, 0, people.ErrNotFound
	}
	return p.Sealed, p.Step, nil
}

func (m *Store) AcceptTOTPStep(_ context.Context, id, step int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.People[id]
	if p.Step >= step {
		return false, nil
	}
	p.Step = step
	return true, nil
}

func (m *Store) SaveBackupCodes(_ context.Context, id int64, hashes [][32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.NoBackup != nil {
		return m.NoBackup
	}
	p := m.People[id]
	p.Backup = map[[32]byte]bool{}
	for _, h := range hashes {
		p.Backup[h] = false
	}
	return nil
}

func (m *Store) UseBackupCode(_ context.Context, id int64, hash [32]byte) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	used, ok := m.People[id].Backup[hash]
	if !ok || used {
		return false, nil
	}
	m.People[id].Backup[hash] = true
	return true, nil
}

type SentMail struct{ To, Subject, Body string }

type Mailer struct {
	mu    sync.Mutex
	Sent  []SentMail
	Fail  error
	Block chan struct{} // when set, Send waits for it
	Limit time.Duration // how far off the last context's deadline was
	Dead  bool          // the last context had already ended
}

func (m *Mailer) Send(ctx context.Context, to, subject, body string) error {
	if m.Block != nil {
		<-m.Block
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if deadline, ok := ctx.Deadline(); ok {
		m.Limit = time.Until(deadline)
	}
	m.Dead = ctx.Err() != nil
	if m.Fail != nil {
		return m.Fail
	}
	m.Sent = append(m.Sent, SentMail{to, subject, body})
	return nil
}

// AppCode is what an authenticator app shows for the secret at now. It is
// written out here, apart from the code under test (RFC 6238).
func AppCode(secret []byte, now time.Time) string {
	mac := hmac.New(sha1.New, secret)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(now.Unix()/30)))
	sum := mac.Sum(nil)
	value := binary.BigEndian.Uint32(sum[sum[len(sum)-1]&0x0f:]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1_000_000)
}
