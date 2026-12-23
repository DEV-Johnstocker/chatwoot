// The part of Chatwoot's Platform API that gives a person a Chatwoot user of
// their own (app/controllers/platform/api/v1). The platform token reaches only
// the users it made and the businesses it was given.
// Issue: DEV-Johnstocker/chatwoot#1
package chatwoot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// The roles a user has in a business.
const (
	RoleAgent         = "agent"
	RoleAdministrator = "administrator"
)

// notPermissible is Chatwoot's answer for a user or business that the platform
// token was not given.
const notPermissible = "Non permissible resource"

// kept are the only refusals whose words are kept. The second and third are
// Chatwoot's for a record that is not there: Rails' own, which the Platform API
// uses, and the one of its other controllers. The rest are for messages.
var kept = []string{notPermissible, "Not Found", "Resource could not be found", tooManyMessages, wrongFileType, fileTooBig}

const notShown = "answer not shown"

// Platform calls Chatwoot with a Platform App's token.
type Platform struct {
	baseURL string
	token   string
	http    *http.Client
}

// PlatformUser is a Chatwoot user as the Platform API shows it. Email is in
// lower case.
type PlatformUser struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// NewPlatform returns a Platform. baseURL has no trailing slash.
func NewPlatform(baseURL, token string) *Platform {
	return &Platform{baseURL: baseURL, token: token, http: noRedirects()}
}

// Through sends every call by way of what wrap makes of the transport, also the
// calls as the people this Platform speaks for.
func (p *Platform) Through(wrap func(http.RoundTripper) http.RoundTripper) *Platform {
	p.http.Transport = wrap(http.DefaultTransport)
	return p
}

// As returns a Client that acts as the user the token belongs to.
func (p *Platform) As(userToken string) *Client {
	return New(p.baseURL, userToken, p.http)
}

// noRedirects is a client that never follows one: Go would send the token
// header on to whatever host the redirect names.
func noRedirects() *http.Client {
	return &http.Client{Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// CreateUser makes a confirmed user, which sends no email. When the email
// belongs to a user this token made, Chatwoot returns that user unchanged; it
// refuses when the user is somebody else's.
func (p *Platform) CreateUser(ctx context.Context, email, name, password string) (PlatformUser, error) {
	var u PlatformUser
	err := p.call(ctx, http.MethodPost, "/platform/api/v1/users", map[string]any{"email": email, "name": name, "password": password}, &u)
	if err == nil && u.ID <= 0 {
		err = errors.New("chatwoot /platform/api/v1/users: no user id in the answer")
	}
	return u, err
}

// UserToken returns a user this platform token made, and their access token.
func (p *Platform) UserToken(ctx context.Context, userID int64) (PlatformUser, string, error) {
	var out struct {
		AccessToken string       `json:"access_token"`
		User        PlatformUser `json:"user"`
	}
	path := fmt.Sprintf("/platform/api/v1/users/%d/token", userID)
	if err := p.call(ctx, http.MethodPost, path, nil, &out); err != nil {
		return PlatformUser{}, "", err
	}
	if out.AccessToken == "" {
		return PlatformUser{}, "", fmt.Errorf("chatwoot %s: no token in the answer", path)
	}
	return out.User, out.AccessToken, nil
}

// RenameUser changes the name customers and colleagues see.
func (p *Platform) RenameUser(ctx context.Context, userID int64, name string) error {
	return p.call(ctx, http.MethodPatch, fmt.Sprintf("/platform/api/v1/users/%d", userID), map[string]any{"name": name}, nil)
}

// SetRole adds the user to a business, or changes their role there.
func (p *Platform) SetRole(ctx context.Context, accountID, userID int64, role string) error {
	return p.call(ctx, http.MethodPost, accountUsers(accountID), map[string]any{"user_id": userID, "role": role}, nil)
}

// RemoveFromAccount takes the user out of a business. Chatwoot then drops
// their inboxes and unassigns their chats in the background. A user who is not
// in the business is not an error.
func (p *Platform) RemoveFromAccount(ctx context.Context, accountID, userID int64) error {
	return p.call(ctx, http.MethodDelete, fmt.Sprintf("%s?user_id=%d", accountUsers(accountID), userID), nil, nil)
}

func accountUsers(accountID int64) string {
	return fmt.Sprintf("/platform/api/v1/accounts/%d/account_users", accountID)
}

func (p *Platform) call(ctx context.Context, method, path string, body, out any) error {
	return call(ctx, p.http, p.baseURL, p.token, method, path, body, out)
}

// Inboxes lists the inboxes the client's user sees: an administrator all of
// the business's, an agent those they are a member of.
func (c *Client) Inboxes(ctx context.Context, accountID int64) ([]int64, error) {
	var page struct {
		Payload []struct {
			ID int64 `json:"id"`
		} `json:"payload"`
	}
	if err := c.call(ctx, http.MethodGet, fmt.Sprintf("/api/v1/accounts/%d/inboxes", accountID), nil, &page); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(page.Payload))
	for _, inbox := range page.Payload {
		ids = append(ids, inbox.ID)
	}
	return ids, nil
}

// AddInboxMember needs an administrator's token. Adding a member again changes
// nothing.
func (c *Client) AddInboxMember(ctx context.Context, accountID, inboxID, userID int64) error {
	return c.call(ctx, http.MethodPost, fmt.Sprintf("/api/v1/accounts/%d/inbox_members", accountID),
		map[string]any{"inbox_id": inboxID, "user_ids": []int64{userID}}, nil)
}

// MuteNotifications turns off the client's user's own email and push
// notifications in the business.
func (c *Client) MuteNotifications(ctx context.Context, accountID int64) error {
	return c.call(ctx, http.MethodPatch, fmt.Sprintf("/api/v1/accounts/%d/notification_settings", accountID),
		map[string]any{"notification_settings": map[string]any{"selected_email_flags": []string{}, "selected_push_flags": []string{}}}, nil)
}

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	return call(ctx, c.http, c.baseURL, c.token, method, path, body, out)
}

