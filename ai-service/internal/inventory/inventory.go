// Package inventory keeps each business's collections, items and prices
// (schema v29): what staff keep up to date and the bot quotes from. It serves
// any business that sells one-of-a-kind units with a price and availability
// (land plots, houses, condo units, used cars, machines, rental spaces); each
// collection's kind and labels name things in the business's own words.
// Stock counts and date bookings are not part of it.
//
// Rules this package enforces, so no page or tool can skip them:
//   - every read and write takes the business's account id and touches only
//     that business's rows; another business's id is ErrNotFound and changes
//     nothing;
//   - a status change takes effect at once and is kept in inventory_events;
//   - a price changes only through a proposal confirmed by a different
//     person than the one who proposed it (ErrOwnProposal), and only while
//     the item still has the price the proposal was made against (ErrStale);
//   - only the person who proposed a price may withdraw it (ErrNotYours);
//   - prices are whole baht.
//
// Design: "Pronto Inbox + Plots & Prices", stage 1, made generic on
// 2026-12-11. Contract: inventory.contract.md. Issue: DEV-Johnstocker/chatwoot#1
package inventory

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// Errors callers tell apart.
var (
	ErrNotFound     = errors.New("inventory: not found")
	ErrInvalid      = errors.New("inventory: invalid value")
	ErrDuplicate    = errors.New("inventory: already exists")
	ErrNoPerson     = errors.New("inventory: a price change needs a named person, not the shared admin password")
	ErrOwnProposal  = errors.New("inventory: a price change must be confirmed by someone other than the person who proposed it")
	ErrNotYours     = errors.New("inventory: only the person who proposed a price change can withdraw it")
	ErrOpenProposal = errors.New("inventory: this item already has a price change waiting")
	ErrDecided      = errors.New("inventory: this price change was already decided")
	ErrStale        = errors.New("inventory: the price changed since this proposal was made")
)

// Status of an item.
type Status string

// Statuses, in page order.
const (
	StatusAvailable  Status = "available"
	StatusReserved   Status = "reserved"
	StatusSold       Status = "sold"
	StatusNotForSale Status = "not_for_sale"
)

// Statuses lists every status in page order.
var Statuses = []Status{StatusAvailable, StatusReserved, StatusSold, StatusNotForSale}

// ParseStatus accepts only the exact stored names.
func ParseStatus(s string) (Status, error) {
	for _, st := range Statuses {
		if string(st) == s {
			return st, nil
		}
	}
	return "", fmt.Errorf("%w: status %q", ErrInvalid, s)
}

// ProposalStatus is where a price change stands.
type ProposalStatus string

// Proposal statuses.
const (
	ProposalPending   ProposalStatus = "pending"
	ProposalConfirmed ProposalStatus = "confirmed"
	ProposalRejected  ProposalStatus = "rejected"
	ProposalStale     ProposalStatus = "stale"
)

// EventKind is what a history row records.
type EventKind string

// Event kinds.
const (
	EventAdded  EventKind = "added"
	EventStatus EventKind = "status"
	EventPrice  EventKind = "price"
)

// Limits, matching schema v29's checks.
const (
	maxName       = 200
	maxLocation   = 500
	maxLabel      = 30
	maxCode       = 50
	maxGroup      = 50
	maxNote       = 500
	maxActor      = 320
	minSize       = 0.01 // NUMERIC(12,2) keeps two decimals
	maxSize       = 1e9
	MaxDetails    = 20
	MaxDetailName = 40
	MaxDetailText = 200
)

// Collection is one group of a business's items: a land project, a car
// branch, a condo building.
type Collection struct {
	ID         int64
	AccountID  int64
	Name       string
	Location   string
	Kind       Kind
	ItemLabel  string // the business's word for an item; "" uses the kind's
	GroupLabel string // the business's word for a group; "" uses the kind's
	SizeUnit   Unit   // "" means items have no size
}

// Detail is one extra fact about an item, from an extra column of the file.
type Detail struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Item is one unit for sale.
type Item struct {
	ID           int64
	AccountID    int64
	CollectionID int64
	Code         string
	Group        string
	Size         float64 // in the collection's unit; 0 = no size
	PriceBaht    int64   // confirmed price
	Status       Status
	Details      []Detail
	Version      int
	UpdatedBy    string
	UpdatedAt    time.Time
}

