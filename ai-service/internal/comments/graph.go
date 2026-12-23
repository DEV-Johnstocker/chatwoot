package comments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/liquid"
)

// DefaultGraphVersion is the Graph API version used when none is set.
const DefaultGraphVersion = "v24.0"

// Graph sends private replies through Meta's Send API:
// POST /{page-id}/messages with recipient {comment_id}.
type Graph struct {
	BaseURL   string // https://graph.facebook.com/v24.0; tests point it elsewhere
	PageID    string
	PageToken string // a Page access token with pages_messaging (secret)
	Client    *http.Client
}

// SendError is Meta's refusal of a private reply.
type SendError struct {
	Code    int
	Message string
	// Permanent: Meta will never accept a reply to this comment (already
	// replied, too old, deleted, person unavailable).
	Permanent bool
}

func (e *SendError) Error() string {
	return fmt.Sprintf("meta refused the reply (code %d): %s", e.Code, e.Message)
}

// permanentCodes are Send API errors that a retry cannot fix.
// 10900: activity already replied to; 10903: activity can't be replied to
// (too old or deleted); 551: this person isn't available right now.
var permanentCodes = map[int]bool{10900: true, 10903: true, 551: true}

// SendPrivateReply sends text to the person who wrote commentID and returns
// Meta's message id ("" if Meta sent none), which Chatwoot later stores as
// the source_id of the echoed message. Chatwoot runs that echo as a template,
// like any outgoing message, so the text is made plain here too.
func (g *Graph) SendPrivateReply(ctx context.Context, commentID, text string) (string, error) {
	raw, err := g.post(ctx, "/"+url.PathEscape(g.PageID)+"/messages", map[string]any{
		"recipient": map[string]string{"comment_id": commentID},
		"message":   map[string]string{"text": liquid.Plain(text)},
	}, "send private reply")
	if err != nil {
		return "", err
	}
	var sent struct {
		MessageID string `json:"message_id"`
	}
	_ = json.Unmarshal(raw, &sent) // the reply went out either way; only the note needs the id
	return sent.MessageID, nil
}

// PostPublicReply answers the comment in public, as the Page, under the
// comment itself. It needs the pages_manage_engagement permission.
func (g *Graph) PostPublicReply(ctx context.Context, commentID, text string) error {
	_, err := g.post(ctx, "/"+url.PathEscape(commentID)+"/comments", map[string]string{"message": text}, "post public reply")
	return err
}

// post sends one JSON request to the Graph API and turns Meta's refusals
// into a SendError. It returns the body of a successful answer.
func (g *Graph) post(ctx context.Context, path string, payload any, what string) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	// The token goes in a header, never the URL, so it cannot reach a log.
	req.Header.Set("Authorization", "Bearer "+g.PageToken)
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		// Keep the host, not the full URL, out of logs and the admin page.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s via %s: %w", what, req.URL.Host, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 == 2 {
		return raw, nil
	}
	var e struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Error.Code == 0 {
		return nil, &SendError{Code: res.StatusCode, Message: http.StatusText(res.StatusCode)}
	}
	return nil, &SendError{Code: e.Error.Code, Message: clip(e.Error.Message, 300), Permanent: permanentCodes[e.Error.Code]}
}
