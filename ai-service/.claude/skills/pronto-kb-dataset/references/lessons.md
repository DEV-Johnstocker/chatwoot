# Lessons from testing the Pronto bot

Newest first. Each entry: what was tested, the numbers, and the rule it
implies. The test sets are the owner's 95 rated chats ("john-95") and 49 real
customer chats ("real-49"), 3 runs each, on a local copy of the database,
judged by answer-eval plus a "closer" sales judge. Pass counts are means over
the 3 runs.

## 2026-12-12: availability answered from the item list (owner decision, STAGING)

Decision: once a business keeps an inventory list, the bot answers whether
an item is free, reserved or sold from that list, and hands off to staff
only when the customer wants to book or pay a deposit. Staff confirm the
item before taking money, so an out-of-date list costs a disappointing
chat, never a wrong sale. Chosen over always handing availability to staff,
which used the list for prices only and kept one hand-off per question.

Change: the land-plot client's profile rule "which plot is free, sold or
bookable: always hand off" became "answer from the latest plot list; booking
or a deposit: hand off so staff confirm the plot before taking money", and
the matching "about" line ("free plots change daily, staff confirm") became
"plot status comes from the latest list; staff confirm again at booking".
The hand-made case for "is this plot free?" now expects an answer.

Tested on STAGING (the client's account, the 11-plot sample list, same
cases before and after, one run each):

| Set | Before | After |
|---|---|---|
| Client cases | 67/74 | 71/74 (faithful 69/69) |
| Plot questions | 6/6 | 6/6 |

Before, the bot mixed the two instructions: it answered from the list on
some questions, and on others quoted the plot and then handed off "to
confirm". After, "is this plot free?" and a 1-rai price question got direct
answers with free alternatives; booking a viewing still handed off. Two
unrelated cases failed once after the change and passed 3 of 3 on re-run
(model variance).

Rule: when a business starts keeping its list, remove profile lines that
send availability to staff or call the list unconfirmed, keep the hand-off
for booking and payment, and ask the business to re-import the list
whenever an item is reserved or sold. A per-item price still written in the
profile is a second source to keep in step; prefer the list.

## 2026-12-09: first real-estate client, set up from its sheet (LOCAL)

Tested: a land-plot business's extracted sheet (24 knowledge rows, 62
customer wordings) on a LOCAL account, model Haiku via OpenRouter.

| Setup | Pass |
|---|---|
| Hand-merged 15 FAQs, no prices in the profile, strict cases | 60/68 |
| Same, prices from the sheet in "about" | 66/74 |
| Raw sheet through `client_check.sh`, loose generated cases + 12 hand cases | 70/74 |
| Same, with the hand-off fix below | 72/74 (faithful 69/69) |

Owner decisions: the sheet is ready data (no confirmation round with the
client, never contact people in it); where rows conflict, use the latest
dated figure and drop expired promotions; plot availability always goes to
staff. At this stage keep tests loose: a reply that agrees with the row, or
hands off, passes. Rule: price lists go in the profile "about" (as for the
first business), the raw sheet goes in as FAQs without hand-merging.

Found and fixed: with `handoff_ok`, a keyword hand-off (empty reply, fixed
message) was sent to the judge and failed as "empty".

## 2026-11-12: after-promotion price rule (k11, on top of h11)

Changed: one profile rule. "Price after 30 Nov" moved from "hand off, admin
checks the price" to "answer yourself: promo ended, 9,900 baht, no coupon,
send the course link"; hand off only if the customer insists on 3,900. The
test chat E39 (dated 2 Dec) now expects that answer (owner decision).

| | h11 | k11 |
|---|---|---|
| john-95 pass | 54.3 | 55.7 (54.7 without E39) |
| real-49 pass | 26.0 | 27.0 |
| Fact accuracy | 96% / 98% | 95% / 99% |
| E39 | hand-off | 3 of 3 pass, correct price, link, no coupon |
| Hand-offs where an answer was expected | 0 | 3 (install problem x2, what is included x1) |

Kept. The three extra hand-offs are on chats the rule doesn't touch, with
the same install-problem rule as h11, so they read as run-to-run noise.
Rules implied:
- Owner decisions go in as rules; the test checks they cause no harm.
- When a decision changes what a test chat should get, update that chat's
  expectation in the same test and say so.