// NotPermissible reports whether Chatwoot refused because the platform token
// was not given the user or business.
func NotPermissible(err error) bool {
	var refused *APIError
	return errors.As(err, &refused) && refused.Status == http.StatusUnauthorized && refused.Body == notPermissible
}

// NotFound reports whether Chatwoot itself said that the record is not there.
// The proxy in front answers 404 too while Chatwoot restarts: that is no news
// about the record.
func NotFound(err error) bool {
	var refused *APIError
	return errors.As(err, &refused) && refused.Status == http.StatusNotFound && refused.Body != notShown
}

// call sends one request with a JSON body, or with none.
func call(ctx context.Context, hc *http.Client, baseURL, token, method, path string, body, out any) error {
	if body == nil {
		return ask(ctx, hc, baseURL, token, method, path, nil, out)
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return ask(ctx, hc, baseURL, token, method, path, &payload{kind: "application/json", size: int64(len(buf)), body: bytes.NewReader(buf)}, out)
}

type payload struct {
	kind string
	size int64
	body io.Reader
}

// ask sends one request. These answers can hold tokens, emails and passwords,
// so an error has the path and the status and never the body.
func ask(ctx context.Context, hc *http.Client, baseURL, token, method, path string, body *payload, out any) error {
	// Until the head of the request is written, Chatwoot knows nothing of it.
	var begun atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { begun.Store(true) }})
	var reader io.Reader
	if body != nil {
		reader = body.body
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("chatwoot %s: %w: the request could not be made", path, errNotSent)
	}
	req.Header.Set("api_access_token", token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", body.kind)
		req.ContentLength = body.size
	}
	resp, err := hc.Do(req)
	if err != nil {
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		if !begun.Load() {
			return fmt.Errorf("chatwoot %s: %w (%w)", path, errNotSent, err)
		}
		return fmt.Errorf("chatwoot %s: %w", path, err)
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 4<<20)
	if resp.StatusCode/100 != 2 {
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(limited).Decode(&refusal)
		said := strings.TrimSpace(refusal.Error)
		if !slices.Contains(kept, said) {
			said = notShown
		}
		return &APIError{Path: path, Status: resp.StatusCode, Body: said}
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, limited)
		return nil
	}
	if err := json.NewDecoder(limited).Decode(out); err != nil {
		return fmt.Errorf("chatwoot %s: the answer could not be read", path)
	}
	return nil
}
