package chatwoot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inbox"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/turns"
)

// Reading chats for the Inbox page. The answers follow Chatwoot's own views
// (app/views/api/v1). Issue: DEV-Johnstocker/chatwoot#1

type asked struct {
	method, path, query, token string
	body                       map[string]any
}

// inboxServer answers each path with one reply and keeps what was asked.
func inboxServer(t *testing.T, replies map[string]string) (*InboxReader, *[]asked) {
	t.Helper()
	var mu sync.Mutex
	var got []asked
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := asked{method: r.Method, path: r.URL.Path, query: r.URL.Query().Encode(), token: r.Header.Get("api_access_token")}
		if b, _ := io.ReadAll(r.Body); len(b) > 0 {
			_ = json.Unmarshal(b, &a.body)
		}
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
		reply, ok := replies[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			reply = `{"error":"Resource could not be found"}`
		}
		if code, rest, ok := strings.Cut(reply, "|"); ok && len(code) == 3 {
			var n int
			_, _ = fmt.Sscan(code, &n)
			w.WriteHeader(n)
			reply = rest
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return NewInboxReader(srv.URL, "reader-token", turns.New(5)), &got
}

const oneChat = `{"id":42,"account_id":3,"inbox_id":31,"status":"open","waiting_since":1000,"last_activity_at":1200,"created_at":900,
	"meta":{"channel":"Channel::FacebookPage","sender":{"id":9,"name":"สมชาย ใจดี","phone_number":"+66800000000","email":"x@example.com"},
		"assignee":{"id":70,"name":"คุณนก"},"assignee_type":"User"},
	"messages":[{"id":5,"message_type":2,"content":"Conversation was marked open"}],
	"last_non_activity_message":{"id":4,"conversation_id":42,"message_type":0,"content":"ขอนัดดูแปลง","attachments":[{"id":1,"file_type":"image"}]}}`

func TestInboxList_AsksOneFilterAndReadsChats(t *testing.T) {
	// Arrange
	const path = "/api/v1/accounts/3/conversations/filter"
	r, got := inboxServer(t, map[string]string{path: `{"meta":{"all_count":61},"payload":[` + oneChat + `]}`})

	// Act
	page, err := r.List(context.Background(), 3, inbox.Query{Statuses: []string{"open", "pending"}, Inboxes: []int64{31, 33}, Assignee: 70, IDs: []int64{42}, Longest: true, Page: 2})

	// Assert
	if err != nil || page.Total != 61 || len(page.Chats) != 1 {
		t.Fatalf("page %+v err %v", page, err)
	}
	c := page.Chats[0]
	if c.ID != 42 || c.AccountID != 3 || c.InboxID != 31 || c.Channel != inbox.Messenger || c.Name != "สมชาย ใจดี" || c.Phone != "+66800000000" ||
		c.AssigneeID != 70 || c.Assignee != "คุณนก" || c.WaitingSince.Unix() != 1000 || c.LastActivity.Unix() != 1200 ||
		c.LastText != "ขอนัดดูแปลง" || !c.LastIncoming || c.LastFile != "image" {
		t.Fatalf("chat %+v", c)
	}
	a := (*got)[0]
	if len(*got) != 1 || a.method != "POST" || a.path != path || a.query != "page=2&sort_by=waiting_since_asc" || a.token != "reader-token" {
		t.Fatalf("asked %+v", *got)
	}
	var keys []string
	conditions := a.body["payload"].([]any)
	for i, raw := range conditions {
		q := raw.(map[string]any)
		keys = append(keys, fmt.Sprint(q["attribute_key"], q["values"]))
		if last := i == len(conditions)-1; (q["query_operator"] == nil) != last || q["filter_operator"] != "equal_to" {
			t.Errorf("condition %d: %v", i, q)
		}
	}
	if fmt.Sprint(keys) != "[status[open pending] inbox_id[31 33] assignee_id[70] display_id[42]]" {
		t.Errorf("conditions %v", keys)
	}
}

func TestInboxList_LeavesOutAnotherBusiness(t *testing.T) {
	// Arrange: whatever Chatwoot answers, only this business's chats pass.
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/4/conversations/filter": `{"meta":{"all_count":1},"payload":[` + oneChat + `]}`,
		"/api/v1/accounts/4/conversations/42": oneChat})

	// Act
	page, err := r.List(context.Background(), 4, inbox.Query{Statuses: []string{"open"}})
	_, errChat := r.Chat(context.Background(), 4, 42)

	// Assert
	if err != nil || len(page.Chats) != 0 || !errors.Is(errChat, inbox.ErrNotFound) {
		t.Fatalf("page %+v %v, chat %v", page, err, errChat)
	}
}

