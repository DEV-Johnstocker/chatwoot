// Package identity gives each Pronto person a Chatwoot user of their own, so
// that a reply in the Inbox carries their name. The user is made on first use,
// is an agent in the person's businesses only, and leaves a business when the
// person does.
//
// Nobody signs in to Chatwoot with such a user: the password is random and
// thrown away, and the address receives no mail. Tokens stay in memory.
// Issue: DEV-Johnstocker/chatwoot#1
package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/chatwoot"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// What Agent refuses with. Any other error is the database's.
var (
	ErrNotAllowed   = errors.New("the person may not use this business")
	ErrNotConnected = errors.New("the platform token was not given this business")
	ErrUnavailable  = errors.New("chatwoot does not answer")
	ErrRefused      = errors.New("chatwoot refused")
)

// Reason is the sentence a page shows, through T, for an error of Agent.
func Reason(err error) string {
	switch {
	case errors.Is(err, ErrNotAllowed):
		return "You cannot answer chats of this business."
	case errors.Is(err, ErrNotConnected):
		return "This business is not connected to the Inbox yet. Ask the Pronto team."
	case errors.Is(err, ErrRefused):
		return "Your chat access could not be set up. Ask the Pronto team."
	}
	return "The chats cannot be reached right now. Try again in a moment."
}

const (
	// checkEvery is how long a set-up agent is trusted before Chatwoot is
	// asked again, which also puts right what was changed there by hand.
	checkEvery = 10 * time.Minute
	workLimit  = 25 * time.Second
	lowerLimit = 5 * time.Second
	busyWait   = 100 * time.Millisecond

	serviceName = "Pronto"
	// unnamed is for a person without a name: their email is never shown, as
	// customers can see the name in a website chat.
	unnamed = "Team member"
)

// Agent is a person acting in one business.
type Agent struct {
	AccountID int64
	UserID    int64            // their Chatwoot user, for example to assign a chat to
	Client    *chatwoot.Client // calls Chatwoot as them
}

// Service makes, finds and removes people's Chatwoot users.
type Service struct {
	Store    *Postgres
	Platform *chatwoot.Platform
	Logger   *slog.Logger
	Now      func() time.Time // nil: time.Now

	once sync.Once
	wake chan struct{}

	mu     sync.Mutex
	agents map[membership]cached
}

type cached struct {
	agent Agent
	until time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) wakeup() chan struct{} {
	s.once.Do(func() { s.wake = make(chan struct{}, 1) })
	return s.wake
}

// Agent returns p acting in the business, and sets that up on first use. p
// must come from the session of the request being answered: that is what ends
// the access of someone who was just removed.
func (s *Service) Agent(ctx context.Context, p people.Person, account int64) (Agent, error) {
	if !p.MayUse(account) {
		return Agent{}, ErrNotAllowed
	}
	ctx, cancel := context.WithTimeout(ctx, workLimit)
	defer cancel()
	key := membership{p.ID, account}
	for {
		// Looked up again after each wait: whoever had the lease may have been
		// setting up the same agent.
		if a, ok := s.known(key); ok {
			return a, nil
		}
		c, err := s.Store.claimPerson(ctx, p.ID, account, newAddress())
		if errors.Is(err, errBusy) {
			if err := pause(ctx); err != nil {
				return Agent{}, fmt.Errorf("%w (%w)", ErrUnavailable, errBusy)
			}
			continue
		}
		if err != nil {
			return Agent{}, err
		}
		a, err := s.setUp(ctx, c, p, account)
		if err == nil {
			s.keep(key, a)
		}
		s.release(ctx, c)
		return a, err
	}
}

// Drop forgets what is known about the person in the business, so the next
// Agent asks Chatwoot. For a caller whose request Chatwoot answered with 401.
func (s *Service) Drop(person, account int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.agents, membership{person, account})
}

// Removed is called after a person was disabled or lost a business. It does
// not wait for Chatwoot: Run takes them out there, now and until it works.
func (s *Service) Removed(person int64) {
	s.mu.Lock()
	for key := range s.agents {
		if key.person == person {
			delete(s.agents, key)
		}
	}
	s.mu.Unlock()
	select {
	case s.wakeup() <- struct{}{}:
	default: // a round is already waiting to start
	}
}

// Run removes people from Chatwoot when Removed is called and every minute,
// which also finds what an earlier process left undone.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.removeDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wakeup():
		}
	}
}

