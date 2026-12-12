package bot

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/profile"
)

const (
	womanTone = `ใช้ "ค่ะ" และ "คะ" เสมอ ห้ามใช้ "ครับ"`
	manTone   = `ลงท้าย "ครับ"`
)

// voicedBot is newBot with one business profile and woman's-voice versions
// of the two fixed messages.
func voicedBot(l *fakeLLM, tone string, profileErr error) (*Bot, *fakeChatwoot, *memory.History) {
	cw := &fakeChatwoot{}
	b, h := newBot(cw, l)
	b.opts.Profiles = &fakeProfiles{byAccount: map[int64]profile.Profile{1: {AccountID: 1, Tone: tone}}, err: profileErr}
	b.opts.WomanMessages = map[string]string{
		"connecting you":        "ส่งต่อให้ทีมงานค่ะ",
		"sorry, connecting you": "ขออภัยค่ะ ส่งต่อให้ทีมงานนะคะ",
	}
	return b, cw, h
}

func TestFixedMessagesFollowTheBusinessVoice(t *testing.T) {
	cases := []struct {
		name string
		tone string
		err  error
		want string
	}{
		{"woman's tone", womanTone, nil, "msg:ส่งต่อให้ทีมงานค่ะ"},
		{"man's tone", manTone, nil, "msg:connecting you"},
		{"no profile", "", nil, "msg:connecting you"},
		{"profile store down", womanTone, errors.New("db down"), "msg:connecting you"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Arrange
			b, cw, _ := voicedBot(&fakeLLM{reply: "unused"}, c.tone, c.err)

			// Act
			b.Process(context.Background(), customerMsg("I want a human"))

			// Assert
			if got := cw.joined(); !strings.HasPrefix(got, c.want+" | ") {
				t.Fatalf("calls = %s, want it to start with %q", got, c.want)
			}
		})
	}
}

func TestFailureMessageFollowsAWomansVoice(t *testing.T) {
	// Arrange
	b, cw, _ := voicedBot(&fakeLLM{err: errors.New("model down")}, womanTone, nil)

	// Act
	b.Process(context.Background(), customerMsg("hi"))

	// Assert
	if got := cw.joined(); !strings.Contains(got, "msg:ขออภัยค่ะ ส่งต่อให้ทีมงานนะคะ") || strings.Contains(got, "msg:sorry") {
		t.Fatalf("calls = %s, want the woman's failure message only", got)
	}
}

func TestHeldReplyHandsOffInAWomansVoice(t *testing.T) {
	// Arrange
	b, cw, h := voicedBot(&fakeLLM{reply: "โอนเข้า 9952310946 ได้เลยค่ะ"}, womanTone, nil)

	// Act
	b.Process(context.Background(), customerMsg("โอนที่ไหนคะ"))

	// Assert
	got := cw.joined()
	if strings.Contains(got, "9952310946") || !strings.Contains(got, "msg:ส่งต่อให้ทีมงานค่ะ") {
		t.Fatalf("calls = %s, want the held reply replaced by the woman's handoff message", got)
	}
	turns := h.Get(1, 7)
	if last := turns[len(turns)-1]; last.Content != "ส่งต่อให้ทีมงานค่ะ" {
		t.Errorf("history ends with %q, want what the customer saw", last.Content)
	}
}

func TestModelRepliesAreNotRewritten(t *testing.T) {
	// Arrange
	b, cw, _ := voicedBot(&fakeLLM{reply: "connecting you"}, womanTone, nil)

	// Act
	b.Process(context.Background(), customerMsg("hi"))

	// Assert: only a fixed message is swapped, never the model's own words
	if got := cw.joined(); !strings.Contains(got, "msg:connecting you") {
		t.Fatalf("calls = %s, want the model's reply unchanged", got)
	}
}

func TestPreviewShowsTheWomansHandoffMessage(t *testing.T) {
	// Arrange
	b, _, _ := voicedBot(&fakeLLM{reply: "unused"}, womanTone, nil)

	// Act
	p := b.Preview(context.Background(), 1, 0, []memory.Turn{{Role: "user", Content: "human please"}})

	// Assert
	if !p.Handoff || p.Reply != "ส่งต่อให้ทีมงานค่ะ" {
		t.Fatalf("preview = %+v, want the woman's handoff message", p)
	}
}
