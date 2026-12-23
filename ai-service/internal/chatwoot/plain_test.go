package chatwoot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const template = "{{contact.email}} {% for i in (1..3) %}{{{x}}}"

// TestClient_NoMethodSendsATemplate calls every method of the Client with a
// template in each text, so a method added later is tried as well.
func TestClient_NoMethodSendsATemplate(t *testing.T) {
	// Arrange
	var posted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages") {
			posted = append(posted, contentOf(r))
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	client := reflect.ValueOf(New(srv.URL, "t", nil))

	for i := range client.NumMethod() {
		name := client.Type().Method(i).Name
		before := len(posted)

		// Act
		client.Method(i).Call(withTemplates(client.Method(i).Type()))

		// Assert
		for _, content := range posted[before:] {
			if strings.Contains(content, "{{") || strings.Contains(content, "{%") {
				t.Errorf("%s sent %q", name, content)
			}
		}
	}
	if len(posted) < 3 {
		t.Fatalf("%d messages were sent, want at least a reply, a note and a picture", len(posted))
	}
}

func withTemplates(method reflect.Type) []reflect.Value {
	args := make([]reflect.Value, method.NumIn())
	for i := range args {
		args[i] = reflect.New(method.In(i)).Elem()
		if method.In(i) == reflect.TypeFor[context.Context]() {
			args[i].Set(reflect.ValueOf(context.Background()))
			continue
		}
		fill(args[i])
	}
	return args
}

// fill puts the template in every text of v and leaves pointers empty.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(template)
	case reflect.Int64:
		v.SetInt(1)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				fill(v.Field(i))
			}
		}
	}
}

func TestSend_TextIsReadableAndCannotRun(t *testing.T) {
	const want = "{ {contact.email}} { % for i in (1..3) %}{ { {x}}}"
	for name, send := range map[string]func(*Client) error{
		"reply": func(c *Client) error { return c.SendMessage(context.Background(), 1, 7, template) },
		"note":  func(c *Client) error { return c.SendPrivateNote(context.Background(), 1, 7, template) },
		"caption": func(c *Client) error {
			return c.SendAttachment(context.Background(), 1, 7, template, "a.png", "image/png", []byte("x"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = contentOf(r) }))
			t.Cleanup(srv.Close)

			// Act
			err := send(New(srv.URL, "t", nil))

			// Assert
			if err != nil || got != want {
				t.Errorf("content = %q, %v, want %q", got, err, want)
			}
		})
	}
}

func contentOf(r *http.Request) string {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return r.FormValue("content")
	}
	var body struct{ Content string }
	_ = json.NewDecoder(r.Body).Decode(&body)
	return body.Content
}
