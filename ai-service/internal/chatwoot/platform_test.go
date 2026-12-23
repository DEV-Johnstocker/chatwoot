package chatwoot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The Platform API client. Issue: DEV-Johnstocker/chatwoot#1

func TestPlatform_NeverFollowsARedirect(t *testing.T) {
	// Arrange
	leaked := ""
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { leaked = r.Header.Get("api_access_token") }))
	defer other.Close()
	cw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer cw.Close()
	p := NewPlatform(cw.URL, "platform-secret")

	// Act
	err := p.SetRole(context.Background(), 3, 7, RoleAgent)
	asUser := p.As("user-secret").MuteNotifications(context.Background(), 3)

	// Assert
	if err == nil || asUser == nil || leaked != "" {
		t.Fatalf("%v, %v, token sent on: %v", err, asUser, leaked != "")
	}
}

func TestPlatform_ErrorsKeepNoAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		code         int
		body         string
		notPermitted bool
		notFound     bool
	}{
		"refused":              {401, `{"error":"Non permissible resource"}`, true, false},
		"bad token":            {401, `{"error":"Invalid access_token platform-secret"}`, false, false},
		"invalid":              {422, `{"message":"someone@example.com has been taken"}`, false, false},
		"not JSON":             {200, `<p>someone@example.com</p>`, false, false},
		"without an id":        {200, `{"email":"someone@example.com"}`, false, false},
		"no record":            {404, `{"status":404,"error":"Not Found"}`, false, true},
		"no record, worded":    {404, `{"error":"Resource could not be found"}`, false, true},
		"the proxy's 404":      {404, "404 page not found\n", false, false},
		"another program's":    {404, `{"error":"no route for someone@example.com"}`, false, false},
		"a 404 without a word": {404, "", false, false},
		"not a 404":            {500, `{"error":"Not Found"}`, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer cw.Close()

			// Act
			_, err := NewPlatform(cw.URL, "platform-secret").CreateUser(context.Background(), "someone@example.com", "Mali", "pass-secret")

			// Assert
			if err == nil || strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), "secret") {
				t.Fatalf("%v", err)
			}
			if NotPermissible(err) != tc.notPermitted {
				t.Errorf("not permissible %v", !tc.notPermitted)
			}
			if NotFound(err) != tc.notFound {
				t.Errorf("not found %v", !tc.notFound)
			}
		})
	}
}