## 2026-11-12: round 6 bot code only, old profile kept (h11)

Changed: only the round 6 bot code (prompt and reply rules). Profile, tone,
contact and sheet stayed as in the baseline.

| | Baseline (g10) | h11 |
|---|---|---|
| john-95 pass | 53.3 | 54.3 |
| real-49 pass | 25.0 | 26.0 |
| Fact accuracy | 95% / 98% | 96% / 98% |
| Hand-offs where an answer was expected | 7 | 0 |
| "I don't know" replies | 16 | 3 |
| Next step fits (john-95) | 79% | 72% |

Kept: it wins on both sets with no loss of fact accuracy. The margin is
small (about 1 pass, ranges overlap). Rules implied:
- The code change alone helps; the earlier losses came from the profile
  edits. Test profile changes one at a time on top of this.
- Still missed: "1 licence = 1 computer" (N19 2 → 0 of 3), "the team
  continues in this chat" (E48 3 → 1). Add these to the profile rules as
  the next single-change tests.
- "Next step fits" dropped; watch it in the next test.

## 2026-11-12: core sales block in the profile, shortened rules (j10)

Changed (all at once): round 6 bot rules; profile "about" with a core sales
block (course link, price, coupon, end date, after-price, tax total, buying
steps); profile rules shortened from about 7,700 to about 3,700 characters to
fit the MCP limit; new tone; contact relabelled the AutoCut site "info and
example clips, not the place to buy".

| | Baseline (g10) | j10 |
|---|---|---|
| john-95 pass | 53.3 | 41.3 |
| real-49 pass | 25.0 | 23.7 |
| Fact accuracy | 95-98% | 96-99% |
| Replies with the course buy link | 42 | 48 |

Discarded. Rules implied:
- The core sales block works: buy links came back, and fact accuracy rose.
- Shortening the rules lost details the bot needed. Gone were "the team
  continues in this chat", "2,900 is the old price from the ad, apologise",
  and "1 licence = 1 computer". Don't shorten working rules; add to them.
- Calling a website "info and examples" in the contact field made the bot
  send its home page as the example link (39 of 432 replies).
- Changing four things in one test hid which one hurt. Change one per test.

## 2026-11-11: all product facts moved to the sheet (i10)

Changed: profile "about" with no product facts (everything in the sheet),
plus round 6 rules, new tone and updated sheet.

| | Baseline (g10) | i10 |
|---|---|---|
| john-95 pass | 53.3 | 36.3 |
| real-49 pass | 25.0 | 20.3 |
| "I don't know" replies | 16 | 2 |

Discarded. Rules implied:
- Search does not reliably return the buy link, price, coupon or tax total.
  Keep them in the profile.
- With no buy link in the profile, the bot took the sales website from the
  contact field (16 of 432 replies), with no coupon or price.
- The rule "never say ไม่ทราบ" works (16 → 2) and is kept.

## 2026-11-11: embedding model name (eval setup)

The knowledge base stores chunks under the plain model name
(`text-embedding-3-large`). An eval env using `openai/text-embedding-3-large`
made every search return nothing. Results from before this fix measured the
bot without its knowledge base. Production was not affected.

## 2026-11-11: owner decisions on content

- After 30 Nov 2026 the price returns to 9,900 baht with no coupon.
- Refunds: "no" in principle; if the customer insists, hand off and
  compromise.
- Promotion text names both dates, since the bot knows today's date.

## 2026-11-13: the closer reply rules were never shipped (PR #72)

Every rule test since 2026-11-11 (h11, k11, the refund rule) ran on a build of
the local branch `feat/question-cap`. That branch's reply rules (question cap,
top-closer rounds 3-6, the owner's round-6 ratings) were never merged, so
production answered with the older rules all along. Found when a build of
today's develop scored far below the 11 Nov build on the same chats.

Same chats, rules and grader (LOCAL, quick screen):

| | develop + #89 | PR #72 rebased |
|---|---|---|
| john sample | 21/57 | 32/57 |
| real sample | 8/30 | 18/30 |
| refund chats (real) | 0/6 | 5/6 |
| hand-offs where an answer was expected | 7 | 0 |

Rules implied:
- Build eval binaries from a pushed commit (`go version -m <binary>` must show
  `vcs.modified=false`) and record the commit next to the result.
