// The Team page: who can sign in to a business, and inviting and removing
// them. It is for the Pronto team, on /admin only, and works on the business
// selected there. The rules about people are the Store's (internal/people);
// this page adds that nobody acts on their own sign-in.
//
// An invitation link lets whoever holds it set the password, so it goes into
// one response (no-store) and nowhere else. The change history stores a person
// as id and role, never as email or name; the pages that show it to the team
// look the email up (teamSummary).
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// teamRole is a role as the page words it, and what it lets a person do today.
type teamRole struct {
	Value       people.Role
	Label, Does string
}

// teamRoles is in the order of the form; the first is its default.
var teamRoles = []teamRole{
	{people.RoleStaff, "Client staff", "Changes item status, proposes prices"},
	{people.RoleOwner, "Client owner", "Sees inventory, confirms price changes"},
	{people.RoleTeam, "Pronto team", "Everything, in every business"},
}

func roleOf(role people.Role) teamRole {
	i := slices.IndexFunc(teamRoles, func(t teamRole) bool { return t.Value == role })
	if i < 0 {
		return teamRole{Value: role, Label: string(role)}
	}
	return teamRoles[i]
}

type teamData struct {
	AccountID int64
	Rows      []teamRow
	Roles     []option
	Email     string // as typed, after a refusal
	Error     string
	Done      string // which success message
	// Link is an invitation to hand over; MailFailed says why, when email
	// is set up.
	Link       string
	MailFailed bool
	// CanInvite shows the invitation form; SignInHint says why it is not
	// there. Neither when the list was not read.
	CanInvite, SignInHint bool
}

type teamRow struct {
	ID                   int64
	Name, Email          string
	Role, Does, LastSeen string
	You                  bool
	Invited, Expired     bool // no password yet; and no invitation that works
	// Which actions apply.
	Resend, Remove, Disable, CodeLost bool
}

// isSelf reports whether p is who is using the page: a person signed in as
// themselves, or an owner verified by Cloudflare Access with the same email.
func isSelf(r *http.Request, p people.Person) bool {
	return strings.EqualFold(actor(r), p.Email)
}

// The shared password names nobody: with it one could invite two people and
// act as both, past the rule that nobody confirms their own price proposal. So
// it only makes the first Pronto team person, and sends that person's
// invitation again until they have signed up. Named people are not limited.

// teamOf is the Pronto team people on a business's list, which has them all.
func teamOf(list []people.Person) []people.Person {
	return slices.DeleteFunc(slices.Clone(list), func(p people.Person) bool { return p.Role != people.RoleTeam })
}

// sharedMayInvite reports whether the shared password may still invite.
func sharedMayInvite(list []people.Person) bool { return len(teamOf(list)) == 0 }

// sharedMayResend reports whether the shared password may send p's invitation
// again: p is the one Pronto team person, and has no password yet.
func sharedMayResend(list []people.Person, p people.Person) bool {
	team := teamOf(list)
	return len(team) == 1 && team[0].ID == p.ID && !team[0].Active
}

// sharedRefused reports whether the shared password may not send this form.
func (h *Handler) sharedRefused(r *http.Request, acct int64, action string) (bool, error) {
	list, err := h.People.Store.List(r.Context(), acct)
	if err != nil {
		return false, err
	}
	if action == "invite" {
		return people.Role(r.PostForm.Get("role")) != people.RoleTeam || !sharedMayInvite(list), nil
	}
	named := r.PostForm.Get("person")
	return !slices.ContainsFunc(list, func(p people.Person) bool {
		return strconv.FormatInt(p.ID, 10) == named && sharedMayResend(list, p)
	}), nil
}

// hasAddress reports whether a link for the role would lead somewhere: the
// client address is optional.
func (h *Handler) hasAddress(role people.Role) bool {
	return role == people.RoleTeam || h.People.AppURL != ""
}

const (
	signInToInvite  = "Sign in as yourself to invite people."
	noClientAddress = "The client address is not set up yet."
)

func (h *Handler) showTeam(w http.ResponseWriter, r *http.Request) {
	data := teamData{AccountID: currentAccount(r), Done: r.URL.Query().Get("done")}
	h.renderTeam(w, r, http.StatusOK, data, people.RoleStaff)
}