func (s *Service) known(key membership) (Agent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.agents[key]
	if !ok || !s.now().Before(c.until) {
		return Agent{}, false
	}
	return c.agent, true
}

func (s *Service) keep(key membership, a Agent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agents == nil {
		s.agents = map[membership]cached{}
	}
	s.agents[key] = cached{a, s.now().Add(checkEvery)}
}

// release must work when the request was cancelled too, or the next one waits
// for the lease to run out.
func (s *Service) release(ctx context.Context, c claim) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit)
	defer cancel()
	if err := s.Store.release(ctx, c); err != nil {
		s.Logger.Warn("identity: lease not released", "error", err)
	}
}

func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(busyWait):
		return nil
	}
}

// setUp brings Chatwoot in line with Pronto. Every step may be repeated, so an
// attempt that failed half-way is finished by the next one.
func (s *Service) setUp(ctx context.Context, c claim, p people.Person, account int64) (Agent, error) {
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = unnamed
	}
	userID, client, err := s.user(ctx, c, name)
	if err != nil {
		return Agent{}, err
	}
	// Set every time: a role raised by hand in Chatwoot is lowered again.
	if err := s.Platform.SetRole(ctx, account, userID, chatwoot.RoleAgent); err != nil {
		return Agent{}, businessError(err)
	}
	// Joining a business turns on an email for every assigned chat, and mail to
	// an address that cannot receive any harms the sender's reputation.
	if err := client.MuteNotifications(ctx, account); err != nil {
		return Agent{}, chatwootError(err)
	}
	if err := s.joinInboxes(ctx, account, userID, client); err != nil {
		return Agent{}, err
	}
	return Agent{AccountID: account, UserID: userID, Client: client}, nil
}

// user returns the claimed Chatwoot user, made now if there is none.
func (s *Service) user(ctx context.Context, c claim, name string) (int64, *chatwoot.Client, error) {
	id := c.userID
	var u chatwoot.PlatformUser
	var token string
	var err error
	if id != 0 {
		u, token, err = s.Platform.UserToken(ctx, id)
	}
	if id == 0 || status(err) == http.StatusNotFound { // or deleted in Chatwoot
		// The same address again gives the user an earlier try made, if any.
		made, err := s.Platform.CreateUser(ctx, c.address, name, newPassword())
		if err != nil {
			return 0, nil, chatwootError(err)
		}
		if err := isOurs(made, c); err != nil {
			return 0, nil, err
		}
		id = made.ID
		if err := s.Store.setUser(ctx, c, id); err != nil {
			return 0, nil, err
		}
		u, token, err = s.Platform.UserToken(ctx, id)
		if err != nil {
			return 0, nil, chatwootError(err)
		}
	} else if err != nil {
		return 0, nil, chatwootError(err)
	}
	if err := isOurs(u, c); err != nil {
		return 0, nil, err
	}
	if u.Name != name {
		if err := s.Platform.RenameUser(ctx, id, name); err != nil {
			return 0, nil, chatwootError(err)
		}
	}
	return id, s.Platform.As(token), nil
}

// isOurs refuses a Chatwoot user with another address. After one of the two
// databases was restored or copied, a stored id can be somebody else.
func isOurs(u chatwoot.PlatformUser, c claim) error {
	if !strings.EqualFold(u.Email, c.address) {
		return fmt.Errorf("%w (chatwoot user %d is not the one Pronto made)", ErrRefused, u.ID)
	}
	return nil
}

// joinInboxes makes the person a member of every inbox of the business. Only
// an administrator may, so the business's service user is one for as long as
// this takes. It is not left one: Chatwoot addresses an administrators' alert
// to all of them in one email, and an address that cannot receive mail could
// stop it for the real ones.
func (s *Service) joinInboxes(ctx context.Context, account, userID int64, person *chatwoot.Client) error {
	c, err := s.Store.claimService(ctx, account, newAddress())
	for errors.Is(err, errBusy) {
		if pause(ctx) != nil {
			return fmt.Errorf("%w (%w)", ErrUnavailable, errBusy)
		}
		c, err = s.Store.claimService(ctx, account, newAddress())
	}
	if err != nil {
		return err
	}
	defer s.release(ctx, c)
	serviceID, service, err := s.user(ctx, c, serviceName)
	if err != nil {
		return err
	}
	// Before the first call: one that failed for us may still have worked.
	defer s.lower(ctx, account, serviceID)
	if err := s.Platform.SetRole(ctx, account, serviceID, chatwoot.RoleAdministrator); err != nil {
		return businessError(err)
	}
	if err := service.MuteNotifications(ctx, account); err != nil {
		return chatwootError(err)
	}
	all, err := service.Inboxes(ctx, account)
	if err != nil {
		return chatwootError(err)
	}
	joined, err := person.Inboxes(ctx, account)
	if err != nil {
		return chatwootError(err)
	}
	for _, inbox := range all {
		if slices.Contains(joined, inbox) {
			continue
		}
		if err := service.AddInboxMember(ctx, account, inbox, userID); err != nil {
			return chatwootError(err)
		}
	}
	return nil
}

