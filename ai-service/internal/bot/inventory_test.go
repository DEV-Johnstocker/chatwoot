package bot

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
)

type quote struct{ acct, conv, item, price int64 }

type fakeInventory struct {
	mu      sync.Mutex
	cat     inventory.Catalog
	err     error
	asked   []int64
	quotes  []quote
	quoteBy []string
}

func (f *fakeInventory) Catalog(_ context.Context, acct int64) (inventory.Catalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, acct)
	return f.cat, f.err
}

func (f *fakeInventory) RecordQuote(_ context.Context, acct, conv, item, price int64, by string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quotes = append(f.quotes, quote{acct, conv, item, price})
	f.quoteBy = append(f.quoteBy, by)
	return nil
}

func stockBot(cw *fakeChatwoot, l *fakeLLM, inv *fakeInventory) *Bot {
	b, _ := newBot(cw, l)
	b.opts.Inventory = inv
	return b
}

func hillStock() *fakeInventory {
	return &fakeInventory{cat: inventory.Catalog{
		Collections: []inventory.Collection{{ID: 1, AccountID: 1, Name: "Sample Hill", Kind: inventory.KindLand, SizeUnit: inventory.UnitSqWah}},
		Items: []inventory.Item{
			{ID: 10, AccountID: 1, CollectionID: 1, Code: "115-01", Group: "115", Size: 50, PriceBaht: 990000, Status: inventory.StatusAvailable},
			{ID: 11, AccountID: 1, CollectionID: 1, Code: "115-02", Group: "115", Size: 52.5, PriceBaht: 1050000, Status: inventory.StatusReserved},
		},
	}}
}

func TestProcess_InventoryGoesToTheModelAndQuotesAreRecorded(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "แปลง 115-02 ติดจองแล้วค่ะ แนะนำแปลง 115-01 ราคา 990,000 บาทค่ะ"}
	inv := hillStock()
	b := stockBot(cw, l, inv)

	// Act
	b.Process(context.Background(), customerMsg("แปลง 115-02 ราคาเท่าไร"))

	// Assert
	sys := systemText(l.got)
	if !strings.Contains(sys, "<inventory>") || !strings.Contains(sys, "115-02 · Phase 115 · 52.5 sq. wah · 1,050,000 baht") || !strings.Contains(sys, "RESERVED") {
		t.Fatalf("inventory not in the prompt:\n%s", sys)
	}
	if len(inv.asked) != 1 || inv.asked[0] != 1 {
		t.Fatalf("catalog asked for %v", inv.asked)
	}
	// Only 115-01: it is available and the reply gave its price on its line.
	// 115-02 is reserved, so naming it is not a quote.
	if len(inv.quotes) != 1 || inv.quotes[0] != (quote{1, 7, 10, 990000}) || inv.quoteBy[0] != "bot" {
		t.Fatalf("quotes %+v by %v", inv.quotes, inv.quoteBy)
	}
	if !strings.Contains(cw.joined(), "msg:แปลง 115-02") {
		t.Fatalf("calls %s", cw.joined())
	}
}

func TestProcess_ListedPriceWithoutCurrencyIsNotHeld(t *testing.T) {
	// Arrange: a seven-digit price with no "บาท" on its line looks like an
	// account number to the guard unless it is the listed item's price.
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "115-02 ราคา 1050000 ค่ะ"}
	b := stockBot(cw, l, hillStock())

	// Act
	b.Process(context.Background(), customerMsg("115-02 เท่าไร"))

	// Assert
	if !strings.Contains(cw.joined(), "msg:115-02 ราคา 1050000 ค่ะ") || strings.Contains(cw.joined(), "handoff") {
		t.Fatalf("calls %s", cw.joined())
	}
}

func TestProcess_OtherLongNumbersAreStillHeld(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "โทร 0812345678 ได้เลยค่ะ"}
	b := stockBot(cw, l, hillStock())

	// Act
	b.Process(context.Background(), customerMsg("115-02 เท่าไร"))

	// Assert
	if strings.Contains(cw.joined(), "0812345678") || !strings.Contains(cw.joined(), "handoff") {
		t.Fatalf("calls %s", cw.joined())
	}
}