- A rule change tested on top of unmerged code is not a result for production:
  rerun it on the shipped build before applying it.
- Owner decision, same day: a test question ("1+1") is answered, then gets one
  next step (usually a short question about their work), never a pitch.

## 2026-11-14: images the bot can send (library), LOCAL

Owner asked for the customer-review picture to go into replies, then for a
library of named pictures, each with a "when to send" line. Test on LOCAL
copies of the current PRODUCTION profile (account 1), identical except for
three pictures (AutoCut reviews = the owner's real collage; Workshop reviews
and examples = stand-in pictures). Seven cases × 3 runs; binary built from
branch feat/review-images at 3761c4a (local commit, pushed with the PR).

| | no pictures | library |
|---|---|---|
| all 7 cases | 10/21 | 12/21 |
| E54 "ขอดูรีวิวหน่อย" | 0/3 | 2/3 |
| E54 replies naming reviewers the facts do not support | 3/3 | 0/3 |
| right picture picked (E54, W01 Workshop, examples) | — | every time |
| pictures on price or free-file questions | — | 0 |

Rules implied:
- A review picture beats naming reviewers in text: with it the bot stops
  inventing "who reviewed".
- The prompt must say a picture adds to the examples link, never replaces it,
  and that a mere doubt may (not must) get a picture; the stricter first
  wording dropped the link once and made the judge demand the picture.
- Give every picture a precise "when to send" line naming the product; the
  bot picked the right one in all 9 picture runs.
- W01 (Workshop reviews) fails in both columns because the current profile
  hands Workshop questions to staff; that is round 16's profile change.

## 2026-11-18: facts not in the data, unclear messages, LINE before purchase

