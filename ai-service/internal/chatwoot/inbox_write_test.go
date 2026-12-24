package chatwoot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
)

// What a person does in the Inbox, as Chatwoot's controllers read it
// (api/v1/accounts/conversations). Issue: DEV-Johnstocker/chatwoot#1

// writeServer answers every request the same way and keeps what it was sent.
func writeServer(t *testing.T, status int, answer string) (*Client, *[]string) {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api_access_token") != "token-of-nok" {
			t.Error("not sent as the person")
		}
		body := ""
		if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind == "multipart/form-data" {
			if r.ContentLength <= 0 {
				t.Error("the length of the upload is not said beforehand")
			}
			parts, err := r.MultipartReader()
			for err == nil {
				p, errPart := parts.NextPart()
				if errPart != nil {
					break
				}
				b, _ := io.ReadAll(p)
				body += p.FormName() + "=" + string(b)
				if p.FileName() != "" {
					body += "(" + p.FileName() + " " + p.Header.Get("Content-Type") + ")"
				}
				body += ";"
			}
		} else {
			b, _ := io.ReadAll(r.Body)
			body = string(b)
		}
		got = append(got, r.Method+" "+r.URL.Path+" "+body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(srv.Close)
	return NewPlatform(srv.URL, "platform").As("token-of-nok"), &got
}

func TestActing_AsksWhatChatwootReads(t *testing.T) {
	const chat = " /api/v1/accounts/3/conversations/42"
	ctx := context.Background()
	for name, c := range map[string]struct {
		act  func(*Client) error
		want string
	}{
		"take a chat that is not open": {func(c *Client) error { return c.OpenChat(ctx, 3, 42) }, "POST" + chat + `/toggle_status {"status":"open"}`},
		"take an open chat":            {func(c *Client) error { return c.TakeChat(ctx, 3, 42, 70) }, "POST" + chat + `/assignments {"assignee_id":70}`},
		"give it to the bot":           {func(c *Client) error { return c.GiveToBot(ctx, 3, 42, 9) }, "POST" + chat + `/assignments {"assignee_id":9,"assignee_type":"AgentBot"}`},
		"close it":                     {func(c *Client) error { return c.CloseChat(ctx, 3, 42) }, "POST" + chat + `/toggle_status {"status":"resolved"}`},
		"reply":                        {func(c *Client) error { return c.Post(ctx, 3, 42, Outgoing{Text: "สวัสดี"}) }, "POST" + chat + `/messages {"content":"สวัสดี","message_type":"outgoing","private":false}`},
		"note":                         {func(c *Client) error { return c.Post(ctx, 3, 42, Outgoing{Text: "ลด?", Private: true}) }, "POST" + chat + `/messages {"content":"ลด?","message_type":"outgoing","private":true}`},
		"file": {func(c *Client) error {
			return c.Post(ctx, 3, 42, Outgoing{Text: "a", Private: true, File: &OutgoingFile{Name: "แผน \"A\".pdf", Type: "application/pdf", Size: 5, Body: strings.NewReader("%PDF-")}})
		}, "POST" + chat + `/messages content=a;message_type=outgoing;private=true;attachments[]=%PDF-(แผน "A".pdf application/pdf);`},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			client, got := writeServer(t, 200, `{}`)

			// Act
			err := c.act(client)

			// Assert
			if err != nil || len(*got) != 1 || (*got)[0] != c.want {
				t.Fatalf("%v\n got %q\nwant %q", err, *got, c.want)
			}
		})
	}
}

func TestInboxChat_AsThePerson(t *testing.T) {
	for answer, want := range map[string]error{
		`200|{"id":42,"account_id":3,"status":"open","meta":{"channel":"Channel::Line","assignee":{"id":70,"name":"Nok"},"assignee_type":"User"}}`: nil,
		`200|{"id":42,"account_id":4,"status":"open"}`:         inbox.ErrNotFound,
		`200|{"id":43,"account_id":3,"status":"open"}`:         inbox.ErrNotFound,
		`404|{"error":"Resource could not be found"}`:          inbox.ErrNotFound,
		`401|{"error":"You are not authorized to do this"}`:    &APIError{},
		`404|<h1>the whole of Chatwoot is somewhere else</h1>`: &APIError{},
	} {
		// Arrange
		code, body, _ := strings.Cut(answer, "|")
		client, got := writeServer(t, map[string]int{"200": 200, "401": 401, "404": 404}[code], body)

		// Act
		c, err := client.InboxChat(context.Background(), 3, 42)

		// Assert
		var refused *APIError
		good := errors.Is(err, want)
		if want != nil && !errors.Is(want, inbox.ErrNotFound) {
			good = errors.As(err, &refused)
		}
		if !good || (*got)[0] != "GET /api/v1/accounts/3/conversations/42 " || want == nil && (c.Channel != inbox.LINE || c.AssigneeID != 70) {
			t.Errorf("%s: %+v %v %q", answer, c, err, *got)
		}
	}
}