func TestProcess_InventoryErrorTellsModelNotToGuessAndStillReplies(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "ขอเช็กให้นะคะ"}
	inv := &fakeInventory{err: errors.New("db down")}
	b := stockBot(cw, l, inv)

	// Act
	b.Process(context.Background(), customerMsg("115-01 ว่างไหม"))

	// Assert
	if !strings.Contains(systemText(l.got), "live inventory (items, their status and prices) is unavailable") {
		t.Fatalf("prompt:\n%s", systemText(l.got))
	}
	if !strings.Contains(cw.joined(), "msg:ขอเช็กให้นะคะ") || len(inv.quotes) != 0 {
		t.Fatalf("calls %s quotes %v", cw.joined(), inv.quotes)
	}
}

func TestProcess_BusinessWithoutInventoryGetsNoBlock(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "สวัสดีค่ะ"}
	b := stockBot(cw, l, &fakeInventory{})

	// Act
	b.Process(context.Background(), customerMsg("สวัสดี"))

	// Assert: the shared prompt and the customer only, as without inventory.
	if len(l.got) != 2 || strings.Contains(systemText(l.got), "inventory") {
		t.Fatalf("messages %+v", l.got)
	}
}

func TestProcess_UnlistedItemNamedInReplyIsNotRecorded(t *testing.T) {
	// Arrange: the customer names 115-01 (available, so no alternatives);
	// the reply also names 115-02, which the prompt did not list.
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "115-01 ราคา 990,000 บาทค่ะ ส่วน 115-02 ขอเช็กให้นะคะ"}
	inv := hillStock()
	b := stockBot(cw, l, inv)

	// Act
	b.Process(context.Background(), customerMsg("115-01 เท่าไร"))

	// Assert
	if len(inv.quotes) != 1 || inv.quotes[0].item != 10 {
		t.Fatalf("quotes %+v", inv.quotes)
	}
}

func TestPreview_ShowsInventoryButRecordsNoQuote(t *testing.T) {
	// Arrange: the /admin test page must not write quotes for a test chat.
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "115-01 ราคา 990,000 บาทค่ะ"}
	inv := hillStock()
	b := stockBot(cw, l, inv)

	// Act
	p := b.Preview(context.Background(), 1, 0, []memory.Turn{{Role: "user", Content: "115-01 เท่าไร"}})

	// Assert
	if !strings.Contains(systemText(l.got), "115-01 · Phase 115") || len(inv.quotes) != 0 || p.Reply == "" {
		t.Fatalf("preview %+v quotes %v", p, inv.quotes)
	}
}

func TestProcess_ReplyWithHandoffStillRecordsItsQuote(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "115-01 ราคา 990,000 บาทค่ะ ขอให้ทีมงานช่วยนัดดูที่ดินนะคะ [[HANDOFF]]"}
	inv := hillStock()
	b := stockBot(cw, l, inv)

	// Act
	b.Process(context.Background(), customerMsg("115-01 ราคาเท่าไร อยากไปดู"))

	// Assert
	if !strings.Contains(cw.joined(), "handoff") || len(inv.quotes) != 1 || inv.quotes[0].item != 10 {
		t.Fatalf("calls %s quotes %+v", cw.joined(), inv.quotes)
	}
}

type slowInventory struct{ fakeInventory }

func (s *slowInventory) Catalog(ctx context.Context, acct int64) (inventory.Catalog, error) {
	<-ctx.Done() // a stuck query: only the read's own deadline ends it
	return inventory.Catalog{}, ctx.Err()
}

func TestProcess_SlowInventoryDoesNotEatTheReplyBudget(t *testing.T) {
	// Arrange
	cw, l := &fakeChatwoot{}, &fakeLLM{reply: "ขอเช็กให้นะคะ"}
	b, _ := newBot(cw, l)
	b.opts.Inventory = &slowInventory{}
	b.opts.Timeout = 10 * time.Second
	inventoryTimeout = 50 * time.Millisecond
	t.Cleanup(func() { inventoryTimeout = defaultInventoryTimeout })

	// Act
	start := time.Now()
	b.Process(context.Background(), customerMsg("D7 เท่าไร"))

	// Assert
	if time.Since(start) > 5*time.Second || !strings.Contains(cw.joined(), "msg:ขอเช็กให้นะคะ") {
		t.Fatalf("took %s, calls %s", time.Since(start), cw.joined())
	}
	if !strings.Contains(systemText(l.got), "unavailable") {
		t.Fatal("the model was not told the inventory is unavailable")
	}
}
