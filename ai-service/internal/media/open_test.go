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
	"time"
)

// Opening a stored file for a person to see. Issue: DEV-Johnstocker/chatwoot#1

func hostOf(raw string) string { u, _ := url.Parse(raw); return u.Host }

// A Chatwoot with its files in cloud storage: /redirect/ sends the browser to
// the cloud, /proxy/ reads the file itself.
func TestOpen_OnlyStoredFilesOfTheChatwootHost(t *testing.T) {
	// Arrange
	var elsewhere, others int
	cloud := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer cloud.Close()
	mux := http.NewServeMux()
	chat := httptest.NewServer(mux)
	defer chat.Close()
	const at = "/rails/active_storage/"
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) { others++ })
	mux.Handle(at+"blobs/redirect/", http.RedirectHandler(cloud.URL+"/bucket/key?signature=x", http.StatusFound))
	mux.Handle(at+"representations/redirect/", http.RedirectHandler(cloud.URL+"/bucket/key?signature=x", http.StatusFound))
	mux.HandleFunc(at+"blobs/proxy/abc/map.png", func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Get("Api_access_token")+r.Header.Get("Cookie")) > 0 {
			t.Error("a file is asked for without any token")
		}
		_, _ = io.WriteString(w, "whole "+r.URL.RawQuery)
	})
	mux.HandleFunc(at+"representations/proxy/abc/v/redirect/map.png", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "small") })
	mux.HandleFunc(at+"blobs/proxy/big", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, strings.Repeat("x", 50)) })
	mux.Handle(at+"blobs/proxy/away", http.RedirectHandler(cloud.URL+"/bucket/key", http.StatusFound))
	mux.Handle(at+"blobs/proxy/inside", http.RedirectHandler("/api/v1/profile", http.StatusFound))
	f := &Fetcher{Host: hostOf(chat.URL), PublicHost: "chat.public.example", HostScheme: "http", MaxBytes: 20, AllowHTTP: true}

	for name, c := range map[string]struct{ link, want string }{
		"a file, by its public address":   {"http://chat.public.example" + at + "blobs/redirect/abc/map.png?disposition=x", "whole disposition=x"},
		"a small picture":                 {chat.URL + at + "representations/redirect/abc/v/redirect/map.png", "small"},
		"an address that is the proxy's":  {chat.URL + at + "blobs/proxy/abc/map.png", "whole "},
		"a proxy that sends elsewhere":    {chat.URL + at + "blobs/redirect/away", ""},
		"a proxy that sends into the API": {chat.URL + at + "blobs/redirect/inside", ""},
		"neither shape, on the disk":      {chat.URL + at + "disk/abc/map.png", ""},
		"neither shape, an old address":   {chat.URL + at + "blobs/abc/map.png", ""},
		"neither shape, only the word":    {chat.URL + at + "redirect/abc/map.png", ""},
		"another host":                    {cloud.URL + at + "blobs/redirect/abc/map.png", ""},
		"another part of Chatwoot":        {chat.URL + "/api/v1/profile", ""},
		"a way around the path":           {chat.URL + at + "blobs/redirect/../../../../api/v1/profile", ""},
		"the same, written in code":       {chat.URL + at + "blobs/redirect/%2e%2e/%2e%2e/%2e%2e/%2e%2e/api/v1/profile", ""},
		"a name in the address":           {"http://user@" + hostOf(chat.URL) + at + "blobs/redirect/abc/map.png", ""},
		"no address":                      {"", ""},
		"a file that is too big":          {chat.URL + at + "blobs/redirect/big", ""},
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
	if elsewhere != 0 || others != 0 {
		t.Fatalf("asked another host %d times and other parts of Chatwoot %d times", elsewhere, others)
	}
}

func TestOpen_KeepsSpecialLettersOfAName(t *testing.T) {
	// Arrange
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { asked = r.URL.EscapedPath() }))
	defer srv.Close()
	f := &Fetcher{Host: hostOf(srv.URL), MaxBytes: 20, AllowHTTP: true}

	// Act
	body, err := f.Open(context.Background(), srv.URL+"/rails/active_storage/blobs/redirect/a--b/%E0%B8%81%20%2525.pdf")

	// Assert
	if err != nil || asked != "/rails/active_storage/blobs/proxy/a--b/%E0%B8%81%20%2525.pdf" {
		t.Fatalf("asked %q, err %v", asked, err)
	}
	body.Close()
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
	body, err := f.Open(context.Background(), srv.URL+"/rails/active_storage/blobs/redirect/x")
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

// slowStore sends one letter every pause, n of them, and then nothing more
// until the reader leaves.
func slowStore(t *testing.T, n int, pause time.Duration, thenHang bool) *Fetcher {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range n {
			_, _ = io.WriteString(w, "x")
			w.(http.Flusher).Flush()
			time.Sleep(pause)
		}
		if thenHang {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return &Fetcher{Host: hostOf(srv.URL), MaxBytes: 1000, AllowHTTP: true, Idle: 150 * time.Millisecond, Client: &http.Client{Timeout: 200 * time.Millisecond}}
}

func TestOpen_ALongReadIsNotCutOff(t *testing.T) {
	// Arrange: the whole takes longer than any one wait may.
	f := slowStore(t, 12, 40*time.Millisecond, false)

	// Act
	body, err := f.Open(context.Background(), "http://"+f.Host+"/rails/active_storage/blobs/redirect/x")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	var got []byte
	one := make([]byte, 1)
	for err == nil {
		var n int
		n, err = body.Read(one)
		got = append(got, one[:n]...)
		if len(got) == 3 {
			time.Sleep(200 * time.Millisecond) // the phone is slow, not the store
		}
	}

	// Assert
	if !errors.Is(err, io.EOF) || len(got) != 12 {
		t.Fatalf("read %d of 12, err %v", len(got), err)
	}
}

func TestOpen_AStoreThatStopsIsLeft(t *testing.T) {
	// Arrange
	silent, stops := slowStore(t, 0, 0, true), slowStore(t, 3, 0, true)
	began := time.Now()

	// Act
	_, errSilent := silent.Open(context.Background(), "http://"+silent.Host+"/rails/active_storage/blobs/redirect/x")
	body, err := stops.Open(context.Background(), "http://"+stops.Host+"/rails/active_storage/blobs/redirect/x")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	got, errStops := io.ReadAll(body)

	// Assert
	if errSilent == nil || errStops == nil || len(got) != 3 || time.Since(began) > 2*time.Second {
		t.Fatalf("silent %v; stopped after %d with %v; %v", errSilent, len(got), errStops, time.Since(began))
	}
}
