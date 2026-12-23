package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Opening a stored file for a person to see. Issue: DEV-Johnstocker/chatwoot#1

func hostOf(raw string) string { u, _ := url.Parse(raw); return u.Host }

func TestOpen_OnlyStoredFilesOfTheChatwootHost(t *testing.T) {
	// Arrange
	var elsewhere, api int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	mux := http.NewServeMux()
	chat := httptest.NewServer(mux)
	defer chat.Close()
	mux.HandleFunc("/rails/active_storage/disk/ok", func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Get("Api_access_token")+r.Header.Get("Cookie")) > 0 {
			t.Error("a file is asked for without any token")
		}
		_, _ = io.WriteString(w, "bytes")
	})
	mux.HandleFunc("/rails/active_storage/disk/big", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 50)) })
	mux.HandleFunc("/api/v1/profile", func(http.ResponseWriter, *http.Request) { api++ })
	mux.Handle("/rails/active_storage/blobs/good", http.RedirectHandler("http://chat.public.example/rails/active_storage/disk/ok", http.StatusFound))
	mux.Handle("/rails/active_storage/blobs/away", http.RedirectHandler(other.URL+"/rails/active_storage/disk/ok", http.StatusFound))
	mux.Handle("/rails/active_storage/blobs/inside", http.RedirectHandler("/api/v1/profile", http.StatusFound))
	f := &Fetcher{Host: hostOf(chat.URL), PublicHost: "chat.public.example", HostScheme: "http", MaxBytes: 20, AllowHTTP: true}

	for name, c := range map[string]struct{ link, want string }{
		"the public address, through a redirect": {"http://chat.public.example/rails/active_storage/blobs/good", "bytes"},
		"a redirect to another host":             {chat.URL + "/rails/active_storage/blobs/away", ""},
		"a redirect out of the file store":       {chat.URL + "/rails/active_storage/blobs/inside", ""},
		"another host":                           {other.URL + "/rails/active_storage/disk/ok", ""},
		"another part of Chatwoot":               {chat.URL + "/api/v1/profile", ""},
		"a way around the path":                  {chat.URL + "/rails/active_storage/../../api/v1/profile", ""},
		"the same, written in code":              {chat.URL + "/rails/active_storage/%2e%2e/%2e%2e/api/v1/profile", ""},
		"a name in the address":                  {"http://user@" + hostOf(chat.URL) + "/rails/active_storage/disk/ok", ""},
		"no address":                             {"", ""},
		"a file that is too big":                 {chat.URL + "/rails/active_storage/disk/big", ""},
	} {
		t.Run(name, func(t *testing.T) {
			// Act
			body, err := f.Open(context.Background(), c.link)
			var got []byte
			if err == nil {
				got, err = io.ReadAll(body)
				body.Close()
			}

			// Assert
			if string(got) != c.want || (c.want == "") != (err != nil) {
				t.Fatalf("got %q err %v", got, err)
			}
			if err != nil && strings.Contains(err.Error(), "active_storage") {
				t.Fatalf("the address is a key to the file and must not be logged: %v", err)
			}
		})
	}
	if elsewhere != 0 || api != 0 {
		t.Fatalf("asked another host %d times and the API %d times", elsewhere, api)
	}
}

func TestOpen_TooBigWithoutALength(t *testing.T) {
	// Arrange: no Content-Length, so it shows only while reading.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "0123456789")
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "0123456789")
	}))
	defer srv.Close()
	f := &Fetcher{Host: hostOf(srv.URL), MaxBytes: 15, AllowHTTP: true}

	// Act
	body, err := f.Open(context.Background(), srv.URL+"/rails/active_storage/x")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, err := io.ReadAll(body)

	// Assert
	if !errors.Is(err, ErrTooBig) || len(got) != 15 {
		t.Fatalf("read %d bytes, err %v", len(got), err)
	}
}