func TestInboxBot(t *testing.T) {
	for answer, want := range map[string]int64{`{"agent_bot":{"id":9}}`: 9, `{"agent_bot":{}}`: 0, `{"agent_bot":null}`: 0} {
		// Arrange
		client, got := writeServer(t, 200, answer)

		// Act
		id, err := client.InboxBot(context.Background(), 3, 31)

		// Assert
		if err != nil || id != want || (*got)[0] != "GET /api/v1/accounts/3/inboxes/31/agent_bot " {
			t.Errorf("%s: %d %v %q", answer, id, err, *got)
		}
	}
}

// Only when Chatwoot cannot have got a message may it be sent again.
func TestUnsure(t *testing.T) {
	ctx := context.Background()
	for status, want := range map[int]bool{400: false, 401: false, 404: false, 408: true, 413: false, 422: true, 429: false, 500: true, 502: true, 504: true} {
		// Arrange
		client, _ := writeServer(t, status, `{"error":"สวัสดี a@example.com"}`)

		// Act
		err := client.Post(ctx, 3, 42, Outgoing{Text: "a"})

		// Assert
		if err == nil || Unsure(err) != want || strings.Contains(err.Error(), "example.com") {
			t.Errorf("%d: %v, unsure %v", status, err, Unsure(err))
		}
	}

	// Arrange: nobody listens, a server that hangs up, one that never answers.
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	stop := make(chan struct{})
	hangs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if strings.Contains(r.URL.Path, "/7/") {
			panic(http.ErrAbortHandler)
		}
		<-stop
	}))
	defer hangs.Close()
	defer close(stop)
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()

	// Act
	nobody := NewPlatform(gone.URL, "p").As("t").Post(ctx, 3, 42, Outgoing{Text: "a"})
	hungUp := NewPlatform(hangs.URL, "p").As("t").Post(ctx, 3, 7, Outgoing{Text: "a"})
	silent := NewPlatform(hangs.URL, "p").As("t").Post(short, 3, 42, Outgoing{Text: "a"})
	upload := NewPlatform(gone.URL, "p").As("t").Post(ctx, 3, 42, Outgoing{File: &OutgoingFile{Name: "a", Type: "a/b", Size: 1, Body: strings.NewReader("a")}})

	// Assert
	if nobody == nil || Unsure(nobody) || upload == nil || Unsure(upload) || !Unsure(hungUp) || !Unsure(silent) || Unsure(nil) {
		t.Fatalf("nobody %v, upload %v, hung up %v, silent %v", nobody, upload, hungUp, silent)
	}
}

// A refusal in the words of a Thai account, and a failure that came after the
// message was saved, which Chatwoot answers with the same status.
func TestUnsure_OnlyAKnownRefusalIsCertain(t *testing.T) {
	for said, want := range map[string]bool{
		"Validation failed: Too many messages":                              false,
		"Validation failed: Attachments file type not supported":            false,
		"ไม่ผ่านการตรวจสอบ: Too many messages":                              false,
		"ไม่ผ่านการตรวจสอบ: Attachments file type not supported":            false,
		"ไม่ผ่านการตรวจสอบ: Attachments file size is too big":               false,
		"La validation a échoué : Too many messages":                        false,
		"验证失败：Too many messages":                                            false,
		"ไม่ผ่านการตรวจสอบ: Content ยาวเกินไป":                              true,
		"Error connecting to Redis":                                         true,
		"Too many messages":                                                 true,
		"a customer wrote: hello, and then: Too many messages":              true,
		"Validation failed: Too many messages, Content is too long":         true,
		"PG::Error: " + strings.Repeat("long ", 30) + ": Too many messages": true,
		"": true,
	} {
		// Arrange
		body, _ := json.Marshal(map[string]string{"error": said})
		client, _ := writeServer(t, 422, string(body))

		// Act
		err := client.Post(context.Background(), 3, 42, Outgoing{Text: "a"})

		// Assert
		if err == nil || Unsure(err) != want || (Why(err) == OtherRefusal) != want {
			t.Errorf("%q: %v, unsure %v, why %v", said, err, Unsure(err), Why(err))
		}
		if strings.Contains(err.Error(), "customer") || strings.Contains(err.Error(), "ไม่ผ่าน") {
			t.Errorf("%q: its words are kept in %v", said, err)
		}
	}
}