// lower makes the service user an agent, who sees no inbox at all. If that
// fails the next set-up in the business does it.
func (s *Service) lower(ctx context.Context, account, serviceID int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit)
	defer cancel()
	if err := s.Platform.SetRole(ctx, account, serviceID, chatwoot.RoleAgent); err != nil {
		s.Logger.Warn("identity: service user is still an administrator", "account_id", account, "chatwoot_user_id", serviceID, "error", err)
	}
}

func (s *Service) removeDue(ctx context.Context) {
	due, err := s.Store.due(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Logger.Error("identity: removals not read", "error", err)
		}
		return
	}
	for _, m := range due {
		if ctx.Err() != nil {
			return
		}
		s.remove(ctx, m)
	}
}

// remove takes one person out of one business in Chatwoot.
func (s *Service) remove(ctx context.Context, m membership) {
	ctx, cancel := context.WithTimeout(ctx, workLimit)
	defer cancel()
	c, err := s.Store.claimRemoval(ctx, m)
	for errors.Is(err, errBusy) && pause(ctx) == nil {
		c, err = s.Store.claimRemoval(ctx, m)
	}
	if errors.Is(err, errNotDue) {
		return
	}
	log := s.Logger.With("user_id", m.person, "account_id", m.account)
	if err != nil {
		log.Warn("identity: removal from Chatwoot not started, will try again", "error", err)
		return
	}
	defer s.release(ctx, c)
	s.Drop(m.person, m.account)
	if err := s.leave(ctx, c, m.account); err != nil {
		log.Warn("identity: not removed from Chatwoot, will try again", "error", err)
		// The try may have used up its time.
		later, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit)
		defer cancel()
		if err := s.Store.removeLater(later, m); err != nil {
			log.Error("identity: removal not put off", "error", err)
		}
		return
	}
	if err := s.Store.removed(ctx, m); err != nil {
		log.Error("identity: removal not recorded, will be repeated", "error", err)
		return
	}
	log.Info("identity: removed from Chatwoot")
}

func (s *Service) leave(ctx context.Context, c claim, account int64) error {
	if c.userID == 0 {
		return nil // never got as far as joining
	}
	// Whose id it is comes first: taking a stranger out would be worse.
	u, _, err := s.Platform.UserToken(ctx, c.userID)
	if status(err) == http.StatusNotFound {
		return nil // deleted in Chatwoot
	}
	if err != nil {
		return err
	}
	if err := isOurs(u, c); err != nil {
		return err
	}
	return s.Platform.RemoveFromAccount(ctx, account, c.userID)
}

func status(err error) int {
	var refused *chatwoot.APIError
	if errors.As(err, &refused) {
		return refused.Status
	}
	return 0
}

// chatwootError says whether trying again can help.
func chatwootError(err error) error {
	code := status(err)
	if code == 0 || code >= 500 || code == http.StatusTooManyRequests {
		return fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	return fmt.Errorf("%w (%w)", ErrRefused, err)
}

// businessError is chatwootError for a call about the business itself.
func businessError(err error) error {
	if chatwoot.NotPermissible(err) || status(err) == http.StatusNotFound {
		return fmt.Errorf("%w (%w)", ErrNotConnected, err)
	}
	return chatwootError(err)
}

// newAddress is random, so it says nothing about the person and cannot be the
// address of somebody who is in Chatwoot already.
func newAddress() string { return "pronto-" + strings.ToLower(rand.Text()) + "@inbox.invalid" }

// newPassword has one of each kind of character Chatwoot asks for.
func newPassword() string { return "Aa1!" + rand.Text() }
