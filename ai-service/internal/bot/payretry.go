package bot

// One rewrite for a plot answer held for talking about paying. In a reply
// about paying (ธนาคาร, โอน, ชำระ...) the guard counts every loose digit, so a
// correct list of plots that also said "ผ่อนตรง ไม่ผ่านธนาคาร" was held and
// the chat handed to staff. The guard stays as strict as it is: the model is
// asked once more for the same answer without the payment part, and that
// reply goes through the same check. Issue: DEV-Johnstocker/chatwoot#1.

import (
	"context"
	"log/slog"
	"time"

	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/llm"
	"github.com/DEV-Johnstocker/chatwoot/ai-service/internal/trace"
)

// payRetryNote asks for the answer again without the payment part. The held
// draft is not sent back: it may hold a number.
const payRetryNote = "Your last draft for this message was not sent: it talked about paying next to many numbers. " +
	"Write the reply to the customer's latest message again, the same way, but leave out how to pay " +
	"(bank, transfer, deposit, account or PromptPay). Keep the items, sizes and prices."

// retryWithoutPaying returns res, or, when the guard holds it only for
// talking about paying next to the listed stock, the model's one rewrite
// without the payment part. A failed rewrite keeps res, which is then held
// and handed off as before.
func (b *Bot) retryWithoutPaying(ctx context.Context, log *slog.Logger, acct int64, messages []llm.Message, res llm.Result, g guard, gen *trace.Generation, customer string) llm.Result {
	text, _ := SplitHandoff(res.Content)
	if _, ok := g.check(text); ok || !g.payingOnly(text) {
		return res
	}
	retry := append(append([]llm.Message{}, messages...), llm.Message{Role: "system", Content: payRetryNote})
	started := time.Now()
	again, err := b.opts.LLM.Complete(ctx, retry)
	gen.End = time.Now()
	gen.InputTokens += again.PromptTokens
	gen.OutputTokens += again.CompletionTokens
	if err != nil {
		log.Warn("rewrite without payment details failed", "account_id", acct, "error", err)
		return res
	}
	log.Info("reply rewritten without payment details", "account_id", acct, "latency_ms", time.Since(started).Milliseconds())
	again.Content = cleanReply(log, acct, again.Content, customer)
	// The turn cost both calls; the trace names the model whose text is sent.
	again.PromptTokens += res.PromptTokens
	again.CompletionTokens += res.CompletionTokens
	gen.Model, gen.UsedFallback = again.Model, again.UsedFallback
	return again
}

// cleanReply is the model's text as a chat message: plain, in the
// customer's scripts, without its working notes.
func cleanReply(log *slog.Logger, acct int64, content, customer string) string {
	content = dropStrayScripts(plainChat(content), customer)
	if clean, dropped := dropPlanningLeak(content, customer); dropped {
		log.Warn("removed the model's working notes from a reply", "account_id", acct)
		return clean
	}
	return content
}
