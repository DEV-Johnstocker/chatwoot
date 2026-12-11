package bot

// The live inventory in a reply: the items and prices the business keeps on
// /admin/inventory, put before the conversation so the bot quotes the table
// instead of a stale knowledge row, and the items a sent reply named,
// recorded with the price quoted. Issue: DEV-Johnstocker/chatwoot#1.

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/inventory"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/memory"
)

// InventoryReader is the part of the inventory store the bot uses.
type InventoryReader interface {
	Catalog(ctx context.Context, acct int64) (inventory.Catalog, error)
	RecordQuote(ctx context.Context, acct, conversationID, itemID, price int64, by string) error
}

// inventoryTurns is how many recent customer messages name the items.
const inventoryTurns = 3

// quotedBy marks a quote the bot made, apart from staff quotes.
const quotedBy = "bot"

// defaultInventoryTimeout bounds the inventory read, so a slow database
// costs the reply its live prices, not its whole time budget.
const defaultInventoryTimeout = 2 * time.Second

var inventoryTimeout = defaultInventoryTimeout // tests shorten it

// inventoryPrompt is the inventory block for this message ("" when the
// business keeps no inventory) and the items written out in it.
func (b *Bot) inventoryPrompt(ctx context.Context, log *slog.Logger, acct int64, history []memory.Turn) (string, []inventory.Item) {
	if b.opts.Inventory == nil {
		return "", nil
	}
	readCtx, cancel := context.WithTimeout(ctx, inventoryTimeout)
	defer cancel()
	cat, err := b.opts.Inventory.Catalog(readCtx, acct)
	if err != nil {
		log.Error("inventory read failed", "error", err)
		return inventory.Prompt(inventory.View{}, err), nil
	}
	v := inventory.BotView(cat, recentCustomer(history, inventoryTurns))
	if v.Prompt != "" {
		log.Debug("inventory added", "collections", len(cat.Collections), "items_listed", len(v.Listed))
	}
	return inventory.Prompt(v, nil), v.Listed
}

// recentCustomer is the latest n customer messages, newest last.
func recentCustomer(history []memory.Turn, n int) []string {
	var out []string
	for i := len(history) - 1; i >= 0 && len(out) < n; i-- {
		if history[i].Role == "user" {
			out = append([]string{history[i].Content}, out...)
		}
	}
	return out
}

// recordQuotes keeps each listed item the sent reply quoted (inventory.Quoted:
// available, code and price on one line) at its price. A failure only loses
// the record, so it is logged.
func (b *Bot) recordQuotes(log *slog.Logger, acct, conv int64, listed []inventory.Item, reply string) {
	if b.opts.Inventory == nil || len(listed) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, it := range listed {
		if !inventory.Quoted(reply, it) {
			continue
		}
		if err := b.opts.Inventory.RecordQuote(ctx, acct, conv, it.ID, it.PriceBaht, quotedBy); err != nil {
			log.Warn("inventory quote not recorded", "item_id", it.ID, "error", err)
		}
	}
}

// allowStock lets a reply carry the listed items' prices: a price of seven
// digits or more written without a currency still counts as the business's.
func (g *guard) allowStock(listed []inventory.Item) {
	for _, it := range listed {
		g.numbers[strconv.FormatInt(it.PriceBaht, 10)] = true
		if per := it.PricePerUnit(); per > 0 {
			g.numbers[strconv.FormatInt(per, 10)] = true
		}
	}
	g.stock = listed
}
