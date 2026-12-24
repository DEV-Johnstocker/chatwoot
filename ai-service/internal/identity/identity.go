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
	"maps"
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
	// Inboxes lists the inboxes that people answer in; it may refuse with
	// ErrNotConnected. Without it only somebody in no inbox at all is added.
	Inboxes func(ctx context.Context, account int64) ([]int64, error)
	Now     func() time.Time // nil: time.Now

	once sync.Once
	wake chan struct{}

	mu     sync.Mutex
	agents map[membership]cached
	denied map[int64]int // by business: lowerings refused for good, one after the other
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
		} else if errors.Is(err, ErrRefused) {
			// Waiting does not help: deploy/README.md says how to repair it.
			s.Logger.Error("identity: Chatwoot user could not be set up", "user_id", p.ID, "account_id", account, "error", err)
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

// Run removes people from Chatwoot when Removed is called and every minute. It
// also finishes what an earlier process left undone.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		s.round(ctx)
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
		delete(s.agents, key)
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
	u, token, err := s.user(ctx, c, name)
	if err != nil {
		return Agent{}, err
	}
	userID, client := u.ID, s.Platform.As(token)
	if u.Name != name {
		if err := s.Platform.RenameUser(ctx, userID, name); err != nil {
			return Agent{}, chatwootError(err)
		}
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

// user returns the claimed Chatwoot user and its token. The address decides who
// it is: after one of the two databases was restored or copied, the stored id
// can be somebody else's, or nobody's. The user is then looked up by address,
// and made if there is none; the name is only for that.
func (s *Service) user(ctx context.Context, c claim, name string) (chatwoot.PlatformUser, string, error) {
	if c.userID != 0 {
		u, token, err := s.Platform.UserToken(ctx, c.userID)
		if err == nil && isOurs(u, c) == nil {
			return u, token, nil
		}
		if err != nil && !chatwoot.NotFound(err) && !chatwoot.NotPermissible(err) {
			return u, "", chatwootError(err)
		}
	}
	made, err := s.Platform.CreateUser(ctx, c.address, name, newPassword())
	if err != nil {
		return made, "", chatwootError(err)
	}
	if err := isOurs(made, c); err != nil {
		return made, "", err
	}
	if err := s.Store.setUser(ctx, c, made.ID); err != nil {
		return made, "", err
	}
	u, token, err := s.Platform.UserToken(ctx, made.ID)
	if err != nil {
		return u, "", chatwootError(err)
	}
	return u, token, isOurs(u, c)
}

// isOurs refuses a Chatwoot user with another address.
func isOurs(u chatwoot.PlatformUser, c claim) error {
	if !strings.EqualFold(u.Email, c.address) {
		return fmt.Errorf("%w (chatwoot user %d is not the one Pronto made)", ErrRefused, u.ID)
	}
	return nil
}

// joinInboxes makes the person a member of every inbox of the business. Only
// an administrator may, so if one is missing the business's service user is one
// for as long as this takes. It is not left one: Chatwoot addresses an
// administrators' alert to all of them in one email, and an address that cannot
// receive mail could stop it for the real ones.
func (s *Service) joinInboxes(ctx context.Context, account, userID int64, person *chatwoot.Client) error {
	joined, err := person.Inboxes(ctx, account)
	if err != nil {
		return chatwootError(err)
	}
	missing, err := s.missing(ctx, account, joined)
	if err != nil || !missing {
		return err
	}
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
	u, token, err := s.user(ctx, c, serviceName)
	if err != nil {
		return err
	}
	// Noted before it is done, so that Run lowers it if we cannot.
	if err := s.Store.toLower(ctx, c, 0); err != nil {
		return err
	}
	// The first call too: one that failed for us may still work, even later.
	err = s.Platform.SetRole(ctx, account, u.ID, chatwoot.RoleAdministrator)
	defer s.lower(ctx, c, account, u.ID, err == nil)
	if err != nil {
		return businessError(err)
	}
	service := s.Platform.As(token)
	if err := service.MuteNotifications(ctx, account); err != nil {
		return chatwootError(err)
	}
	all, err := service.Inboxes(ctx, account)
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

// missing reports whether the person, who is in the joined inboxes, is not in
// one that people answer in.
func (s *Service) missing(ctx context.Context, account int64, joined []int64) (bool, error) {
	if s.Inboxes == nil {
		return len(joined) == 0, nil
	}
	all, err := s.Inboxes(ctx, account)
	if errors.Is(err, ErrNotConnected) {
		return false, err
	}
	if err != nil {
		return false, fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	return slices.ContainsFunc(all, func(id int64) bool { return !slices.Contains(joined, id) }), nil
}

// lower makes the service user an agent, who sees no inbox at all. If that
// fails Run does it. It also does it again when the raise got no clear answer:
// that call may still take effect. The same goes for a raise before this one,
// whose repeat was still to come when this work began.
func (s *Service) lower(ctx context.Context, c claim, account, serviceID int64, answered bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit)
	defer cancel()
	log := s.Logger.With("account_id", account, "chatwoot_user_id", serviceID)
	if err := s.Platform.SetRole(ctx, account, serviceID, chatwoot.RoleAgent); err != nil {
		log.Warn("identity: service user is still an administrator, will try again", "error", err)
		return
	}
	var err error
	if answered && !c.toLower {
		err = s.Store.lowered(ctx, c)
	} else {
		err = s.Store.toLower(ctx, c, settle)
	}
	if err != nil {
		log.Warn("identity: lowering not recorded, will be repeated", "error", err)
	}
}

// lowerDue lowers service users that were left administrators.
func (s *Service) lowerDue(ctx context.Context) {
	accounts, err := s.Store.raised(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.Logger.Error("identity: service users to lower not read", "error", err)
		}
		return
	}
	for _, account := range accounts {
		if ctx.Err() != nil {
			return
		}
		s.lowerLeft(ctx, account)
	}
}

func (s *Service) lowerLeft(ctx context.Context, account int64) {
	ctx, cancel := context.WithTimeout(ctx, workLimit)
	defer cancel()
	log := s.Logger.With("account_id", account)
	c, err := s.Store.claimRaised(ctx, account)
	if errors.Is(err, errNotDue) {
		return
	}
	if err != nil {
		log.Error("identity: service user not lowered", "error", err)
		return
	}
	defer s.release(ctx, c)
	u, _, err := s.user(ctx, c, serviceName)
	if err == nil {
		err = s.Platform.SetRole(ctx, account, u.ID, chatwoot.RoleAgent)
	}
	later, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit) // the try may have used up its time
	defer cancel()
	if err != nil && !chatwoot.NotFound(err) { // not found: the business was deleted
		wait := s.lowerAgainIn(account, errors.Is(chatwootError(err), ErrRefused))
		log.Error("identity: service user is still an administrator, will try again", "error", err, "again_in", wait.String())
		if err := s.Store.toLower(later, c, wait); err != nil {
			log.Error("identity: lowering not put off", "error", err)
		}
		return
	}
	s.lowerAgainIn(account, false)
	if err := s.Store.lowered(later, c); err != nil {
		log.Error("identity: lowering not recorded, will be repeated", "error", err)
	}
}

// lowerAgainIn is how long to wait after a lowering that failed: settle, and
// twice as long each time while Chatwoot refuses for good, up to an hour. That
// needs a repair by hand (deploy/README.md), which asking often does not
// hasten. The count is in memory: after a restart it starts again.
func (s *Service) lowerAgainIn(account int64, refused bool) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !refused {
		delete(s.denied, account)
		return settle
	}
	if s.denied == nil {
		s.denied = map[int64]int{}
	}
	wait := min(settle<<min(s.denied[account], 4), time.Hour)
	s.denied[account]++
	return wait
}

