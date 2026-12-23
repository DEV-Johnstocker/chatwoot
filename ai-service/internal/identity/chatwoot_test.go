package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeChatwoot answers as Chatwoot's controllers do (platform/api/v1 users and
// account_users, accounts inboxes, inbox_members and notification_settings).
// Issue: DEV-Johnstocker/chatwoot#1
type fakeChatwoot struct {
	URL  string
	hold func(call string) // runs before the call, others go on; set before use

	mu       sync.Mutex
	nextID   int64
	users    map[int64]*fakeUser
	foreign  map[int64]bool                 // users the platform token did not make
	deleted  map[int64]bool                 // businesses deleted in Chatwoot
	accounts map[int64][]int64              // businesses given to the token, and their inboxes
	roles    map[[2]int64]string            // {account, user}
	muted    map[[2]int64]bool              // {account, user}
	members  map[int64]map[int64]bool       // by inbox
	calls    []string                       // "METHOD path"
	admins   []string                       // calls made while a user was an administrator
	fail     func(call string) int          // a status to answer with instead of doing it
	after    func(call string) (status int) // the same, after doing it
	proxy    func(call string) bool         // answer 404 as the proxy in front does while Chatwoot restarts
	stuck    bool                           // an administrator cannot be made an agent again
}

type fakeUser struct {
	ID                           int64
	Email, Name, Token, Password string
}

const platformToken = "platform-token-secret"

func newFakeChatwoot(t *testing.T) *fakeChatwoot {
	t.Helper()
	f := &fakeChatwoot{nextID: 100, users: map[int64]*fakeUser{}, foreign: map[int64]bool{}, deleted: map[int64]bool{}, accounts: map[int64][]int64{},
		roles: map[[2]int64]string{}, muted: map[[2]int64]bool{}, members: map[int64]map[int64]bool{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *fakeChatwoot) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// made lists the users with that name.
func (f *fakeChatwoot) made(name string) []*fakeUser {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*fakeUser
	for _, u := range f.users {
		if u.Name == name {
			out = append(out, u)
		}
	}
	return out
}

func (f *fakeChatwoot) role(account, user int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.roles[[2]int64{account, user}]
}

func (f *fakeChatwoot) inboxesOf(user int64) []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []int64
	for inbox, m := range f.members {
		if m[user] {
			out = append(out, inbox)
		}
	}
	slices.Sort(out)
	return out
}

func (f *fakeChatwoot) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// inboxes is what the Inbox's reader sees.
func (f *fakeChatwoot) inboxes(_ context.Context, account int64) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.accounts[account]), nil
}

// touched reports whether any call named the business.
func (f *fakeChatwoot) touched(account int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.Contains(c, fmt.Sprintf("/accounts/%d/", account)) })
}