func TestWhy_KnownRefusals(t *testing.T) {
	for answer, want := range map[string]Refusal{
		`422|{"error":"Validation failed: Too many messages"}`: TooMany,
		`429|Retry later`: TooMany,
		`422|{"error":"Validation failed: Attachments file type not supported"}`: FileRefused,
		`422|{"error":"Validation failed: Attachments file size is too big"}`:    FileRefused,
		`413|<html>`: FileRefused,
		`401|{"error":"You are not authorized to do this action"}`: NotAllowed,
		`401|{"error":"Invalid Access Token"}`:                     NotAllowed,
		`422|{"error":"words of a customer"}`:                      OtherRefusal,
	} {
		// Arrange
		code, body, _ := strings.Cut(answer, "|")
		client, _ := writeServer(t, map[string]int{"422": 422, "429": 429, "413": 413, "401": 401}[code], body)

		// Act
		got := Why(client.Post(context.Background(), 3, 42, Outgoing{Text: "a"}))

		// Assert
		if got != want {
			t.Errorf("%s: %v, want %v", answer, got, want)
		}
	}
	if Why(errors.New("x")) != OtherRefusal {
		t.Error("an error that is no answer")
	}
}

func TestInboxChat_SaysWhenAReplyIsTooLate(t *testing.T) {
	for field, want := range map[string]bool{`"can_reply":false,`: true, `"can_reply":true,`: false, ``: false, `"can_reply":null,`: false} {
		// Arrange
		r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42": strings.Replace(oneChat, `{"id":42,`, `{"id":42,`+field, 1)})

		// Act
		c, err := r.Chat(context.Background(), 3, 42)

		// Assert
		if err != nil || c.TooLate != want {
			t.Errorf("%q: %v %v", field, c.TooLate, err)
		}
	}
}

// The channel's own words are never kept: they can hold ids and names.
func TestInboxMessages_WhyNotDelivered(t *testing.T) {
	for said, want := range map[string]string{
		"(#10) This message is sent outside of allowed window.": "late",
		"10 - message is sent outside the allowed window":       "late",
		"(#551) This person isn't available right now.":         "away",
		"190 - Error validating access token: secret":           "connection",
		"Request timed out, please try again later":             "",
		"anything 1000 else":                                    "",
	} {
		// Arrange
		r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42/messages": `{"payload":[{"id":5,"conversation_id":42,"message_type":1,
			"content":"a","status":"failed","content_attributes":{"external_error":"` + said + `"},"sender":{"type":"user","name":"Nok"}}]}`})

		// Act
		th, err := r.Messages(context.Background(), 3, 42, 0)

		// Assert
		if err != nil || len(th.Messages) != 1 || !th.Messages[0].Failed || th.Messages[0].Undelivered != want {
			t.Errorf("%s: %+v %v", said, th.Messages, err)
		}
	}
}

func TestCleanFileName(t *testing.T) {
	for given, want := range map[string]string{
		"แผนที่.pdf": "แผนที่.pdf", "../../etc/passwd": "passwd", `C:\Users\me\plan.pdf`: "plan.pdf", "a\r\nb\".pdf": "ab.pdf",
		"\u202egpj.exe": "gpj.exe", " . ": "", strings.Repeat("ก", 100) + ".pdf": strings.Repeat("ก", 40) + "…" + strings.Repeat("ก", 35) + ".pdf",
	} {
		if got := CleanFileName(given); got != want {
			t.Errorf("%q: %q, want %q", given, got, want)
		}
	}
}
