// The address clients use. It is public and serves only what AppRoutes lists,
// to a client owner or client staff signed in as themselves: no shared
// password, no Cloudflare Access, no Pronto team session.
//
// It is also the line between businesses. The pages behind it are the same as
// the team's and take the business from the request, so scopeAccount checks
// every business a request names and fills in the person's own when it names
// none; the pages never reach their own defaults.
// Issue: DEV-Johnstocker/chatwoot#1
package admin

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/people"
)

// maxAppForm bounds a client's form: a status change of every item of a full
// list fits. Only the Inbox's reply box takes files (scopeUpload).
const maxAppForm = 64 << 10

// AppRoutes registers the client address on mux. People must be set. A path
// not listed here is 404, signed in or not.
func (h *Handler) AppRoutes(mux *http.ServeMux) {
	protect := http.NewCrossOriginProtection()
	person := func(next http.Handler) http.Handler {
		return secureHeaders(h.requirePerson(people.SideClient, protect.Handler(next)))
	}
	start := http.RedirectHandler(invPath, http.StatusSeeOther)
	mux.Handle("GET /{$}", person(start))
	mux.Handle("GET /admin", person(start))
	mux.Handle("POST /admin/theme", person(h.scopeAccount(h.setTheme)))
	mux.Handle("POST /admin/lang", person(h.scopeAccount(h.setLang)))
	mux.Handle("GET /admin/inventory", person(h.scopeAccount(h.showInventory)))
	mux.Handle("POST /admin/inventory", person(h.scopeAccount(h.submitInventory)))
	scoped := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, person(h.scopeAccount(f))) }
	h.inboxRoutes(scoped)
	h.inboxActRoutes(scoped, func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, person(h.scopeUpload(f))) })
	h.signInRoutes(mux, people.SideClient)
}

// clientOf is the client owner or staff member signed in; false for the team
// and for sign-ins that name no person.
func clientOf(r *http.Request) (people.Person, bool) {
	p, ok := personOf(r)
	return p, ok && p.Role != people.RoleTeam
}

// scopeAccount lets a request through only for a business the person may use.
// Every account value counts, in the address and in the form: one that is not
// theirs is 404, as if it did not exist. next then finds one account in both
// places, the first business when the request named none, and so never falls
// back to the admin_account cookie or to account 1. It reads the form, so it
// also bounds it and refuses anything but a plain one.
func (h *Handler) scopeAccount(next http.HandlerFunc) http.Handler {
	return h.scoped(readAppForm, next)
}

// scopeUpload is scopeAccount for a form with a file. It looks only at the
// address and leaves the body to next, which must take no business from it.
func (h *Handler) scopeUpload(next http.HandlerFunc) http.Handler {
	return h.scoped(readAddress, next)
}

func (h *Handler) scoped(read func(http.ResponseWriter, *http.Request) bool, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := personOf(r)
		if len(p.Accounts) == 0 {
			h.renderPage(w, r, http.StatusForbidden, signInTemplate, signInView{Step: "nobusiness", Email: p.Email, Back: invPath})
			return
		}
		if !read(w, r) {
			return
		}
		// Form holds the posted values and the address's, posted first.
		named := r.Form["account"]
		if len(named) == 0 {
			named = []string{strconv.FormatInt(p.Accounts[0], 10)}
		}
		for _, raw := range named {
			if n, ok := formAccount(raw); !ok || !p.MayUse(n) {
				h.Logger.Warn("admin: business refused", "user_id", p.ID)
				http.NotFound(w, r)
				return
			}
		}
		acct, _ := formAccount(named[0])
		next(w, withAccount(r, acct))
	})
}

// readAppForm fills r.Form with a small plain form and the address.
func readAppForm(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		if !plainForm(w, r) {
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxAppForm)
	}
	if err := r.ParseForm(); err != nil {
		badForm(w, err)
		return false
	}
	return true
}

// readAddress fills r.Form with the address alone.
func readAddress(w http.ResponseWriter, r *http.Request) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		badForm(w, err)
		return false
	}
	r.Form, r.PostForm = q, url.Values{}
	return true
}

func badForm(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		status = http.StatusRequestEntityTooLarge
	}
	http.Error(w, "invalid form", status)
}

// plainForm admits only the form a browser sends without files, or answers 415.
// ParseForm reads nothing from any other kind of body.
func plainForm(w http.ResponseWriter, r *http.Request) bool {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/x-www-form-urlencoded" {
		http.Error(w, "only a plain form is accepted here", http.StatusUnsupportedMediaType)
		return false
	}
	return true
}

// withAccount is r with acct as its only account, in the address and the form.
func withAccount(r *http.Request, acct int64) *http.Request {
	r = r.Clone(r.Context())
	one := []string{strconv.FormatInt(acct, 10)}
	q := r.URL.Query()
	for _, v := range []url.Values{q, r.Form, r.PostForm} {
		v["account"] = one
	}
	r.URL.RawQuery = q.Encode()
	return r
}

// Roles that share rows of the table below.
var (
	teamOnly     = []people.Role{people.RoleTeam}
	teamAndStaff = []people.Role{people.RoleTeam, people.RoleStaff}
	teamAndOwner = []people.Role{people.RoleTeam, people.RoleOwner}
)

// inventoryRoles says who may do what on Inventory & prices. An owner decides
// price changes and staff propose them, so no single client role can do both;
// setting up lists stays with the team.
var inventoryRoles = map[string][]people.Role{
	"view":            {people.RoleTeam, people.RoleOwner, people.RoleStaff},
	"status":          teamAndStaff,
	"propose":         teamAndStaff,
	"confirm":         teamAndOwner,
	"reject":          teamAndOwner,
	"withdraw":        {people.RoleTeam, people.RoleOwner, people.RoleStaff}, // one's own only: inventory.Withdraw
	"add_collection":  teamOnly,
	"edit_collection": teamOnly,
	"preview":         teamOnly,
	"import":          teamOnly,
}

// mayInventory reports whether the role may take the action. One that is not
// in the table is refused, so a new action works only once it is added there.
func mayInventory(role people.Role, action string) bool {
	return slices.Contains(inventoryRoles[action], role)
}

// inventoryAllowed is mayInventory for whoever sent the request. A sign-in that
// names no person (/admin only) may do everything, as before people had roles.
func inventoryAllowed(r *http.Request, action string) bool {
	p, ok := personOf(r)
	return !ok || mayInventory(p.Role, action)
}