// renderTeam fills the list and the role choice, and shows the page.
func (h *Handler) renderTeam(w http.ResponseWriter, r *http.Request, status int, data teamData, chosen people.Role) {
	lang := langOf(r)
	shared := actor(r) == sharedActor
	for _, role := range teamRoles {
		if h.hasAddress(role.Value) && (!shared || role.Value == people.RoleTeam) {
			data.Roles = append(data.Roles, option{Value: string(role.Value), Label: tr(lang, role.Label), Selected: role.Value == chosen})
		}
	}
	list, err := h.People.Store.List(r.Context(), data.AccountID)
	if err != nil {
		h.Logger.Error("admin: team not read", "account_id", data.AccountID, "error", err)
		status, data.Error = http.StatusInternalServerError, tr(lang, "Something went wrong. Try again in a moment.")
	}
	data.CanInvite = err == nil && (!shared || sharedMayInvite(list))
	data.SignInHint = err == nil && !data.CanInvite
	for _, p := range list {
		role := roleOf(p.Role)
		row := teamRow{ID: p.ID, Name: p.Name, Email: p.Email, Role: tr(lang, role.Label), Does: tr(lang, role.Does),
			LastSeen: tr(lang, "Never"), You: isSelf(r, p), Invited: !p.Active, Expired: p.InviteExpired,
			Resend: !p.Active && h.hasAddress(p.Role) && (!shared || sharedMayResend(list, p)),
			Remove: p.Role != people.RoleTeam, Disable: !isSelf(r, p), CodeLost: p.HasCode && !isSelf(r, p)}
		if !p.LastSeen.IsZero() {
			row.LastSeen = h.stampIn(lang, p.LastSeen)
		}
		data.Rows = append(data.Rows, row)
	}
	h.renderPage(w, r, status, "team.html", data)
}

// submitTeam handles the invitation form and every button in the list.
func (h *Handler) submitTeam(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSignInForm)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	acct, ok := formAccount(r.PostForm.Get("account"))
	if !ok {
		http.Error(w, "account must be a positive number", http.StatusBadRequest)
		return
	}
	action := r.PostForm.Get("action")
	if actor(r) == sharedActor && (action == "invite" || action == "resend") {
		// Held until the invitation is stored, so two requests sent together
		// cannot both find no team person.
		h.firstTeam.Lock()
		defer h.firstTeam.Unlock()
		refused, err := h.sharedRefused(r, acct, action)
		if err != nil {
			h.teamFailed(w, r, acct, err)
			return
		}
		if refused {
			h.teamRefused(w, r, http.StatusForbidden, acct, signInToInvite)
			return
		}
	}
	switch action {
	case "invite":
		h.teamInvite(w, r, acct)
	case "resend", "remove", "disable", "reset_code":
		h.teamRowAction(w, r, acct, action)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// teamRefused shows the page again with why, keeping what was typed.
func (h *Handler) teamRefused(w http.ResponseWriter, r *http.Request, status int, acct int64, why string) {
	role := people.Role(r.PostForm.Get("role"))
	if role == "" {
		role = people.RoleStaff
	}
	data := teamData{AccountID: acct, Email: r.PostForm.Get("email"), Error: tr(langOf(r), why)}
	h.renderTeam(w, r, status, data, role)
}

// teamFailed words what the people package refused.
func (h *Handler) teamFailed(w http.ResponseWriter, r *http.Request, acct int64, err error) {
	switch {
	case errors.Is(err, people.ErrInvalid):
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, "Check the email address.")
	case errors.Is(err, people.ErrRoleConflict):
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, "This person already has another role. Each email has one role.")
	case errors.Is(err, people.ErrLastTeam):
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, "This is the last active Pronto team person, so they cannot be disabled.")
	case errors.Is(err, people.ErrHasPassword):
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, hasPassword)
	case errors.Is(err, people.ErrNotFound):
		http.NotFound(w, r)
	default:
		h.Logger.Error("admin: team change failed", "account_id", acct, "action", r.PostForm.Get("action"), "error", err)
		h.teamRefused(w, r, http.StatusInternalServerError, acct, "Something went wrong. Try again in a moment.")
	}
}

// teamRecord writes the history row. A team person belongs to no business, so
// their row has no account: it shows on Home's recent list only, not on a
// business's History page.
func (h *Handler) teamRecord(r *http.Request, acct int64, action string, id int64, role people.Role) {
	if role == people.RoleTeam {
		acct = 0
	}
	h.record(r, acct, action, fmt.Sprintf("person %d, %s", id, role), nil)
}

// teamActions are the history actions whose summary teamRecord wrote.
var teamActions = []string{"person invited", "invitation resent", "person removed", "person disabled", "sign-in code reset"}

// teamRecordOf reads a summary teamRecord wrote.
func teamRecordOf(action, summary string) (id int64, role people.Role, ok bool) {
	if !slices.Contains(teamActions, action) {
		return 0, "", false
	}
	rest, found := strings.CutPrefix(summary, "person ")
	num, name, split := strings.Cut(rest, ", ")
	id, err := strconv.ParseInt(num, 10, 64)
	return id, people.Role(name), found && split && err == nil
}

// teamEmails looks up whom the Team page's history rows are about. Without an
// answer the rows keep the number.
func (h *Handler) teamEmails(ctx context.Context, acct int64, ids []int64) map[int64]string {
	if h.People == nil || len(ids) == 0 {
		return nil
	}
	emails, err := h.People.Store.Emails(ctx, ids)
	if err != nil {
		h.Logger.Warn("history: people not read", "account_id", acct, "error", err)
	}
	return emails
}

