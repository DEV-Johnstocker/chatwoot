// Package plots keeps each real-estate business's projects, plots and prices
// (schema v28): what staff keep up to date and the bot quotes from.
//
// Rules this package enforces, so no page or tool can skip them:
//   - every read and write takes the business's account id and touches only
//     that business's rows; another business's id is ErrNotFound and changes
//     nothing;
//   - a status change takes effect at once and is kept in plot_events;
//   - a price changes only through a proposal confirmed by a different
//     person than the one who proposed it (ErrOwnProposal), and only while
//     the plot still has the price the proposal was made against (ErrStale);
//   - prices are whole baht.
//
// Design: "Pronto Inbox + Plots & Prices", stage 1. Contract: plots.contract.md.
// Issue: DEV-Johnstocker/chatwoot#1
package plots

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
	ErrNotFound     = errors.New("plots: not found")
	ErrInvalid      = errors.New("plots: invalid value")
	ErrDuplicate    = errors.New("plots: already exists")
	ErrOwnProposal  = errors.New("plots: a price change must be confirmed by someone other than the person who proposed it")
	ErrOpenProposal = errors.New("plots: this plot already has a price change waiting")
	ErrDecided      = errors.New("plots: this price change was already decided")
	ErrStale        = errors.New("plots: the price changed since this proposal was made")
)

// Status of a plot.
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

// Limits, matching schema v28's checks.
const (
	maxName     = 200
	maxLocation = 500
	maxNumber   = 50
	maxPhase    = 50
	maxNote     = 500
	maxActor    = 320
)

// Project is one real-estate project of a business.
type Project struct {
	ID        int64
	AccountID int64
	Name      string
	Location  string
}

// Plot is one plot of a project.
type Plot struct {
	ID        int64
	AccountID int64
	ProjectID int64
	Number    string
	Phase     string
	SizeSqWah float64 // square wah (ตารางวา), up to two decimals
	PriceBaht int64   // confirmed price
	Status    Status
	Version   int
	UpdatedBy string
	UpdatedAt time.Time
}

// PricePerSqWah is the price per square wah, rounded to whole baht.
func (p Plot) PricePerSqWah() int64 {
	if p.SizeSqWah <= 0 {
		return 0
	}
	return int64(math.Round(float64(p.PriceBaht) / p.SizeSqWah))
}

// Proposal is a proposed price change.
type Proposal struct {
	ID         int64
	AccountID  int64
	PlotID     int64
	PlotNumber string
	OldPrice   int64
	NewPrice   int64
	Note       string
	ProposedBy string
	ProposedAt time.Time
	Status     ProposalStatus
	DecidedBy  string
	DecidedAt  time.Time
}

// Event is one change in a plot's history.
type Event struct {
	Kind  EventKind
	Old   string
	New   string
	Actor string
	At    time.Time
}

// Quote is a plot and price a conversation was given.
type Quote struct {
	PlotID    int64
	Number    string
	Phase     string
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

func validatePlot(p Plot) error {
	if p.ProjectID <= 0 {
		return invalid("plot needs a project")
	}
	if err := checkLen("plot number", strings.TrimSpace(p.Number), 1, maxNumber); err != nil {
		return err
	}
	if err := checkLen("phase", p.Phase, 0, maxPhase); err != nil {
		return err
	}
	if !(p.SizeSqWah > 0) || p.SizeSqWah >= 1e7 {
		return invalid("size must be above 0 square wah")
	}
	if p.PriceBaht < 0 {
		return invalid("price must not be negative")
	}
	_, err := ParseStatus(string(p.Status))
	return err
}