func TestInboxChat_BotAsAssigneeIsNobody(t *testing.T) {
	// Arrange: a bot's id can equal a person's.
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42": strings.Replace(oneChat, `"assignee_type":"User"`, `"assignee_type":"AgentBot"`, 1)})

	// Act
	c, err := r.Chat(context.Background(), 3, 42)

	// Assert
	if err != nil || c.AssigneeID != 0 || c.Assignee != "" {
		t.Fatalf("chat %+v err %v", c, err)
	}
}

func TestInboxChat_PreviewOfAHandedOverChat(t *testing.T) {
	// Arrange: the newest message is the bot's note to staff.
	note := `"last_non_activity_message":{"id":4,"message_type":1,"private":true,"sender":{"type":"agent_bot"},"content":"🙋 **ลูกค้าขอคุยกับทีมงาน** · สรุปจากบอท\n\n- **เหตุผล:** ลูกค้าขอนัดหมาย\n- **ลูกค้าต้องการ:** ดูแปลง A-05 วันเสาร์\n\nai-handoff:customer-request"}}`
	head, _, _ := strings.Cut(oneChat, `"last_non_activity_message"`)
	secret := head + `"last_non_activity_message":{"id":4,"message_type":1,"private":true,"sender":{"type":"user"},"content":"ลูกค้าคนนี้ต่อราคาเก่ง"}}`
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42": head + note, "/api/v1/accounts/3/conversations/43": strings.Replace(secret, `"id":42`, `"id":43`, 1)})

	// Act
	handed, err := r.Chat(context.Background(), 3, 42)
	noted, err2 := r.Chat(context.Background(), 3, 43)

	// Assert
	if err != nil || handed.LastText != "ดูแปลง A-05 วันเสาร์" || handed.LastIncoming || !handed.NeedsPerson() {
		t.Errorf("handed over: %+v %v", handed, err)
	}
	if err2 != nil || noted.LastText != "" || noted.LastSender != inbox.Event || noted.NoteID != 4 || handed.NoteID != 0 {
		t.Errorf("a private note is not a preview: %+v %v", noted, err2)
	}
}

func TestInboxReader_WhatARefusalMeans(t *testing.T) {
	for name, c := range map[string]struct {
		reply string
		call  func(*InboxReader) error
		want  error
	}{
		"no such chat":                     {"404|{}", func(r *InboxReader) error { _, err := r.Chat(context.Background(), 3, 42); return err }, inbox.ErrNotFound},
		"a chat it may not see":            {`401|{"error":"You are not authorized to do this action"}`, func(r *InboxReader) error { _, err := r.Chat(context.Background(), 3, 42); return err }, inbox.ErrNotFound},
		"business not connected":           {`401|{"error":"You are not authorized to access this account"}`, func(r *InboxReader) error { _, err := r.List(context.Background(), 3, inbox.Query{}); return err }, inbox.ErrNotConnected},
		"no such business":                 {"404|{}", func(r *InboxReader) error { _, err := r.Inboxes(context.Background(), 3); return err }, inbox.ErrNotConnected},
		"the token is not one, for a chat": {`401|{"error":"Invalid Access Token"}`, func(r *InboxReader) error { _, err := r.Chat(context.Background(), 3, 42); return err }, inbox.ErrReaderRefused},
		"the token is not one, for a list": {`401|{"error":"Invalid Access Token"}`, func(r *InboxReader) error { _, err := r.List(context.Background(), 3, inbox.Query{}); return err }, inbox.ErrReaderRefused},
		"the token did not arrive":         {`401|{"errors":["You need to sign in or sign up before continuing."]}`, func(r *InboxReader) error { _, err := r.Inboxes(context.Background(), 3); return err }, inbox.ErrReaderRefused},
		"something in front of Chatwoot":   {"401|<html>401</html>", func(r *InboxReader) error { _, err := r.Chat(context.Background(), 3, 42); return err }, inbox.ErrReaderRefused},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42": c.reply, "/api/v1/accounts/3/conversations/filter": c.reply, "/api/v1/accounts/3/inboxes": c.reply})

			// Act
			err := c.call(r)

			// Assert
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
	// Arrange
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42": "500|secret customer text"})

	// Act
	_, err := r.Chat(context.Background(), 3, 42)

	// Assert
	if err == nil || errors.Is(err, inbox.ErrNotFound) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("an outage is not a missing chat, and its text is not for the log: %v", err)
	}
}