func (s *Service) round(ctx context.Context) {
	s.forget()
	s.removeDue(ctx)
	s.lowerDue(ctx)
}

// forget drops tokens nobody has used for a while.
func (s *Service) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	maps.DeleteFunc(s.agents, func(_ membership, c cached) bool { return !now.Before(c.until) })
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
		s.putOff(ctx, m, log)
		return
	}
	defer s.release(ctx, c)
	s.Drop(m.person, m.account)
	if err := s.leave(ctx, c, m.account); err != nil {
		level := slog.LevelWarn
		if errors.Is(err, ErrRefused) { // needs a repair: deploy/README.md
			level = slog.LevelError
		}
		log.Log(ctx, level, "identity: not removed from Chatwoot, will try again", "error", err)
		s.putOff(ctx, m, log)
		return
	}
	if err := s.Store.removed(ctx, m); err != nil {
		log.Error("identity: removal not recorded, will be repeated", "error", err)
		return
	}
	log.Info("identity: removed from Chatwoot")
}

// putOff leaves the next try to the others in line. This one may have used up
// its time, so the write gets its own.
func (s *Service) putOff(ctx context.Context, m membership, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lowerLimit)
	defer cancel()
	if err := s.Store.removeLater(ctx, m); err != nil {
		log.Error("identity: removal not put off", "error", err)
	}
}

// leave succeeds only for a user confirmed to be the person's own: taking out a
// stranger, or nobody, would leave the person in. That can mean making the user
// again, which then is in no business.
func (s *Service) leave(ctx context.Context, c claim, account int64) error {
	u, _, err := s.user(ctx, c, unnamed)
	if err != nil {
		return err
	}
	err = s.Platform.RemoveFromAccount(ctx, account, u.ID)
	if err == nil || chatwoot.NotFound(err) { // not found: the business was deleted
		return nil
	}
	return chatwootError(err)
}

func status(err error) int {
	var refused *chatwoot.APIError
	if errors.As(err, &refused) {
		return refused.Status
	}
	return 0
}

// chatwootError says whether trying again can help. A 404 that is not
// Chatwoot's own comes from the proxy in front while it restarts.
func chatwootError(err error) error {
	code := status(err)
	if code == 0 || code >= 500 || code == http.StatusTooManyRequests || (code == http.StatusNotFound && !chatwoot.NotFound(err)) {
		return fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	return fmt.Errorf("%w (%w)", ErrRefused, err)
}

// businessError is chatwootError for a call about the business itself.
func businessError(err error) error {
	if chatwoot.NotPermissible(err) || chatwoot.NotFound(err) {
		return fmt.Errorf("%w (%w)", ErrNotConnected, err)
	}
	return chatwootError(err)
}

// newAddress is random, so it says nothing about the person and cannot be the
// address of somebody who is in Chatwoot already.
func newAddress() string { return "pronto-" + strings.ToLower(rand.Text()) + "@inbox.invalid" }

// newPassword has one of each kind of character Chatwoot asks for.
func newPassword() string { return "Aa1!" + rand.Text() }