// PricePerUnit is the price per size unit, rounded to whole baht; 0 without
// a size.
func (it Item) PricePerUnit() int64 {
	if it.Size <= 0 {
		return 0
	}
	return int64(math.Round(float64(it.PriceBaht) / it.Size))
}

// Proposal is a proposed price change.
type Proposal struct {
	ID         int64
	AccountID  int64
	ItemID     int64
	ItemCode   string
	OldPrice   int64
	NewPrice   int64
	Note       string
	ProposedBy string
	ProposedAt time.Time
	Status     ProposalStatus
	DecidedBy  string
	DecidedAt  time.Time
}

// Event is one change in an item's history.
type Event struct {
	Kind  EventKind
	Old   string
	New   string
	Actor string
	At    time.Time
}

// Quote is an item and price a conversation was given.
type Quote struct {
	ItemID    int64
	Code      string
	Group     string
	PriceBaht int64
	QuotedBy  string
	QuotedAt  time.Time
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
}

func checkLen(field, v string, min, max int) error {
	if n := utf8.RuneCountInString(v); n < min || n > max {
		return invalid("%s must be %d to %d characters", field, min, max)
	}
	return nil
}

// checkActor requires a named person: the two-person rule compares names.
func checkActor(actor string) error {
	return checkLen("who", strings.TrimSpace(actor), 1, maxActor)
}

// SharedActor is the name /admin records for the shared admin password. It
// is not a person, so it can neither propose nor confirm a price change.
const SharedActor = "admin password"

// checkPerson is checkActor for price changes: the two-person rule needs
// two named people.
func checkPerson(actor string) error {
	if isShared(actor) {
		return ErrNoPerson
	}
	return checkActor(actor)
}

func isShared(actor string) bool {
	return strings.EqualFold(strings.TrimSpace(actor), SharedActor)
}

// cleanCollection trims and checks a collection before it is saved.
func cleanCollection(c Collection) (Collection, error) {
	c.Name = strings.TrimSpace(c.Name)
	c.Location = strings.TrimSpace(c.Location)
	c.ItemLabel = strings.TrimSpace(c.ItemLabel)
	c.GroupLabel = strings.TrimSpace(c.GroupLabel)
	if c.Kind == "" {
		c.Kind = KindOther
	}
	if err := checkLen("name", c.Name, 1, maxName); err != nil {
		return c, err
	}
	if err := checkLen("location", c.Location, 0, maxLocation); err != nil {
		return c, err
	}
	if err := checkLen("item word", c.ItemLabel, 0, maxLabel); err != nil {
		return c, err
	}
	if err := checkLen("group word", c.GroupLabel, 0, maxLabel); err != nil {
		return c, err
	}
	if _, err := ParseKind(string(c.Kind)); err != nil {
		return c, err
	}
	if _, err := ParseUnit(string(c.SizeUnit)); err != nil {
		return c, err
	}
	return c, nil
}

// validateItem checks an item; sized says whether its collection has a size
// unit (then a size is required, otherwise none is allowed).
func validateItem(it Item, sized bool) error {
	if it.CollectionID <= 0 {
		return invalid("item needs a collection")
	}
	if err := checkLen("code", strings.TrimSpace(it.Code), 1, maxCode); err != nil {
		return err
	}
	if err := checkLen("group", it.Group, 0, maxGroup); err != nil {
		return err
	}
	switch {
	case sized && (!(it.Size >= minSize) || it.Size >= maxSize):
		return invalid("size must be a number above 0")
	case !sized && it.Size != 0:
		return invalid("this collection has no size unit")
	}
	if it.PriceBaht < 0 {
		return invalid("price must not be negative")
	}
	if err := validateDetails(it.Details); err != nil {
		return err
	}
	_, err := ParseStatus(string(it.Status))
	return err
}

func validateDetails(ds []Detail) error {
	if len(ds) > MaxDetails {
		return invalid("at most %d details", MaxDetails)
	}
	for _, d := range ds {
		if err := checkLen("detail name", d.Name, 1, MaxDetailName); err != nil {
			return err
		}
		if err := checkLen("detail", d.Value, 1, MaxDetailText); err != nil {
			return err
		}
	}
	return nil
}