func TestInboxReader_NeverFollowsARedirectWithTheToken(t *testing.T) {
	// Arrange
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()

	// Act
	_, err := NewInboxReader(srv.URL, "reader-token", turns.New(5)).Chat(context.Background(), 3, 42)

	// Assert
	if err == nil || leaked {
		t.Fatalf("err %v, followed %v", err, leaked)
	}
}

func TestInboxCount_IsOnlyACount(t *testing.T) {
	// Arrange
	r, got := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/meta": `{"meta":{"mine_count":0,"all_count":12}}`})

	// Act
	n, err := r.Count(context.Background(), 3, "pending", []int64{31, 33})

	// Assert
	if err != nil || n != 12 || (*got)[0].query != "assignee_type=all&inbox_id%5B%5D=31&inbox_id%5B%5D=33&status=pending" {
		t.Fatalf("n %d err %v asked %+v", n, err, *got)
	}
}

func TestInboxes_KnowTheirChannel(t *testing.T) {
	// Arrange
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/inboxes": `{"payload":[{"id":1,"channel_type":"Channel::FacebookPage"},{"id":2,"channel_type":"Channel::Line"},
		{"id":3,"channel_type":"Channel::WebWidget"},{"id":4,"channel_type":"Channel::Api"},{"id":5,"channel_type":"Channel::Instagram"},{"id":6,"channel_type":"Channel::Tiktok"}]}`})

	// Act
	got, err := r.Inboxes(context.Background(), 3)

	// Assert
	want := []inbox.Inbox{{ID: 1, Channel: inbox.Messenger}, {ID: 2, Channel: inbox.LINE}, {ID: 3, Channel: inbox.Website}, {ID: 4, Channel: inbox.Other}, {ID: 5, Channel: inbox.Instagram}, {ID: 6, Channel: inbox.TikTok}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %+v err %v", got, err)
	}
}

const threadJSON = `{"payload":[
	{"id":10,"conversation_id":42,"message_type":0,"content":"มีแปลงว่างไหม","created_at":100,"sender":{"type":"contact","name":"สมชาย"},
		"attachments":[{"id":7,"file_type":"image","data_url":"https://chat.example.com/rails/active_storage/blobs/redirect/abc/%E0%B8%A3%E0%B8%B9%E0%B8%9B.jpg","thumb_url":"https://chat.example.com/rails/active_storage/representations/redirect/x/y.jpg","file_size":1200}]},
	{"id":11,"conversation_id":42,"message_type":1,"content":"มีค่ะ","created_at":101,"sender":{"type":"agent_bot","name":"Pronto Bot"}},
	{"id":12,"conversation_id":42,"message_type":1,"private":true,"content":"🙋 **ลูกค้าขอคุยกับทีมงาน** · สรุปจากบอท\n\n- **เหตุผล:** ลูกค้าขอนัดหมาย\n\nai-handoff:customer-request","created_at":102,"sender":{"type":"agent_bot"}},
	{"id":13,"conversation_id":42,"message_type":2,"content":"Conversation was marked open by Bot","created_at":103,"content_attributes":{"activity":{"type":"conversation_status_changed","status":"open"}}},
	{"id":14,"conversation_id":42,"message_type":2,"content":"Bot added bot-handoff","created_at":103},
	{"id":15,"conversation_id":42,"message_type":1,"private":true,"content":"ห้ามลดราคา ถาม [@Nok](mention://user/70/Nok)","created_at":104,"sender":{"id":70,"type":"user","name":"คุณนก"},"attachments":[{"id":8,"file_type":"file","data_url":"https://chat.example.com/rails/active_storage/x"}]},
	{"id":151,"conversation_id":42,"message_type":1,"private":true,"content":"✅ ส่งแล้ว #7","created_at":104,"content_attributes":{"in_reply_to":15},"sender":{"id":70,"type":"agent_bot","name":"Pronto Bot"}},
	{"id":152,"conversation_id":42,"message_type":1,"private":true,"content":"a technical note","created_at":104,"content_attributes":{"in_reply_to":"<a@b>"},"sender":{"id":70,"type":"agent_bot"}},
	{"id":16,"conversation_id":42,"message_type":1,"content":"สวัสดีค่ะ","created_at":105,"status":"failed","sender":{"type":"user","name":"Nok Full","available_name":"คุณนก"}},
	{"id":17,"conversation_id":42,"message_type":1,"content":"จากเพจ","created_at":106,"content_attributes":{"external_echo":true}},
	{"id":18,"conversation_id":42,"message_type":3,"content":"ขอบคุณที่ติดต่อเรา","created_at":107},
	{"id":19,"conversation_id":42,"message_type":0,"content":"This message was deleted","created_at":108,"content_attributes":{"deleted":true}},
	{"id":20,"conversation_id":42,"message_type":2,"content":"Conversation was resolved","created_at":900,"content_attributes":{"activity":{"type":"conversation_status_changed","status":"resolved"}}},
	{"id":21,"conversation_id":99,"message_type":0,"content":"another chat","created_at":901}]}`

func TestInboxMessages_WhoSaidWhat(t *testing.T) {
	// Arrange
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42/messages": threadJSON})

	// Act
	th, err := r.Messages(context.Background(), 3, 42, 0)

	// Assert: Chatwoot's own housekeeping is left out.
	var got []string
	for _, m := range th.Messages {
		got = append(got, fmt.Sprint(m.ID, " ", m.From, " ", m.Who, "|", m.Text, "|", m.Event, m.Reason, m.Because, m.Failed, m.Deleted))
	}
	want := []string{
		"10 0 สมชาย|มีแปลงว่างไหม|false false", "11 1 |มีค่ะ|false false",
		"12 4 ||handoffcustomer-requestลูกค้าขอนัดหมายfalse false", "16 2 คุณนก|สวัสดีค่ะ|true false",
		"17 2 |จากเพจ|false false", "18 3 |ขอบคุณที่ติดต่อเรา|false false", "19 0 ||false true", "20 4 ||resolvedfalse false"}
	want = slices.Insert(want, 3, "15 5 คุณนก|ห้ามลดราคา ถาม @Nok|false false", "151 5 |✅ ส่งแล้ว #7|false false")
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("err %v, got\n%s\nwant\n%s", err, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if note, answer := th.Messages[3], th.Messages[4]; note.By != 70 || note.Answers != 0 || answer.By != 0 || answer.Answers != 15 {
		t.Fatalf("note %+v, answer %+v", note, answer)
	}
	f := th.Messages[0].Files[0]
	if f.ID != 7 || f.Kind != "image" || f.Name != "รูป.jpg" || f.Size != 1200 || f.URL == "" || f.Small == "" || th.Earlier != 0 {
		t.Fatalf("file %+v earlier %d", f, th.Earlier)
	}
}

func TestInboxMessages_EarlierPage(t *testing.T) {
	// Arrange: a full page has more before it.
	var list []string
	for i := range 20 {
		list = append(list, fmt.Sprintf(`{"id":%d,"conversation_id":42,"message_type":0,"content":"m"}`, 100+i))
	}
	r, got := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42/messages": `{"payload":[` + strings.Join(list, ",") + `]}`})

	// Act
	th, err := r.Messages(context.Background(), 3, 42, 500)

	// Assert
	if err != nil || th.Earlier != 100 || len(th.Messages) != 20 || (*got)[0].query != "before=500" {
		t.Fatalf("earlier %d, %d messages, asked %+v, err %v", th.Earlier, len(th.Messages), *got, err)
	}
}

func TestInboxMessage_OnlyThatOneOfThatChat(t *testing.T) {
	// Arrange
	r, got := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/42/messages": threadJSON})
	ctx := context.Background()

	// Act
	m, err := r.Message(ctx, 3, 42, 10)
	note, errNote := r.Message(ctx, 3, 42, 15)
	_, bots := r.Message(ctx, 3, 42, 12)
	_, other := r.Message(ctx, 3, 42, 21)
	_, deleted := r.Message(ctx, 3, 42, 19)
	_, missing := r.Message(ctx, 3, 42, 77)

	// Assert
	if err != nil || m.ID != 10 || len(m.Files) != 1 || (*got)[0].query != "after=10&before=11" {
		t.Fatalf("message %+v err %v asked %+v", m, err, (*got)[0])
	}
	if errNote != nil || note.From != inbox.Note || note.By != 70 || len(note.Files) != 1 {
		t.Errorf("a note of staff can hold a file for the team: %+v %v", note, errNote)
	}
	for name, err := range map[string]error{"the bot's note": bots, "another chat's": other, "deleted": deleted, "missing": missing} {
		if !errors.Is(err, inbox.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestInboxFind_NamesFirstThenWords(t *testing.T) {
	// Arrange
	names, words := "/api/v1/accounts/3/search/conversations", "/api/v1/accounts/3/conversations/search"
	r, got := inboxServer(t, map[string]string{
		names: `{"payload":{"conversations":[{"id":5,"account_id":3},{"id":6,"account_id":4}]}}`,
		words: `{"payload":[{"id":7,"account_id":3},{"id":5,"account_id":3},{"id":8,"account_id":4}]}`})
	onlyNames, _ := inboxServer(t, map[string]string{names: `{"payload":{"conversations":[{"id":5,"account_id":3}]}}`, words: "500|slow"})

	// Act
	ids, err := r.Find(context.Background(), 3, "ส ม&x=1", true)
	some, err2 := onlyNames.Find(context.Background(), 3, "x", true)

	// Assert
	if err != nil || !slices.Equal(ids.IDs, []int64{5, 7}) || ids.Missed != nil || ids.More || len(*got) != 2 {
		t.Fatalf("ids %v err %v", ids, err)
	}
	for _, a := range *got {
		if a.query != "q=%E0%B8%AA+%E0%B8%A1%26x%3D1" {
			t.Errorf("query %q", a.query)
		}
	}
	if err2 != nil || !slices.Equal(some.IDs, []int64{5}) || some.Missed == nil {
		t.Fatalf("names alone: %v %v", some, err2)
	}
}

// The search of messages finds chats by private notes too and does not say so.
func TestInboxFind_NamesOnlyNeverLooksInMessages(t *testing.T) {
	// Arrange
	names, words := "/api/v1/accounts/3/search/conversations", "/api/v1/accounts/3/conversations/search"
	r, got := inboxServer(t, map[string]string{names: `{"payload":{"conversations":[{"id":5,"account_id":3}]}}`, words: `{"payload":[{"id":7,"account_id":3}]}`})

	// Act
	found, err := r.Find(context.Background(), 3, "x", false)

	// Assert
	if err != nil || !slices.Equal(found.IDs, []int64{5}) || found.More || found.Missed != nil || len(*got) != 1 || (*got)[0].path != names {
		t.Fatalf("found %+v %v, asked %+v", found, err, *got)
	}
}

// thai is a message of n letters, three bytes each: Chatwoot takes 150,000.
func thai(n int) string { return strings.Repeat("ก", n) }

func TestInboxReader_LongMessagesBlockNothing(t *testing.T) {
	// Arrange: Chatwoot repeats the last message of every chat in its list.
	var rows, lines []string
	for i := range 25 {
		m := fmt.Sprintf(`{"id":%d,"conversation_id":42,"message_type":0,"content":"%s"}`, i+1, thai(150_000))
		rows = append(rows, fmt.Sprintf(`{"id":%d,"account_id":3,"status":"open","messages":[%s],"last_non_activity_message":%s}`, i+1, m, m))
		lines = append(lines, m)
	}
	r, _ := inboxServer(t, map[string]string{
		"/api/v1/accounts/3/conversations/filter":      `{"meta":{"all_count":25},"payload":[` + strings.Join(rows, ",") + `]}`,
		"/api/v1/accounts/3/conversations/1":           rows[0],
		"/api/v1/accounts/3/conversations/42/messages": `{"meta":{"x":1},"payload":[` + strings.Join(lines[:20], ",") + `]}`,
		"/api/v1/accounts/3/search/conversations":      `{"payload":{"conversations":[` + strings.Join(rows[:15], ",") + `]}}`,
		"/api/v1/accounts/3/conversations/search":      `{"meta":{},"payload":[` + strings.Join(rows, ",") + `]}`})
	ctx := context.Background()

	// Act
	list, errList := r.List(ctx, 3, inbox.Query{Statuses: []string{"open"}})
	chat, errChat := r.Chat(ctx, 3, 1)
	thread, errThread := r.Messages(ctx, 3, 42, 0)
	found, errFind := r.Find(ctx, 3, "ก", true)

	// Assert: everything is there, and only what is shown is kept.
	if errList != nil || len(list.Chats) != 25 || list.Total != 25 || len(list.Chats[0].LastText) > 5000 || list.Chats[0].LastText == "" {
		t.Errorf("list: %d chats, preview %d bytes, err %v", len(list.Chats), len(chat.LastText), errList)
	}
	if errChat != nil || len(chat.LastText) > 5000 {
		t.Errorf("chat: preview %d bytes, err %v", len(chat.LastText), errChat)
	}
	if errThread != nil || len(thread.Messages) != 20 || !thread.Messages[0].Cut || len(thread.Messages[0].Text) > 100_000 || thread.Messages[0].Text == "" {
		t.Errorf("thread: %d messages, err %v", len(thread.Messages), errThread)
	}
	if errFind != nil || found.Missed != nil || len(found.IDs) != 25 || !found.More {
		t.Errorf("search: %d ids, more %v, missed %v, err %v", len(found.IDs), found.More, found.Missed, errFind)
	}
}

func TestInboxReader_AnEndlessAnswerStops(t *testing.T) {
	// Arrange
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"payload":[{"id":1,"account_id":3,"x":"`)
		for block := strings.Repeat("x", 1<<20); ; {
			if _, err := io.WriteString(w, block); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	// Act
	_, err := NewInboxReader(srv.URL, "t", turns.New(5)).List(context.Background(), 3, inbox.Query{})

	// Assert
	if !errors.Is(err, inbox.ErrTooLong) {
		t.Fatalf("err %v", err)
	}
}