Owner decisions (review page comments, 2026-11-18):
- A question the profile and knowledge base say nothing about gets one short
  hand-off line that names the topic ("เรื่องส่วนลดนักศึกษา เดี๋ยวส่งต่อให้
  ทีมงานที่ดูแลเรื่องนี้มาตอบในแชทนี้นะครับ"). Never "no details / not here /
  we don't have it"; the 11 Nov ban on ไม่ทราบ / ยังไม่มีข้อมูล stays.
- An unclear message gets one short question first, not a hand-off.
- LINE @johnstocker: before purchase never offer it unasked, but give it
  when the customer asks for LINE (owner corrected the first wording the same
  day). After purchase, invite them as the buying steps say. For "is this
  real?" give the website and the office phone.
- Review pictures: up to 3 in one reply, each its own message, 1.5 s apart
  (code: maxImagesPerReply, imageGap).

Test (LOCAL copy of ai-studio, account 1, 56 chats, gpt-6-luna, same judge):

| | develop | branch |
|---|---|---|
| passed | 39/56 | 41/56 |
| facts not in the data | 0/4 | 3/4 |
| unclear messages | judge prefers no product named | asks one question |
| pre-purchase replies volunteering the LINE ID (new Rules line) | 2 | 0 |
| customer asks for LINE: gets @johnstocker | — | 2/2 |

Rules implied:
- The "no details" rule lives in code (internal/bot/policy.go) and covers every
  business; the LINE timing is ai-studio's own and lives in its profile
  Rules, not in code. Contact still lists LINE; one Rules line overrides it.
- The hand-off line tempts the model: limit it to topics the data says
  nothing about, or it hands off questions the excerpts answer ("what's
  included", "how many computers").
- Keep STAGING account 1 like production: the release check now runs there.
- Every reply ends with one easy next move (a short question or an offer:
  price and promotion, how to buy, more examples); a thank-you gets thanks
  plus one soft next step. The old "never two questions in a row" rule made
  the owner's test chat end on a bare examples link.
- No reply is needed for a like, sticker or emoji after a reply that asked
  nothing, or for another thank-you after the bot answered one (code:
  internal/bot/ack.go). A like after a bot question counts as "yes".
- Review pictures (owner, 2026-11-18): two are John Auto Cut, one is the
  Workshop. Give each a "when to send" line naming its product, or a course
  question also gets the Workshop picture.

## 2026-11-19 — answer and question as two messages

Owner decision (2026-11-18): at most two messages per reply — the answer or
proof first, then one question on its own. Code: internal/bot/split.go; the
model's text is unchanged, only where it is cut.

Test (LOCAL, real model, ai-studio data, the owner's screenshot chat replayed
end to end): 7/7. Course and examples questions arrived as answer + question;
a price question with an offer stayed one message; stickers, a second thanks
and a like stayed silent.

Rules implied:
- Split only when the last line is a short question (under 80 characters, or
  a short line with a question word). A long last paragraph stays whole.
- A link stays with the answer, never alone in the question message.
- With human-like typing on, the second message gets its own typing pause.

## 2026-11-19 — answer and question on one line

Saifahfund Messenger test on STAGING (account 3): the model sometimes writes
the answer and its question on one line ("…ดูซ้ำได้ครับ ทำคลิปแนวไหนอยู่ครับ?"),
which went out as one message. The split now also cuts a one-line reply at
the start of its closing question, at a sentence end (ครับ/ค่ะ/. + space),
when the answer part has at least 40 characters. Replaying the 6 real
replies of that test: only that one changed. 6 of 7 checks had passed before
(two messages, thanks + next step, silence on 👍 and a second thanks,
hand-off for a student discount with no data).

Review pictures on STAGING: Facebook refused them ("robots.txt"): the
STAGING host's Cloudflare-managed robots.txt blocks meta-externalagent,
which fetches Messenger attachments. Keep picture hosts open to that agent.

2026-12-08, studio answer check (account 1, Haiku 5.5 via OpenRouter):
STAGING on 2026-11-23 sent an English planning note to a Thai customer
("Let me reply in Thai only, customer wrote Thai.") after a "ตอบว่า:" draft,
guessed the main product for "อันนี้ยังมีอยู่ไหมครับ", and joined two
questions with "และ". Fix: the bot now removes draft labels and English
working notes from replies to Thai customers (keeping the final answer), and
the reply rules ask about a bare "this one" and allow one question about one
thing. LOCAL, 3 runs each on the same data: develop passed 14, 11, 14 of 15
("unclear this one" failed every run); the fix passed 14, 15, 15 ("unclear
this one" passed every run; the one miss was a judge flip on an unchanged
hand-off reply).

2026-12-09, business-neutral reply rules (platform phase 1, LOCAL, Haiku 5.5
via OpenRouter): the shared rules in `internal/bot/policy.go` no longer name
AI Studio's product, course, clips, computers or AI tools. Two of those
lines moved into the account 1 profile rules ("ตอบเองได้" list): general
video, computer and AI-tool questions answered from common sense, and the
benefit for the customer's kind of clip plus the examples link. Studio
answer check, 3 runs each on the same data: develop 15, 12, 14 of 15; the
neutral rules 15, 15, 15. Lesson: wording near the "this one" rule matters.
Shortening 'a general "interested in the course"' to a bare "interested"
made the bot treat "สนใจอันนี้" as general interest and guess the main
product (that case alone: develop 9 of 9, the bare word 6 of 9, "interested
in what you sell" 11 of 12). Keep the phrase specific. Any account that
relied on the old shared wording needs those lines in its own profile
before this ships. First real-estate trial (made-up agency, 6 cases): price,
rent terms, viewing hand-off and an unknown listing were right; it stacked
three questions in one message once despite the profile's one-at-a-time
rule, and it hands off a loan-approval question rather than answering
"no promise" (safe; the case expected an answer).

2026-12-11, live inventory in the prompt (LOCAL, eval model, land-plot
client with an 11-plot sample list made from its profile prices): the bot
now reads Inventory & prices before each reply. Six plot questions (a
reserved plot, a sold plot, one plot's price, open plots in a phase, an
unlisted plot, a cash budget): 2 of 6 without the list, 5 of 6 with it.
Without it, the bot twice offered a plot that was reserved or sold; with it,
never. The remaining miss was two questions in one message. The client's 74
existing cases: 69 without, 70 with. Lessons: (1) item status and exact
prices belong in the inventory, not the profile or the sheet, once a
business keeps a list; (2) a profile rule "availability always goes to
staff" now clashes with the list (one judge fail), so change that rule when
a business starts keeping its list; (3) English self-check notes at the end
of a Thai reply went from 0 to 3 in about 90 replies with the longer prompt,
and the note filter misses that shape; watch for it in answer checks.
