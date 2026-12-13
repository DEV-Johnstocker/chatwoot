package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
)

// A plot answer held only because it also talks about paying (the guard then
// counts every loose digit) is written once more without the payment part,
// and that reply goes through the same guard. Issue: DEV-Johnstocker/chatwoot#1.

const (
	plotsAndBank = "ตอนนี้ว่างแปลง 115-01 ราคา 990,000 บาท ขนาด 50 ตร.ว. แปลง D1.1 100 ตร.ว. ผ่อนตรงกับโครงการ ไม่ผ่านธนาคารค่ะ"
	plotsOnly    = "ตอนนี้ว่างแปลง 115-01 ราคา 990,000 บาท ขนาด 50 ตร.ว.ค่ะ"
)

func TestProcess_PlotAnswerHeldForPayingIsRewrittenOnce(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{replies: []string{plotsAndBank, plotsOnly}}
	b := stockBot(cw, l, hillStock())

	// Act
	b.Process(context.Background(), customerMsg("ตอนนี้มีทรัพย์อะไรบ้างครับ"))

	// Assert
	if l.calls != 2 {
		t.Fatalf("model calls = %d, want 2", l.calls)
	}
	if !strings.Contains(systemText(l.got), "leave out how to pay") {
		t.Fatalf("retry note missing:\n%s", systemText(l.got))
	}
	if !strings.Contains(cw.joined(), "msg:"+plotsOnly) || strings.Contains(cw.joined(), "handoff") {
		t.Fatalf("calls %s", cw.joined())
	}
	for _, m := range l.got {
		if strings.Contains(m.Content, "ไม่ผ่านธนาคาร") {
			t.Fatal("the held draft was sent back to the model")
		}
	}
}

func TestProcess_RewriteStillHeldHandsOff(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{replies: []string{plotsAndBank, plotsAndBank}}
	b := stockBot(cw, l, hillStock())

	// Act
	b.Process(context.Background(), customerMsg("ตอนนี้มีทรัพย์อะไรบ้างครับ"))

	// Assert
	if l.calls != 2 || !strings.Contains(cw.joined(), "handoff") || strings.Contains(cw.joined(), "ไม่ผ่านธนาคาร") {
		t.Fatalf("calls %d: %s", l.calls, cw.joined())
	}
}

func TestProcess_NoRewriteWhenTheHoldIsNotAboutPlots(t *testing.T) {
	cases := map[string]struct {
		reply string
		stock bool
	}{
		"unknown phone in a payment reply": {"แปลง 115-01 ว่างค่ะ โอนเข้า 0812345678 ได้เลย", true},
		"bank marker with no bank set":     {"แปลง 115-01 ว่างค่ะ โอนได้ที่ [[BANK]]", true},
		"no inventory listed":              {plotsAndBank, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			cw, l := &fakeChatwoot{}, &fakeLLM{replies: []string{c.reply, plotsOnly}}
			b, _ := newBot(cw, l)
			if c.stock {
				b = stockBot(cw, l, hillStock())
			}

			// Act
			b.Process(context.Background(), customerMsg("ตอนนี้มีทรัพย์อะไรบ้างครับ"))

			// Assert
			if l.calls != 1 || !strings.Contains(cw.joined(), "handoff") {
				t.Fatalf("calls %d: %s", l.calls, cw.joined())
			}
		})
	}
}

func TestProcess_SentReplyIsNotRewritten(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{replies: []string{plotsOnly, "second"}}
	b := stockBot(cw, l, hillStock())

	// Act
	b.Process(context.Background(), customerMsg("ตอนนี้มีทรัพย์อะไรบ้างครับ"))

	// Assert
	if l.calls != 1 || !strings.Contains(cw.joined(), "msg:"+plotsOnly) {
		t.Fatalf("calls %d: %s", l.calls, cw.joined())
	}
}

func TestPreview_PlotAnswerHeldForPayingIsRewrittenOnce(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{replies: []string{plotsAndBank, plotsOnly}}
	b := stockBot(cw, l, hillStock())

	// Act
	p := b.Preview(context.Background(), 1, 2, []memory.Turn{{Role: "user", Content: "ตอนนี้มีทรัพย์อะไรบ้างครับ"}})

	// Assert
	if p.Handoff || p.Reply != plotsOnly || l.calls != 2 {
		t.Fatalf("preview %+v calls %d", p, l.calls)
	}
}
