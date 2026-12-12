package bot

import "context"

// inVoice returns text in a woman's voice when it is one of the fixed
// messages (handoff, failure, attachment) and the account's business profile
// asks for ค่ะ/คะ (profile.SpeaksAsWoman). The shared fixed messages speak as
// a man (ครับ), which broke a woman's voice at the handoff, the last thing the
// customer reads. The model's own words are never rewritten: only a text that
// equals a fixed message is swapped. Without a profile, or when it cannot be
// read, text is returned unchanged. Issue: DEV-Johnstocker/chatwoot#1
func (b *Bot) inVoice(ctx context.Context, acct int64, text string) string {
	woman, ok := b.opts.WomanMessages[text]
	if !ok || b.opts.Profiles == nil {
		return text
	}
	p, err := b.opts.Profiles.Get(ctx, acct)
	if err != nil {
		b.opts.Logger.Warn("business profile unavailable for the message voice", "account_id", acct, "error", err)
		return text
	}
	if !p.SpeaksAsWoman() {
		return text
	}
	return woman
}

// previewInVoice applies inVoice to a preview's handoff reply, as a live chat would send it.
func (b *Bot) previewInVoice(ctx context.Context, acct int64, p Preview) Preview {
	if p.Handoff {
		p.Reply = b.inVoice(ctx, acct, p.Reply)
	}
	return p
}
