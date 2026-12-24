# ai-service

The AI brain for our Chatwoot install. Chatwoot stays unmodified; this Go
service plugs in through Chatwoot's **Agent Bot** webhook and REST API.

Plan: [DEV-Johnstocker/chatwoot#1](https://github.com/DEV-Johnstocker/chatwoot/issues/1).
This directory implements **phase 2 (MVP: LLM replies + handoff)** and
**phase 3, slice 1 (knowledge base: FAQ + text/Markdown documents)**.

## How it works

```
Customer ─► Chatwoot ── Agent Bot webhook (HMAC signed) ──► POST /webhooks/chatwoot
                                                              │ verify · filter · dedupe
                                                              ▼ 202 Accepted (fast)
                                                       worker queue (per-conversation order)
                                                              │
                                                 knowledge base search (pgvector)
                                                              │
              ◄── POST .../messages ◄── LLM (OpenRouter) ◄────┘
              ◄── POST .../toggle_status {status: open}   (handoff)
```

- Answers only **public incoming customer messages** in **`pending`**
  conversations. Ignores private notes, its own replies, activity messages and
  conversations a human has taken (`open`), which prevents reply loops.
- **Handoff** when the customer asks for a human (Thai/Lao/English keywords) or
  when the LLM call fails: sends a short message, adds a private note with the
  reason (`ai-handoff:customer-request` / `ai-handoff:llm-error`) and moves the
  conversation to `open`. An agent can hand it back by setting it to `pending`.
- **Idempotent**: duplicate deliveries of the same message id are dropped.
  When the queue is full it returns `429`, which Chatwoot retries.
- **Knowledge base (RAG)**: for each reply the bot searches the account's
  knowledge (this inbox's documents plus account-wide ones) with the current
  message alone and together with the previous one, merges the best matches
  and gives the top `RAG_TOP_K` above `RAG_MIN_SCORE` to the model as the only
  source for business facts. With no match the model is told to say it does
  not know and offer a staff member. The reply log lists `kb_document_ids`,
  `kb_chunk_ids` and `kb_scores` (no content).
- **History**: the last `HISTORY_LIMIT` messages per conversation are kept in
  memory from webhook events, because Chatwoot does not let bot tokens list
  messages. With `CHATWOOT_READER_TOKEN` (an agent account, e.g. "AI Reader",
  with access to the bot's inboxes) the bot re-reads a chat from Chatwoot
  when it has no memory of it: after a restart or when a closed chat reopens.
  Staff and Messenger replies are included; private notes are not. Without
  it, history is lost on restart. The same token lets a new chat start with
  the last 6 messages (300 characters each) of the customer's previous chat
  in the same inbox, if it was active in the last 90 days, shown to the model as an earlier chat, so a returning
  customer is not asked again and does not get the same pictures twice
  (recalled pictures are matched by their file size). Only channels that
  prove who the customer is load it (Messenger, Instagram, LINE, WhatsApp,
  Telegram, and the website widget with identity validation on); the earlier
  messages keep their customer and shop roles, never a system message. The
  lookup gives up after 5 seconds. Known limit: it follows the Chatwoot
  contact, so if staff merge two different people's contacts, one may see
  the end of the other's chat.
- **Backup AI**: `LLM_FALLBACK_*` answers when the main model fails, the
  question rewrite falls back to it too, and `EMBED_FALLBACK_*` reaches the
  same embedding model another way (for example OpenRouter with
  `openai/text-embedding-3-large`), so knowledge search keeps working in an
  outage. Use a different provider from the main one.
- **Quick messages**: each message is read at once (photos, voice, email,
  "talk to a person"), but the reply waits until the customer has been quiet
  for `REPLY_DELAY` (default `4s`, `0s` turns it off), so a burst gets one
  answer that covers all of it. A staff reply, a resolved chat or a handoff
  cancels a waiting reply.
- **Typing time**: while the reply is written, Chatwoot shows the bot typing;
  the reply is sent once a person would have typed it, at `TYPING_SPEED`
  characters a second (default `12`, `0` turns it off), at most `TYPING_MAX`
  (default `8s`). The time the model took counts, so a slow answer goes out
  at once.
- **Finished chats are resolved**: every 15 minutes the bot resolves chats it
  still owns (Chatwoot status pending) when its reply was the last message, the
  customer is not waiting, and nothing happened for `BOT_RESOLVE_AFTER`
  (default `22h`, `0` turns it off; needs `CHATWOOT_READER_TOKEN`). Chatwoot
  then counts a "bot resolved" chat in its Bot report and sends the inbox's
  CSAT survey if that is on; 22h keeps it inside Messenger's 24-hour window.
- **Reply limit**: one customer gets at most `REPLY_LIMIT` bot replies
  (default `30`, `0` turns it off) in `REPLY_LIMIT_WINDOW` (default `1h`),
  counted per contact and inbox, across chats. Past it the bot stops
  calling the model for them and hands the chat to staff once, quietly: no message to the
  customer, a private note with `ai-handoff:reply-limit`. Until the window
  ends their messages are not read, transcribed or answered.
- **Bot alerts** (`internal/alerts`): replies Chatwoot refused (3 in 15 min),
  model errors (3 in 15 min), a full queue (any 429 to Chatwoot), a hand-off
  spike (at least 10 answered messages in an hour and `ALERT_HANDOFF_SHARE`,
  default `0.5`, of them handed to staff; bot-off, reply-limit and
  customer-asked hand-offs are not counted) and reply limits (any). Each kind posts once to Slack via
  `SLACK_ALERT_WEBHOOK_URL` when it starts, every 6 hours while it lasts and
  once when a whole window passes clean; `ALERT_ENVIRONMENT` names the
  deployment. Messages hold counts and account ids only. Active problems
  also show on `/admin` Home. Counts are in memory, so a restart resets them.
- **One follow-up to quiet priced chats** (off by default): every 15 minutes
  the bot sends `BOT_NUDGE_TEXT` once to a chat it still owns when one of its
  replies quoted a baht amount, its reply was the last message, no staff
  member is assigned or wrote in the chat (reply or note, last 60 messages),
  there is no `bot-handoff` label,
  the bot is switched on, and the customer's last message is
  `BOT_NUDGE_AFTER` old (e.g. `20h`; 1h–22h, shorter than `BOT_RESOLVE_AFTER`;
  nothing goes out after 23h). The chat gets the label `nudged` before the
  message is sent, so it is followed up at most once. `BOT_NUDGE_ACCOUNTS`
  (comma-separated) limits it to some accounts. Needs
  `CHATWOOT_READER_TOKEN`. Auto-resolve then closes the chat a full
  `BOT_RESOLVE_AFTER` after the follow-up. With `BOT_NUDGE_WRITE=true` the
  small model (`REWRITE_MODEL`) writes each follow-up from the chat (public
  messages only), in the shop's voice and the customer's language; a draft
  with any number, link, promotion or pressure word, "ไม่ทราบ", "บอท"/"AI",
  more than 220 characters, the wrong ครับ/ค่ะ voice or no "คุณลูกค้า" in a
  Thai chat is not sent, and `BOT_NUDGE_TEXT` goes out instead.
  The owner sets it per account on `/admin/nudge` (Follow-up): on or off, the
  wait (1–22 hours, shorter than `BOT_RESOLVE_AFTER`), the fixed text (with a
  preview) and AI-written or fixed. A save applies at the next sweep, is
  recorded in the change history (old → new) and is kept in
  `nudge-settings.json` next to `SETTINGS_PATH`; the `BOT_NUDGE_*` variables
  stay the defaults for accounts that never saved. AI-written follow-ups show
  as "Follow-up messages" on the AI spend page.
- **Alerts page** (`/admin/alerts`): the owner changes the reply limit per
  account (or switches it off), the hand-off spike share and minimum, and
  turns each alert kind on or off. The error thresholds are fixed and shown
  read-only; the Slack link shows only as set or not set. Saves apply at once
  (no restart), are recorded in the change history (old → new), and live in
  `alert-settings.json` next to `SETTINGS_PATH` on the data volume. The
  environment variables above are the defaults until the owner saves.
- **Unanswered questions** (`/admin/gaps`): chats the bot handed over only
  because it had no answer (label `kb-gap`), read live from Chatwoot with
  `CHATWOOT_READER_TOKEN`: the customer's words, the bot's summary and the
  first staff reply. Each card is an FAQ form filled with them, edited and added
  on the page; adding it, or "Done", relabels the chat `kb-gap-done`. Nothing is stored in
  ai-service.
  A new customer message reopens the chat for the bot.
- **Staff corrections** (`#fix`): a staff member writes a private note in any
  chat starting with `#fix` (or `#แก้`, `#แก้ไข`) followed by the right
  answer. It becomes a new FAQ waiting on `/admin/approvals`: the question is
  the customer message the bot last answered before the note (read with
  `CHATWOOT_READER_TOKEN`, else the bot's memory), shown with the bot's reply.
  The owner can edit the question and answer before approving; links and
  numbers are allowed, unlike AI-app proposals. The bot confirms in a private
  note, which the Inbox shows to whoever may read the `#fix` note. On only with approvals (`MCP_ENABLED`, `DATABASE_URL`, admin password).
- **Handoff note**: at every handoff a small vision model writes a private
  Thai note for staff (why, what the customer wants, what the bot said, what a
  photo shows, details given, next step), headed by a fixed warning that it
  comes from customer content and money is not checked. Card and ID numbers
  are removed; the reason code stays on the last line.
- **Logs**: JSON (`log/slog`) with delivery, account, inbox, conversation and
  message ids, model, token counts and latency. Message content is not logged.

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| POST | `/webhooks/chatwoot` | Agent Bot webhook (requires valid `X-Chatwoot-Signature`) |
| GET | `/healthz` | Liveness |
| GET/POST | `/admin` | AI provider settings page (only when `ADMIN_PASSWORD` is set) |
| GET/POST | `/admin/knowledge` | Knowledge base page (also needs `DATABASE_URL`) |
| GET/POST | `/webhooks/meta` | Facebook Page feed webhook (requires valid `X-Hub-Signature-256`; only when the `META_*` settings are set) |
| GET/POST | `/admin/comments` | Comment leads: send one private reply or dismiss |
| GET/POST | `/admin/signin`, `/admin/welcome`, `/admin/forgot`, `/admin/team` | Each person's own sign-in and the Team page (only with sign-in on) |
| GET | `/admin/inbox`, `/admin/inbox/{chat}`, `/admin/inbox/{chat}/customer` | A business's chats, read from Chatwoot; needs `CHATWOOT_READER_TOKEN`. Scope and limits: [`pronto-inbox.contract.md`](pronto-inbox.contract.md) |
| POST | `/admin/inbox/{chat}/take`, `give`, `close`, `name`, `send` | Take a chat over, give it back to the bot, close it, say one's name, send a reply or note with a file. Needs a person's own sign-in and `CHATWOOT_PLATFORM_TOKEN` |
| GET/POST | the sign-in pages, `/admin/inventory` and the Inbox on `APP_LISTEN_ADDR` | The client address; pages outside this list are 404 |

## Configuration

All settings are environment variables; see [`.env.example`](.env.example).
Required: `CHATWOOT_BASE_URL`, `CHATWOOT_BOT_TOKEN`, `CHATWOOT_WEBHOOK_SECRET`.
The service refuses to start if any is missing.

### LLM provider

The LLM client speaks the OpenAI Chat Completions format, so any compatible
provider works. You switch providers with three variables:

| Provider | `LLM_BASE_URL` | `LLM_API_KEY` | `LLM_MODEL` example |
|---|---|---|---|
| OpenRouter (default) | `https://openrouter.ai/api/v1` | OpenRouter key | a slug from openrouter.ai/models |
| OpenAI | `https://api.openai.com/v1` | OpenAI key | a model id from platform.openai.com/docs/models |

Restart ai-service after changing env values (or use the settings page, which
applies changes live).

**Fallback:** set `LLM_FALLBACK_BASE_URL`, `LLM_FALLBACK_API_KEY` and
`LLM_FALLBACK_MODEL` to a second provider. When the primary call fails or times
out, ai-service retries once on the fallback; the reply log shows
`used_fallback: true`. If both fail, the chat is handed to a human.

LLM settings are not required at startup. Without a provider, every chat is
handed to a human until one is configured.

### Settings page (`/admin`)

Set `ADMIN_PASSWORD` (12+ characters) to enable `http://localhost:8080/admin`
(user `admin`). There you can set the primary and fallback provider, test each
one with **Test connection**, and save. Saved settings take effect immediately
and are stored in `SETTINGS_PATH` (default `/data/settings.json`, file mode
0600, on the `ai_data` volume). A saved file overrides the `LLM_*` env values.

- API keys are write-only: a saved key is never written into the page, only
  its last 4 characters. A key you just typed is refilled after **Test
  connection** so a following **Save** stores it. A blank
  key field keeps the saved key only while the base URL stays the same; change
  the URL and you must enter the key again, so a saved key never goes to a new host.
- Base URLs with `user:pass@` are rejected; logs record only the host.
- Accepted risk: an admin can point the base URL at any address, including
  private ones, because local models (e.g. Ollama) need that. Only the HTTP
  status and the provider's error message are shown back.
- To remove the fallback, clear its base URL and model and save.
- Protection: HTTP Basic Auth, cross-origin form posts rejected, strict CSP,
  `no-store`. Outside localhost, serve it only over HTTPS.
- To show it inside Chatwoot, add it as a Dashboard App (phase 5).

### Sign-in for each person

Set `PRONTO_SECRET_KEY` (with `DATABASE_URL`, `ADMIN_PASSWORD` and
`ADMIN_PUBLIC_URL`) and people sign in as themselves; the shared password
keeps working. Three roles: **Pronto team** (everything, every business, with
a one-time code), **client owner** (sees inventory, confirms price changes)
and **client staff** (changes item status, proposes prices, withdraws their own
proposals).

- The first team person: open `/admin?basic=1` with the shared password, then
  **Team**, and invite them. After that, invite others while signed in as that
  person.
- Clients use their own address (`APP_LISTEN_ADDR`, `APP_PUBLIC_URL`), which
  serves only the sign-in pages, Inventory & prices and the Inbox for their
  businesses.
  Without `APP_PUBLIC_URL` only the team can be invited.
- Without `SMTP_ADDRESS` the inviter is shown the invitation link. A link that
  ran out shows on **Team** as "Invitation expired"; **Resend** makes a new one.

**Answering chats as oneself** (`CHATWOOT_PLATFORM_TOKEN`, optional, needs
sign-in): the token of a Chatwoot Platform App. On first use a person gets a
Chatwoot user of their own, an agent in their businesses only, which nobody can
sign in with. Removing or disabling them on **Team** takes that user out of the
business in Chatwoot, and is retried until Chatwoot answers. Each business must
be given to the Platform App once, on the Chatwoot server. Without the token
the Inbox is read-only. Treat it as a password: it can act as every person it
made.
The name is asked for on the page where a person sets their password: customers
may see it. One changed later reaches Chatwoot within ten minutes of their next
use of the Inbox.

Variables are in [`.env.example`](.env.example), the production steps in
[`deploy/README.md`](deploy/README.md#sign-in), scope and gates in
[`pronto-signin.contract.md`](pronto-signin.contract.md).

### Knowledge base (`/admin/knowledge`)

Needs `DATABASE_URL` (Postgres with pgvector; locally the `ai_service`
database that `init.sh` creates on the Chatwoot Postgres) and an
**embeddings provider** on `/admin` (recommended: OpenAI
`text-embedding-3-large`; with the same base URL as the primary, leave its key
blank to reuse the primary key). The schema is created on startup.

- Add **FAQs** (question + answer) or **documents** (paste text, or upload
  `.txt`/`.md` up to 2 MB). Markdown is split at its headings, then into
  chunks of about `RAG_CHUNK_RUNES` characters; every chunk carries the
  document title and section heading. Thai text is split at paragraphs, lines
  and sentence spaces, never mid-word unless a run has no spaces at all.
- Knowledge is per Chatwoot **account**; an optional **inbox ID** limits a
  document to one channel (blank = all inboxes).
- Vectors are tied to the embeddings model. After changing the model the page
  shows how many chunks are stale and offers **Re-index now**.
- PDF/DOCX and website crawling are the next slices (see the contract).

### Measuring retrieval (`rag-eval`)

`rag-eval` runs a JSON list of test questions through the same search the bot
uses and reports how many found the expected document (hit rate, MRR) and how
many questions without an answer correctly found nothing:

```bash
docker compose cp my-eval.json ai-service:/data/eval.json
docker compose exec ai-service /rag-eval -cases /data/eval.json            # current settings
docker compose exec ai-service /rag-eval -cases /data/eval.json -min-score 0.35
```

Each case: `{"question": "...", "account_id": 1, "inbox_id": 0, "expect": "part of the expected title"}`;
`"expect": ""` means the bot should find nothing and hand off. A sample shop
knowledge base and 22 cases are in [`testdata/`](testdata/). On that sample
(Thai + English), `text-embedding-3-small` found 16/18, `text-embedding-3-large`
18/18 at `RAG_MIN_SCORE=0.3`.

### Measuring answers (`answer-eval`)

`answer-eval` grades the bot's real replies to multi-turn test conversations.
It uses the same business profile, knowledge search, query rewrite and chat
model as ai-service, and sends nothing to Chatwoot. Each case is checked by
hard rules first (handoff, required and forbidden text), then by an LLM judge
that fails wrong answers and invented business facts:

```bash
docker compose cp answers.json ai-service:/data/answers.json
docker compose exec ai-service /answer-eval -cases /data/answers.json -v           # every reply
docker compose exec ai-service /answer-eval -cases /data/answers.json -no-rewrite  # compare without the rewrite
```

Each case: `{"name", "account_id", "turns": ["...", "..."], "expect": "answer|unknown|handoff",
"must_include": ["3,900|3900"], "must_not_include": [], "note": "what a correct reply says",
"files": []}` (`files` is optional; see "Testing media" below).
Only the reply to the last turn is graded. A case costs about two model calls
per turn plus one judge call; `-judge-model` grades with a different model.

The same judge call also scores two RAG metrics, printed as a `RAG:` line
under the totals:

- **faithful**: every business fact in the reply is in the profile or the
  excerpts. An unfaithful reply always fails, even if it answers the question.
- **context recall** (expected `answer` only): the profile and excerpts held
  what a correct reply needs. A failing case with recall false is marked
  `cause: retrieval`, so the fix is the knowledge base or search, not the
  prompt.

**Gates for automation:** `-min-pass 0.8` exits 1 below an 80% pass rate;
`-strict-faithful` exits 1 if any reply invents facts.

#### Nightly smoke check (CI)

`.github/workflows/ai-service-answer-smoke.yml` runs every night (02:30
Bangkok) and on demand (Actions → *ai-service answer smoke* → Run workflow).
It starts an empty pgvector database, loads the public sample shop with
`-seed-kb testdata/sample-kb/faq.json`, and runs the 15 cases in
`testdata/answers-smoke.json` with both gates above. Production data is never
used. `-seed-kb` refuses an account that already has knowledge it did not add.
The **sabotage** option on a manual run replaces every answer with "No
information yet." to prove the gate fails (it must end red). It needs the
`SMOKE_*` secrets listed in the workflow header; without them it skips with a
warning. A run costs about 45 model calls (about 1.5 min).

### Voice notes, images and stickers

Each business switches these on its **Business profile** page (all off by
default). Off, or when anything fails, the bot thanks the customer for the
file and hands the chat to staff, as before.

- **Voice notes** are downloaded and transcribed (`TRANSCRIBE_MODEL`, default
  `gpt-4o-mini-transcribe`, with the business name and description as a
  vocabulary hint), then answered like typed text. Handoff phrases work on
  the transcript.
- **Images** (png, jpeg, webp, gif; up to 3 per message, 5 MB each) go to the
  chat model with the latest message only. Payment slips still hand off.
- **Stickers and likes**: a lone image is checked at low detail by the
  rewrite model; an exact `STICKER` answer gets a short friendly reply.

Downloads come only from the Chatwoot host (`CHATWOOT_BASE_URL`), https, with
every redirect checked. Inside Docker, where the bot reaches Chatwoot over
plain http by a service name (`http://rails:3000`), set `CHATWOOT_PUBLIC_URL` to
Chatwoot's `FRONTEND_URL`: links on that host are then fetched from the
service name instead. Traces carry the media kind and the redacted
transcript, never the file.

**Testing media.** The **Test bot** page (`/admin/test`) takes up to 4 files
per message (10 MB each) next to the text box. They go through the same
handling as live attachments, so the Business profile switches apply, and
other file types such as PDF show the staff handoff. The side panel shows
what the bot read and the voice transcript. Each test makes the real model
calls (a transcription per voice note). Uploads stay in memory for that one
request: they are not stored, sent to Chatwoot or traced, and only counts
are logged. Later turns keep the text the bot read, not the files.

In `answer-eval`, `"files": ["voice.ogg"]` attaches files to a case's last
turn, which may have empty text (`"turns": ["สวัสดี", ""]`). Paths are
relative to the cases file and must stay inside its folder. The image type
is detected from the content; a voice note needs an audio extension (ogg,
oga, opus, mp3, m4a, wav, webm, aac).

### Tracing (Langfuse)

With `LANGFUSE_BASE_URL`, `LANGFUSE_PUBLIC_KEY` and `LANGFUSE_SECRET_KEY` set,
each customer message becomes one Langfuse trace: a `chat-turn` span with
`query-rewrite`, `knowledge-search` (retrieved titles and scores) and `answer`
(model, tokens, latency) children, and the outcome (`replied` or
`handoff:<reason>`). It is sent over OTLP/HTTP JSON in the background; a full
buffer drops turns instead of delaying replies.

Every span also carries the **release** (`build-` plus a fingerprint of the
running program, logged at startup as `langfuse tracing on … release=`) and
the **prompt version** `r<rules>-p<profile>` (Langfuse `version` and
`metadata.prompt_version`). The `r` part changes when the built-in rules or
the configured prompt change; the `p` part when the account's business
profile text is saved with different text. Filter by it in Langfuse to
compare replies before and after a prompt change. The prompt itself stays in
code and in /admin, where it is reviewed and versioned; only the fingerprint
is sent.

Before anything leaves the server, emails, phone numbers, Thai national IDs,
card and bank account numbers and labelled LINE IDs are masked, and contact
and conversation ids become keyed hashes (`langfuse.user.id`,
`langfuse.session.id`) with a key derived from the Chatwoot webhook secret,
which Langfuse never sees. Redaction is best effort: names and street
addresses are not detected. `TRACE_TEXT=off` sends no chat text at all.
`TRACE_ENVIRONMENT` (default `production`) tags the traces. To send one sample
trace from your machine: `LANGFUSE_LIVE=1 go test -run Live ./internal/trace`.

### Query rewrite

Before searching, the bot asks the chat model to rewrite the customer's last
message, with the conversation for context, as one stand-alone query in Thai
and one in English. Both are searched alongside the customer's own words, so
an English question finds a Thai knowledge base and "how much is it?" finds
its topic. Results are merged round-robin, so each query keeps its best hit.
If the rewrite fails, the bot searches with the customer's words only. `REWRITE_MODEL` runs the rewrite on a
smaller, faster model of the same provider (falling back to the main model);
on 2026-11-07 `gpt-5.4-mini` took a median 0.85 s against 2.36 s for
`gpt-6-luna`, while `gpt-5.4-nano` mistranslated "ผ่อน" (instalments).

### Facebook Page comments (`/admin/comments`)

When someone comments on the business's Facebook Page, Meta sends the comment
to `/webhooks/meta`. ai-service checks Meta's signature, stores the comment
once, and an LLM sorts it (likely buyer, question, complaint, or not a lead)
and drafts a short private reply in the business's tone. Comments worth
answering wait on `/admin/comments`, where the owner edits the draft and sends
it as **one private Messenger reply**, or dismisses it. Nothing is sent
automatically. When the person replies, the chat continues in Chatwoot like any
Messenger chat.

Meta's rules apply: one private reply per comment, within 7 days of the
comment. Comments are deleted 30 days after they arrive.

A **shadow AI reviewer** checks each draft after it is written: what the
comment wants, whether the draft answers it, promises nothing the profile
does not say, fits the tone, and whether the comment is a genuine customer
message. Code rules hold any draft with a link, a long number, a price or a
percentage. The reviewer only records "would send" or "would hold" next to
each comment and compares itself with what the owner does; it sends nothing unless auto-send is on (below).
`COMMENT_REVIEWER` picks it: `llm` (default, the main provider;
`COMMENT_REVIEW_MODEL` picks a model on it), `jev` (TypeSafe, needs
`TYPESAFE_API_KEY`) or `off`. Benchmark reviewers on labelled cases with
`go run ./cmd/comment-eval -llm <models>` (see `testdata/comment-eval/`).
With `COMMENT_AUTO_SEND=on` (and `jev`), Jev sends the safest replies itself:
leads and questions it fully passes, from people who have not chatted in the
last 24 hours and got no private reply in the last 30 days, at most 20 an hour. Everything else still waits on
`/admin/comments`.

Settings: `META_APP_SECRET`, `META_VERIFY_TOKEN`, `META_PAGE_ID` (all three
switch it on, with `DATABASE_URL`), `META_PAGE_TOKEN` (needed to send),
`META_ACCOUNT_ID` (default 1) and `META_GRAPH_VERSION` (default `v24.0`). The
Meta app, its permissions and App Review are in
[`internal/comments/comments.contract.md`](internal/comments/comments.contract.md).

## Run locally (with `../local` from `init.sh`)

1. Create the admin account at http://localhost:3000 and a website inbox.
2. Create the Agent Bot (Settings → Bots → Add bot) with webhook URL
   `http://ai-service:8080/webhooks/chatwoot`, then connect it to the inbox
   (Inbox settings → Bot configuration).
3. Put the bot's access token and webhook secret, plus your OpenRouter key and
   model, in `local/ai-service.env`.
4. Start it:

   ```bash
   cd local && docker compose --profile ai up -d --build ai-service
   docker compose logs -f ai-service
   ```

`local/.env` sets `SAFE_FETCH_ALLOW_PRIVATE_NETWORK=true` so Chatwoot may call
a webhook on the private Docker network. **Local only**; on a server, expose
ai-service over HTTPS and leave that flag off.

## Develop

```bash
go test -race ./...
# Postgres integration tests (scratch database with pgvector; tables are recreated):
TEST_DATABASE_URL=postgres://postgres:PASSWORD@localhost:5432/ai_service_test go test ./internal/knowledge
go vet ./...
gofmt -l .
docker build -t chatwoot-ai-service:dev .
```

Standard library plus one module: `github.com/jackc/pgx/v5` (Postgres driver;
the protocol is not worth hand-rolling). Vectors are sent as pgvector text
literals, so no pgvector client library is needed.

### Page parts

The menus and dialogs on the admin pages come from Web Awesome (free core),
packed into `internal/admin/static/pronto-*`. Those files are committed, so
building and running the service needs no Node. Rebuild them after changing
anything in `web/`, or a menu icon in `internal/admin/navmenu.go`:

```bash
cd web && npm ci && npm run build
```

Commit the result with `web/SHA256SUMS`; the Go tests fail when they do not
match. To use another part, import it in `web/entry.js`; the tests then name
any missing Thai text (`web/th.js`), icon (`web/icons.mjs`) or `NOTICE` line.
Scope and rules: [`pronto-ui.contract.md`](pronto-ui.contract.md).