func TestInboxReader_OneOddChatDoesNotHideTheOthers(t *testing.T) {
	// Arrange
	r, _ := inboxServer(t, map[string]string{"/api/v1/accounts/3/conversations/filter": `{"meta":{"all_count":2},"payload":[{"id":7,"account_id":3,"status":"open","waiting_since":"soon"},` + oneChat + `]}`})

	// Act
	page, err := r.List(context.Background(), 3, inbox.Query{})

	// Assert
	if err != nil || len(page.Chats) != 2 || page.Chats[0].ID != 7 || page.Chats[1].ID != 42 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestInboxReader_AsksFewThingsAtOnce(t *testing.T) {
	// Arrange
	var now, most atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n := now.Add(1); n > most.Load() {
			most.Store(n)
		}
		time.Sleep(5 * time.Millisecond)
		now.Add(-1)
		_, _ = io.WriteString(w, `{"payload":[]}`)
	}))
	defer srv.Close()
	r := NewInboxReader(srv.URL, "t", turns.New(5))
	var wg sync.WaitGroup
	var failed atomic.Int32

	// Act
	for range 30 {
		wg.Go(func() {
			if _, err := r.Inboxes(context.Background(), 3); err != nil {
				failed.Add(1)
			}
		})
	}
	wg.Wait()

	// Assert: Chatwoot answers five requests at a time in PRODUCTION, for everybody.
	if failed.Load() != 0 || most.Load() > 2 {
		t.Fatalf("%d failed, %d at once", failed.Load(), most.Load())
	}
}

func TestInboxReader_LeavesRequestsForTheBot(t *testing.T) {
	// Arrange
	r, got := inboxServer(t, map[string]string{"/api/v1/accounts/3/inboxes": `{"payload":[]}`})
	r.budget = 5
	var err error

	// Act
	for range 9 {
		_, err = r.Inboxes(context.Background(), 3)
	}

	// Assert
	if !errors.Is(err, inbox.ErrBusy) || len(*got) != 5 {
		t.Fatalf("%d requests, err %v", len(*got), err)
	}
}