// teamSummary is the summary as the team reads it: the email and the role in
// words, for the rows teamRecord wrote.
func teamSummary(lang, action, summary string, emails map[int64]string) string {
	id, role, ok := teamRecordOf(action, summary)
	if !ok || emails[id] == "" {
		return summary
	}
	return emails[id] + ", " + tr(lang, roleOf(role).Label)
}

func teamDone(w http.ResponseWriter, r *http.Request, acct int64, done string) {
	http.Redirect(w, r, "/admin/team?account="+strconv.FormatInt(acct, 10)+"&done="+done, http.StatusSeeOther)
}

func (h *Handler) teamInvite(w http.ResponseWriter, r *http.Request, acct int64) {
	role := people.Role(r.PostForm.Get("role"))
	if !slices.ContainsFunc(teamRoles, func(t teamRole) bool { return t.Value == role }) {
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, "Choose a role.")
		return
	}
	if !h.hasAddress(role) {
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, noClientAddress)
		return
	}
	res, err := h.People.Invite(r.Context(), r.PostForm.Get("email"), role, acct, actor(r))
	h.teamInvited(w, r, acct, "person invited", role, res, err)
}

// teamInvited records an invitation, then says how it reaches the person. One
// that failed after storing them is recorded too. A link to hand over is
// rendered here and not redirected to: it must not be in an address.
func (h *Handler) teamInvited(w http.ResponseWriter, r *http.Request, acct int64, action string, role people.Role, res people.InviteResult, err error) {
	if res.UserID != 0 {
		h.teamRecord(r, acct, action, res.UserID, role)
	}
	switch {
	case err != nil:
		h.teamFailed(w, r, acct, err)
	case res.Link != "":
		data := teamData{AccountID: acct, Link: res.Link, MailFailed: h.People.Mail != nil}
		h.renderTeam(w, r, http.StatusOK, data, people.RoleStaff)
	case res.Sent:
		teamDone(w, r, acct, "sent")
	case role == people.RoleTeam:
		teamDone(w, r, acct, "known")
	default:
		teamDone(w, r, acct, "added")
	}
}

// teamMember is the person a button names, only if this business's page lists
// them.
func (h *Handler) teamMember(ctx context.Context, acct int64, raw string) (people.Person, error) {
	list, err := h.People.Store.List(ctx, acct)
	if err != nil {
		return people.Person{}, err
	}
	for _, p := range list {
		if strconv.FormatInt(p.ID, 10) == raw {
			return p, nil
		}
	}
	return people.Person{}, people.ErrNotFound
}

const hasPassword = "This person already has a password."

// rowRefusal says why the action does not apply to p; "" when it does.
func (h *Handler) rowRefusal(r *http.Request, action string, p people.Person) string {
	switch {
	case action == "resend" && p.Active:
		return hasPassword
	case action == "resend" && !h.hasAddress(p.Role):
		return noClientAddress
	case action == "remove" && p.Role == people.RoleTeam:
		return "A Pronto team person can only be disabled."
	case (action == "disable" || action == "reset_code") && isSelf(r, p):
		return "You cannot do this to your own sign-in."
	case action == "disable" && r.PostForm.Get("confirm") != "yes":
		return "Confirm that you want to disable this person."
	case action == "reset_code" && !p.HasCode:
		return "This person has no code to reset."
	}
	return ""
}

func (h *Handler) teamRowAction(w http.ResponseWriter, r *http.Request, acct int64, action string) {
	p, err := h.teamMember(r.Context(), acct, r.PostForm.Get("person"))
	if err != nil {
		h.teamFailed(w, r, acct, err)
		return
	}
	if why := h.rowRefusal(r, action, p); why != "" {
		h.teamRefused(w, r, http.StatusUnprocessableEntity, acct, why)
		return
	}
	var done, event string
	switch action {
	case "resend":
		res, err := h.People.Resend(r.Context(), p.ID, acct, actor(r))
		h.teamInvited(w, r, acct, "invitation resent", p.Role, res, err)
		return
	case "remove":
		done, event, err = "removed", "person removed", h.People.Store.RemoveFromAccount(r.Context(), p.ID, acct)
	case "disable":
		done, event, err = "disabled", "person disabled", h.People.Store.Disable(r.Context(), p.ID)
	case "reset_code":
		done, event, err = "code", "sign-in code reset", h.People.Store.ClearCode(r.Context(), p.ID)
	}
	if err != nil {
		h.teamFailed(w, r, acct, err)
		return
	}
	if h.ChatUsers != nil && (action == "remove" || action == "disable") {
		h.ChatUsers.Removed(p.ID)
	}
	h.teamRecord(r, acct, event, p.ID, p.Role)
	teamDone(w, r, acct, done)
}