func (f *fakeChatwoot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	if f.hold != nil {
		f.hold(call)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	for _, role := range f.roles {
		if role == "administrator" {
			f.admins = append(f.admins, call)
			break
		}
	}
	if f.proxy != nil && f.proxy(call) {
		http.Error(w, "404 page not found", http.StatusNotFound)
		return
	}
	if f.fail != nil {
		if code := f.fail(call); code != 0 {
			// Like Chatwoot, an error may repeat what was sent.
			http.Error(w, `{"error":"no `+r.Header.Get("api_access_token")+`"}`, code)
			return
		}
	}
	var body struct {
		Email, Name, Password, Role string
		UserID                      int64   `json:"user_id"`
		InboxID                     int64   `json:"inbox_id"`
		UserIDs                     []int64 `json:"user_ids"`
		Settings                    *struct {
			Email []string `json:"selected_email_flags"`
		} `json:"notification_settings"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	code, answer := 0, any(nil)
	if rest, ok := strings.CutPrefix(r.URL.Path, "/platform/api/v1/"); ok {
		if r.Header.Get("api_access_token") != platformToken {
			code, answer = 401, map[string]any{"error": "Invalid access_token"}
		} else {
			if id, err := strconv.ParseInt(r.URL.Query().Get("user_id"), 10, 64); err == nil {
				body.UserID = id
			}
			code, answer = f.platform(r.Method, strings.Split(rest, "/"), body.Email, body.Name, body.Password, body.Role, body.UserID)
		}
	} else {
		var me *fakeUser
		for _, u := range f.users {
			if u.Token == r.Header.Get("api_access_token") {
				me = u
			}
		}
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/accounts/"), "/")
		account, _ := strconv.ParseInt(parts[0], 10, 64)
		role := ""
		if me != nil {
			role = f.roles[[2]int64{account, me.ID}]
		}
		switch {
		case role == "":
			code, answer = 401, map[string]any{"error": "You are not authorized to access this account"}
		case r.Method == "GET" && parts[1] == "inboxes":
			list := []map[string]any{}
			for _, inbox := range f.accounts[account] {
				if role == "administrator" || f.members[inbox][me.ID] {
					list = append(list, map[string]any{"id": inbox, "name": "Website"})
				}
			}
			code, answer = 200, map[string]any{"payload": list}
		case r.Method == "POST" && parts[1] == "inbox_members" && role != "administrator":
			code, answer = 401, map[string]any{"error": "You are not authorized to do this action"}
		case r.Method == "POST" && parts[1] == "inbox_members":
			for _, id := range body.UserIDs {
				if f.roles[[2]int64{account, id}] == "" {
					code, answer = 422, map[string]any{"error": "Invalid User IDs"}
				}
			}
			if code == 0 {
				if f.members[body.InboxID] == nil {
					f.members[body.InboxID] = map[int64]bool{}
				}
				for _, id := range body.UserIDs {
					f.members[body.InboxID][id] = true
				}
				code, answer = 200, map[string]any{"payload": []any{}}
			}
		case r.Method == "PATCH" && parts[1] == "notification_settings" && body.Settings != nil && body.Settings.Email != nil && len(body.Settings.Email) == 0:
			f.muted[[2]int64{account, me.ID}] = true
			code, answer = 200, map[string]any{}
		default:
			code, answer = 404, map[string]any{"error": "Resource could not be found"}
		}
	}
	if f.after != nil {
		if c := f.after(call); c != 0 {
			code, answer = c, map[string]any{"error": "too late"}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(answer)
}

// noRecord is what Rails answers for a record that is not there: the Platform
// API does not word it itself, as the other controllers do.
func noRecord() (int, any) { return 404, map[string]any{"status": 404, "error": "Not Found"} }

func (f *fakeChatwoot) platform(method string, parts []string, email, name, password, role string, userID int64) (int, any) {
	refused := map[string]any{"error": "Non permissible resource"}
	id := int64(0)
	if len(parts) > 1 {
		id, _ = strconv.ParseInt(parts[1], 10, 64)
	}
	switch {
	case method == "POST" && len(parts) == 1 && parts[0] == "users":
		for _, u := range f.users {
			if u.Email == strings.ToLower(email) {
				if f.foreign[u.ID] {
					return 401, refused
				}
				return 200, f.show(u)
			}
		}
		if name == "" || len(password) < 6 {
			return 422, map[string]any{"message": "is invalid"}
		}
		f.nextID++
		u := &fakeUser{ID: f.nextID, Email: strings.ToLower(email), Name: name, Password: password, Token: fmt.Sprintf("user-token-secret-%d", f.nextID)}
		f.users[u.ID] = u
		return 200, f.show(u)
	case parts[0] == "users":
		u := f.users[id]
		switch {
		case u == nil:
			return noRecord()
		case f.foreign[id]:
			return 401, refused
		case method == "POST" && parts[2] == "token":
			return 200, map[string]any{"access_token": u.Token, "user": map[string]any{"id": u.ID, "name": u.Name, "email": u.Email}}
		case method == "PATCH":
			u.Name = name
			return 200, f.show(u)
		}
	case len(parts) == 3 && parts[2] == "account_users" && f.deleted[id]:
		return noRecord()
	case len(parts) == 3 && parts[2] == "account_users":
		if _, given := f.accounts[id]; !given {
			return 401, refused
		}
		key := [2]int64{id, userID}
		switch method {
		case "POST":
			if f.stuck && f.roles[key] == "administrator" && role == "agent" {
				return 503, map[string]any{"error": "busy"}
			}
			if f.roles[key] == "" {
				f.muted[key] = false // Chatwoot turns the assignment email on
			}
			f.roles[key] = role
			return 200, map[string]any{"user_id": userID, "role": role}
		case "DELETE":
			delete(f.roles, key)
			for _, inbox := range f.accounts[id] {
				delete(f.members[inbox], userID)
			}
			return 200, nil
		}
	}
	return noRecord()
}

func (f *fakeChatwoot) show(u *fakeUser) map[string]any {
	return map[string]any{"id": u.ID, "email": u.Email, "name": u.Name, "access_token": u.Token}
}
