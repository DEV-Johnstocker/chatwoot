# Decisions — ai-service

Settled choices for DEV-Johnstocker/chatwoot#1. Don't reopen them without a new
reason; when one changes, edit its row and say why in the PR. Working rules
are in `../AGENTS.md`; the plan and next steps are the checklist on issue #1.

Last reviewed 2026-12-23.

## Product

A multi-channel support chat (LINE OA, Facebook Messenger, Instagram, WhatsApp,
Telegram, website). An AI answers customers from the business's own knowledge
base and hands the chat to a human admin, in the same Chatwoot screen, when it
cannot help. Target market: businesses in Thailand and Laos, LINE and Facebook
first. Owner: John (Johnstocker AI Studio).

## Decisions

| Topic | Decision | Why |
|---|---|---|
| Inbox and channels | Chatwoot, unmodified | Channels, agent mobile app, MIT core, frequent upstream releases |
| Where our code lives | Only `ai-service/` (Go), connected through the Agent Bot webhook and the REST API | Upstream merges stay clean; `enterprise/` is under a separate licence |
| UI inside Chatwoot | Later, through Dashboard Apps (a core feature), not by editing Chatwoot | Same reason |
| Admin page parts | Web Awesome free core (MIT), packed into our own files; sign-in pages use none of it. See `../pronto-ui.contract.md` | Menus and dialogs that work by keyboard and screen reader without writing our own; it needs no framework, and Node only to rebuild |
| Chatwoot Captain AI | Not used | It lives in `enterprise/` and needs a licence |
| agent-desk and sitechat | Ideas only; no code copied so far (see `../NOTICE`) | agent-desk's RAG depends on its GORM models |
| LLM | Any OpenAI-compatible API, with an optional fallback provider; currently OpenAI, OpenRouter supported | Switchable on `/admin` without a restart |
| Claude/Codex subscriptions | Not usable by the service | The service needs API keys |
| Vector store | Postgres with pgvector, not Qdrant | One less service to run |
| Embeddings | OpenAI `text-embedding-3-large` at 1536 dimensions, `RAG_MIN_SCORE=0.3` | Best on the Thai sample eval (18/18 vs 16/18 for `3-small`) |
| Hosting | One VPS (Hostinger, Malaysia, 2 vCPU / 8 GB, shared with other services) running Docker Compose through Dokploy; Traefik serves the public domain | Chatwoot and ai-service are long-running services; Workers or Vercel don't fit |
| Database | Supabase Postgres (Singapore), reached through the session pooler, not the transaction pooler. Chatwoot uses the `chatwoot` database; ai-service uses the project's default `postgres` database | Managed backups and pgvector; Supabase has no Redis |
| Redis | On the VPS, password-protected, append-only file | Supabase has no Redis |
| Public routes | `https://pronto.johnstockeraistudio.com` → Chatwoot; `/webhooks/chatwoot` on the same host → ai-service. With sign-in on, the client address is one more hostname on the tunnel, forwarding only `^/(admin.*)?$` to ai-service port 8090, with no Access application (2026-12-23) | The Agent Bot webhook goes over public HTTPS, so `SAFE_FETCH_ALLOW_PRIVATE_NETWORK` stays unset. Clients have no Access sign-in: they sign in as themselves, and their port serves only the pages clients may use |
| `/admin` access | Cloudflare Tunnel `https://ai-admin.johnstockeraistudio.com` behind Cloudflare Access (owner emails, and each invited Pronto team person's), plus ai-service Basic Auth; also an SSH tunnel to VPS loopback. Since 2026-12-23, with `PRONTO_SECRET_KEY` set, each Pronto team person also signs in as themselves; the shared password is kept for now. A team person's email is added to the Access Allow policy before they are invited, and removed when they are disabled. Passing Access does not sign anybody in, except by the owner shortcut where `CF_ACCESS_ADMIN_AUD` and `ADMIN_EMAILS` are configured; the compose files do not pass them | No public port for `/admin`. A person's own sign-in names who did what; the shared password stays as a way in while people are being invited |
| Email | SMTP through Resend on the Chatwoot domain | Required for invites and password resets |
| Deploys | Staging deploys `develop` automatically after CI. Production deploys branch `production`, moved only by the owner-approved "ai-service promote" workflow (or `/deploy` for schema changes) to a commit that passed staging | Production gets exactly the reviewed, staging-tested commit, never whatever develop holds; see `../deploy/README.md` (#39) |
| Voice, images, stickers | Off by default, switched per business on the Business profile page; transcription `gpt-4o-mini-transcribe` with a vocabulary hint; images to the chat model; sticker check on the small rewrite model; downloads only from the Chatwoot host | Each business decides what reaches the LLM provider; anything unreadable still reaches staff |
| Observability | Langfuse Cloud, Japan region (`jp.cloud.langfuse.com`), over OTLP/HTTP JSON with the standard library; not LangSmith, not self-hosted | Open source (can move to self-hosting later), larger free tier; the VPS can't also run Langfuse's ClickHouse, Redis and object storage |
| Customer data in traces | Redacted in ai-service before export (emails, phones, Thai IDs, card and account numbers, other 9+ digit runs, LINE IDs; Thai and full-width digits too); contact and conversation ids replaced by hashes keyed from the webhook secret, never the Langfuse key; `TRACE_TEXT=off` sends no chat text. Accepted residual risk: names, street addresses and free-form personal details in `redacted` mode reach Langfuse (owner chose redacted over off, 2026-11-07) | Langfuse is a second processor of customer data (PDPA); vendor masking SDKs don't support Go |
| Change history retention | The admin change log (`admin_events`) and the AI-tool log (`kb_audit`) keep old document text so changes can be undone; entries older than 180 days are deleted (`AUDIT_RETENTION_DAYS`). Neither is shown in full in the admin UI, and both are private to the database (RLS on, API roles revoked). | Deleted knowledge must eventually really go away (personal data, old prices), while recent changes stay recoverable. Owner can change the period. |
| Account and inbox names on `/admin` | Taken from signed Agent Bot webhooks (`chatwoot_inboxes`, schema v10), not from the Chatwoot API; every admin sees every known account in the dropdown. A client signed in on the client address sees only their own businesses (2026-12-23) | The bot token cannot list inboxes, and a staff API token would be one more secret. `/admin` is for the Pronto team only. Client roles exist since 2026-12-23, so every client page checks the business the request names and filters the account list |
| AI-app writes to customer-facing text | MCP `update_profile` and `upsert_document` refuse links and domains, @handles, LINE and messenger IDs, and numbers over 6 digits that are not a time, date or price (a price over 6 digits needs a currency); text is NFKD-normalised and invisible characters dropped first; the error does not say which rule matched. Payment words alone (PromptPay, bank, transfer) are allowed: they point nowhere and are common in shop text. Since #60 these edits also wait for the owner on `/admin/approvals`, so the filter is a first line, not the only one. Residual risk the filter alone does not catch: wording with no detail ("pay via our Facebook page"), digits written as words, a number split by words or across fields or calls, a number disguised as a list of times, Thai-script domains and "dot com", crypto addresses, and `sync_source` publishing an owner sheet an AI app edited through another connector (owner chose filter now, approval next, 2026-11-09) | A prompt-injected app must not send customers to someone else's account; the owner can make any refused edit on `/admin` |
| AI-app edits wait for owner approval (#60) | Every MCP `update_profile` and `upsert_document` call stores a proposal in `ai_pending_changes` (schema v12, one per account and target, at most 50 per account); it reaches customers only when the owner clicks Approve on `/admin/approvals`, which re-runs the text, sync and inbox checks. A newer proposal for the same target bumps its version, so an approval of an older view applies nothing; a document proposal also records the document as the app saw it, and approval is refused if the owner edited, added or deleted it since (QA F-C-07, 2026-11-14). `delete_document` waits for approval too (QA F-D-02, 2026-11-14: one write token could empty the knowledge base); `sync_source` stays instant. The reply carries a `review_url` (from `MCP_PUBLIC_URL`) the app can show the owner; there is no approve tool over MCP, and chat-based editing in `/admin` is parked in #65 (owner chose all text edits, 2026-11-09) | A prompt-injected app may suggest a change but must not make one |
| Text sent to Chatwoot is never a template (2026-12-24) | `internal/liquid` puts a space inside `{{` and `{%` in every text ai-service sends to Chatwoot, and in private replies to comments, which Meta echoes there | Chatwoot runs each outgoing message, private notes included, as a Liquid template without limits; the bot repeats customers' words, so a customer could have it run a loop. `{% raw %}` is no protection: text can end it |
| Follow-up nudge (QA feature 6) | One fixed message, sent once about 20h after the customer's last message (`BOT_NUDGE_AFTER`), only in bot-owned chats where a bot reply quoted a baht amount and no staff member wrote; never after 23h. "Sent once" is the Chatwoot label `nudged`, set before sending (no schema). Off by default, per environment and optionally per account (`BOT_NUDGE_ACCOUNTS`); the text approved word for word by the owner (owner decision, 2026-11-14). Since 2026-11-16 the AI may write it from the chat, with the fixed text as fallback, and the owner sets on/off, wait, text and AI-or-fixed per account on `/admin/nudge` (file next to `SETTINGS_PATH`, no schema; env stays the default); the safety rules stay in code | Inside Messenger's 24-hour window and before auto-resolve (22h); at most one unprompted message per chat; a price regex instead of the business profile keeps it simple and errs towards not nudging |

## Answering chats as oneself (2026-12-24)

Code: `internal/identity`, `internal/chatwoot/platform.go`, schema v31.

| Topic | Decision | Why |
|---|---|---|
| Whose name a reply carries | One Chatwoot user per person, made on first use through a Platform App: an agent, with a password nobody keeps | Chatwoot stays unmodified and closed to clients |
| Its address | Random, `@inbox.invalid`, stored before Chatwoot is asked | An attempt that was cut short finds the same user again, and it can never be the address of somebody already in Chatwoot |
| Mail to it | Its Chatwoot notifications are turned off each time it is set up | Chatwoot emails every assigned chat, and mail that always bounces harms the sender |
| Whose Chatwoot user it is | The stored address decides, not the stored id. An id that is somebody else's, or nobody's, is replaced by looking the address up; no one counts as removed until the user was confirmed to be theirs | Restoring or copying one of the two databases changes who an id is |
| A 404 | Only Chatwoot's own words count as "not there"; any other 404 means it cannot be reached | The proxy in front answers 404 itself while Chatwoot restarts, and that must not end a removal |
| The name | Asked for where the password is set, and the page says customers may see it | Nobody's email is ever shown instead |
| Adding people to inboxes | One service user per business, an administrator only while a missing inbox is added. That is noted before it is raised, and every round lowers what a crash left | Chatwoot sends administrators' alerts to all of them in one email; an address that cannot receive mail could stop it for the real ones |
| Removing people | What must be removed is worked out from who still has access in Pronto, every minute and right after a removal | A removal cannot be forgotten when Chatwoot or ai-service is down |
| Repeating a removal | Each one is done once more after five minutes | A call that was given up can still add the person after the first removal |

## Sign-in (2026-12-23)

Scope and gates: `../pronto-signin.contract.md`.

| Topic | Decision | Why |
|---|---|---|
| Roles | `team`, `client_owner`, `client_staff`. One email has one role | Each sign-in means one thing |
| Business removed | A client with no business left appears on no Team page and can open nothing until invited again | Removing is per business; there is nothing left to list them under |
| Shared password and people | The shared password can create only the first team person: it invites the Pronto team role while no other team person exists, active or pending, and resends only that one pending invitation | It names nobody, so with it one could make two people and act as both |
| One-time code | Required for the Pronto team; clients need none | The team reaches every business |
| Lost phone | Backup codes, shown once at set-up; a team person can also reset another's code | The common case needs no help from anyone else |
| A big price change | From 30% up or down, the person who confirms must tick "I checked the price"; the server refuses without it, and nothing changes. A price that was ฿0 counts as big | One zero too many or too few is the likely slip, and the bot quotes a confirmed price at once |
| Withdrawing a price | The person who proposed it may withdraw it, client staff included; staff still cannot reject | Nobody should need an owner to undo their own slip |
| Names clients see | Where the client address names who did something, it says "Pronto team" and never a team member's email. Text a team member types, such as the reason for a price, is shown as written | Clients deal with the team, not with one person's address |
| Change history of people | Stores the person's number; the team's pages show the email | The stored history holds no personal data |
| Code limits | 5 wrong codes per session end it; 20 per person per hour, across sessions | Six digits must not be guessable by signing in again |
| Secrets at rest | One-time code secrets are sealed with `PRONTO_SECRET_KEY`; losing or changing it means everybody sets up their code again | A copy of the database alone does not give the codes |
| Not included | Google sign-in, self sign-up | Invitations only, for now |

## Inbox: reading chats (2026-12-24)

| Topic | Decision | Why |
|---|---|---|
| Source | Chatwoot's API with `CHATWOOT_READER_TOKEN`; nothing is copied to our database | One truth, and no second store of what customers wrote |
| Business | Every read names the business that the person's sign-in allows; anything Chatwoot returns for another one is dropped. Another business's chat and one that does not exist are the same 404 page | The token belongs to several businesses |
| Client staff | See open chats and their own; a chat the bot has or a closed one is not found. Owners and the team see all | Staff answer what is with people |
| Limits | The 200 longest-waiting open chats are sorted into views; more are shown as "200+" and found by search | A page view must stay cheap for Chatwoot |
| Chatwoot's own limits | Channel counts are kept for a minute, and the last known one is shown when Chatwoot refuses. The Inbox makes at most 1200 requests a minute, 800 for one business. It holds at most 3 of PRODUCTION's 5 web threads and 2 of STAGING's 3 (`internal/turns`, `CHATWOOT_WEB_THREADS`). Numbers: `../pronto-inbox.contract.md` | The reader is one user for all; the bot needs the same allowance |
| New messages | The page asks its own server every 5 seconds, not while hidden, less often after failures, and not after two hours untouched. What was read is shared for 4 seconds, or 15 when a business has many open chats. Asking is no use of the session | No open connections to keep; a forgotten tab does not keep a sign-in alive |
| Files | Passed on by ai-service through their message, up to 40 MB, from Chatwoot's own address with `/proxy/`: Chatwoot reads its storage itself. JPEG, PNG, GIF and WebP, known by their first bytes, are shown; the rest are downloads | Files from strangers must not run on our address, and no storage host has to be allowed |
| Notes | Staff's private notes are shown as "Only your team sees this"; the bot's technical ones are not. A client's people see only those written by a person of Pronto (a user in `pronto_chatwoot_users`); the Pronto team sees all | They are written for the team; the bot's are for its own use. Notes written directly in Chatwoot were never meant for the client |
| Search and lists beside notes | A client's people search names and numbers only; the team also searches messages. A list shows a chat as it stood before its last note, for everybody | Chatwoot finds chats by words in private notes and does not say so, and a note empties a chat's preview and moves its time |
| Left out | A field without data (Budget), and customer pictures that stay with the channel | The page must not guess |

## Inbox: answering chats (2026-12-24)

Code: `internal/desk`, `internal/inbox/acting.go` and `sends.go`, schema v32.

| Topic | Decision | Why |
|---|---|---|
| Who may write to the customer | One at a time: the person who has the chat. The bot's chat and a colleague's must be taken over first; the second of two people is told who has it | A customer who gets two answers, from the bot or from two people, trusts neither. Taking over is one click and shows the colleague who has the chat now |
| Private notes | Anybody who may see the chat, also while the bot has it | They are for the team. In a chat the bot has, a note makes it drop the reply it is still writing, as any staff note has since #67; it answers the customer's next message, and the note box says so |
| Before each change | The person's session, role and business are read again, and the chat as Chatwoot has it at that moment, with the person's own token | The page may be old, and a cache must not decide who writes to a customer |
| Without a person | The shared password, and an environment without `CHATWOOT_PLATFORM_TOKEN`, only read; the page says why | A message must carry somebody's name |
| One form, one message | Each form has a random id. Its hash with the person, chat, kind and content is stored before Chatwoot is asked (`pronto_inbox_sends`: no text) | A double click, Back, and a reload repeat the same request |
| No answer from Chatwoot | The page says that the message may have been sent and shows the chat. Nothing is repeated by itself | Only a person can see whether it is there |
| Text not sent | Stays in the box. The browser tab keeps drafts by person, business, chat and kind; signing out and any page of another person remove them | A session can end in the middle of an answer; our database need not hold unsent text |
| After giving back or closing | Client staff land on the list, others on the chat | Staff may no longer open that chat |
| Files | Received whole, in a temporary file without a name, before Chatwoot is called; at most 25 MB, and one business at most 4 of the 6 places | A slow phone must not hold one of Chatwoot's few threads, nor one business all uploads |
| Answers to `#fix` notes | Shown to whoever may read the note. The bot's note names it (`in_reply_to`) | Staff must learn whether the correction waits for approval or was refused |
| What is kept of it | An event with person, business and chat number, looked up in the database; not on Home or History | Those pages are about changes to the bot, and answers would fill them |

## Movement on the pages (2026-12-24)

Code: `internal/admin/motion.html`, `static/pronto-motion.js`. Gates: `../pronto-motion.contract.md`.

| Topic | Decision | Why |
|---|---|---|
| Amount | The owner chose the middle one of three playable versions for the work screens, and the colour of the strongest one behind sign-in only | Staff look at the work screens all day |
| Rule | Movement shows what changed; nothing waits for it, and numbers are the true ones at once | A price must not be read while it counts up |
| Less motion | A device that asks for it gets no movement, but the same colours and marks | The information must not depend on movement |
| Colour behind sign-in | Glides in for 4.5 seconds, then rests. It first moved all the time and had a button to stop it; the owner found the button needless (2026-12-25) | Movement of more than five seconds needs such a button (WCAG 2.2.2) |
| Library | None: styles, the browser's page transitions and one small file | Strict content policy, and pages that work without script |
| Dot at a chat | Set when a chat comes to need a person, kept in the tab until it is opened there | Chatwoot's unread count does not change when somebody reads in Pronto |
| Left out | "The bot is writing" in the Inbox | Nothing records it for the page; it needs state on the server |

## Where things are

- Plan, phases and next steps: issue #1 (checklist).
- Working rules for agents: `../AGENTS.md`.
- How the service works and runs locally: `../README.md`; acceptance gates:
  `../ai-service.contract.md`; the Inbox: `../pronto-inbox.contract.md`.
- Production setup and deploy procedure: `../deploy/README.md`.
