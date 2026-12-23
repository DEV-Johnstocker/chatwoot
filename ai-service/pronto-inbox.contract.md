# Pronto Inbox: reading and answering chats — contract

A business's chats, read from Chatwoot, shown in Pronto to its owner, its staff
and the Pronto team, and answered there under each person's own name. Issue:
DEV-Johnstocker/chatwoot#1. Decisions: `docs/decisions.md` ("Inbox: reading
chats", "Inbox: answering chats").

## Scope

| Part | Where |
|---|---|
| Views, counts, who sees which chat, sharing of answers | `internal/inbox/` |
| Reading Chatwoot with the reader token, within its limits | `internal/chatwoot/inbox.go`, `inbox_read.go` |
| Files of a message | `internal/media/open.go`, `internal/admin/inbox_file.go` |
| The page, on both addresses | `internal/admin/inbox.go`, `inbox.html` |
| New messages by themselves | `internal/admin/static/admin.js` |
| A look at a session that is no use of it | `PeekSession` in `internal/people/` |
| Who may do what with a chat; how long a text and how large a file may be | `internal/inbox/acting.go` |
| Taking over, giving back, closing and writing: the only place that changes a chat | `internal/desk/` |
| The calls for it, as the person | `internal/chatwoot/inbox_write.go` |
| One form, one message (`pronto_inbox_sends`, schema v32) | `internal/inbox/sends.go` |
| The forms, what went wrong in plain words, files on their way to Chatwoot | `internal/admin/inbox_act.go`, `inbox_upload.go` |

Without script every part works by links and forms. Script adds new messages by
themselves, drafts, the name of a chosen file and buttons that say they work.

## Exclusions

- Snooze, saved replies, mentions, merging chats, alerts on a phone, and
  changing or deleting a message that was sent.
- Alerts, Budget and any other field that has no data.
- Pictures that stay with the channel (some of Instagram's): named, not shown.
- Chatwoot's code, settings and limits: unchanged.

## Limits

Chatwoot v4.19.1 has two limits that apply to our calls. Both count in fixed
minutes and count refused calls too:

- 30 `conversations/meta` a minute for each user and business. The reader is
  one user for everybody, the bot's own jobs included.
- 3000 requests a minute from one address, files and the bot's requests included.

Requests a minute, measured by `TestLimits_WhatOpenTabsAskOfChatwoot` for a
business with 5 channels and over 200 open chats, each tab another person on
another chat:

| Open tabs | Channel counts (limit 30) | All requests (limit 3000) | Before: counts, all |
|---|---|---|---|
| 1 | 10 | 102 | 75, 219 |
| 3 | 10 | 198 | 165, 405 |
| 10 | 10 | 536 | 505, 1101 |

The Inbox stops itself at 1200 requests a minute for all businesses together,
about 25 visible tabs on different chats; past that, pages ask less often. The
rest is left for the bot.

Channels limit a reply too: Messenger and LINE 2,000 letters, Instagram 1,000,
WhatsApp 1,600, TikTok 6,000; a note 10,000 (`internal/inbox/acting.go`). A file
has at most 25 MB, on TikTok 3 MB. Files on their way: 2 for each person,
6 in all. Actions: 60 a minute for each person.

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
TEST_DATABASE_URL=postgres://... go test -p 1 ./internal/people ./internal/inbox ./internal/audit
go test -v -run TestLimits ./internal/inbox     # prints the table above
```

| Rule | Test |
|---|---|
| Another business, its chats and its files are 404, and nothing of them shows | `TestInbox_AnotherBusinessIsNotFound`, `TestInbox_AChatOfAnotherBusinessIsNotFound`, `TestInboxList_LeavesOutAnotherBusiness` |
| Staff see what is with people and their own; a role added later sees no more than staff | `TestInbox_StaffSeeWhatIsWithPeople`, `TestInbox_ANewRoleSeesLess` |
| Counts are kept a minute; a refused count is the last one known and fails no page | `TestLimits_WhatOpenTabsAskOfChatwoot`, `TestCounts_ARefusedCountIsTheLastOneKnown`, `TestInbox_ARefusedCountFailsNoPage` |
| Few reads at once, and requests left for the bot | `TestInboxReader_AsksFewThingsAtOnce`, `TestInboxReader_LeavesRequestsForTheBot` |
| Very long messages are shortened; what cannot be read costs one part, not the page | `TestInboxReader_LongMessagesBlockNothing`, `TestInboxReader_AnEndlessAnswerStops`, `TestInbox_OneChatFailsAloneAndTheListStays` |
| Files come from Chatwoot's own address in either kind of storage; no redirect is followed | `TestOpen_OnlyStoredFilesOfTheChatwootHost` |
| A slow download is not cut off, a stopped one is; large files leave room for pictures | `TestOpen_ALongReadIsNotCutOff`, `TestOpen_AStoreThatStopsIsLeft`, `TestInbox_ALargeFileOutlivesTheServersLimits`, `TestInbox_LargeFilesLeaveRoomForPictures` |
| Only pictures known by their first bytes are shown; the rest are downloads | `TestInbox_PicturesAreKnownByTheirBytes`, `TestInbox_Files` |
| Search: filtered before it is cut, says what is missing, limited for each person, stops with its reader, never repeated by a refresh | `TestSearch_StaffSeeTheirsBehindWhatIsHidden`, `TestInbox_SearchSaysWhatIsMissing`, `TestInbox_SearchesOfOnePersonAreLimited`, `TestSearch_StopsWhenItsReaderHasLeft`, `TestInbox_ARefreshNeverSearches` |
| A reader token that Chatwoot refuses is a logged outage | `TestInboxReader_WhatARefusalMeans`, `TestInbox_TheReadersTokenIsAnOutage` |
| Staff notes say "Only your team sees this"; the bot's technical notes stay out | `TestInbox_NotesOfStaff` |
| What an open page asks by itself does not keep a session alive | `TestPeekSession_IsNoUse`, `TestPeekSession_RefusesWhatSessionRefuses`, `TestInbox_AnOpenPageIsNoUseOfTheSession` |
| A click, a file and any POST are use of it, marked or not | `TestInbox_WhatAPersonDoesIsUseOfTheSession` |
| Chat text leaves memory when it runs out | `TestCache_WhatHasRunOutIsGone` |
| What customers write is only ever text | `TestInbox_HostileText` |
| Only the Inbox may ask its own server from a script | `TestUI_HeaderOfEachKindOfPage` |
| Every word has Thai | `TestInbox_EveryWordHasThai` |

Answering. "Nothing sent" is checked at the imitation of Chatwoot, not by the
page's own word:

| Rule | Test |
|---|---|
| Each action is done once, as the person, and leaves an event without text | `TestAct_EachIsDoneOnceAndRemembered`, `TestAct_TheTeamToo` |
| Signed out, disabled or moved meanwhile, wrong business, wrong address, shared password, another site, no platform token: nothing is sent | `TestAct_RefusedAndNothingSent` |
| Client staff cannot reach the bot's chats or closed ones, and land on the list after giving back or closing | `TestAct_StaffCannotReachWhatIsNotTheirs`, `TestAct_WhereItLeads` |
| No reply while the bot or a colleague has the chat; the second person is told who has it | `TestSend_WhenTheBotHasTheChat`, `TestAct_RefusedAndNothingSent`, `internal/desk` |
| A note says that it is one; a form that is unclear is refused | `TestSend_AKindMustBeSaid` |
| One form sends one message; a message that may have arrived is not sent again | `TestSend_TheSameFormOnce`, `TestSend_FailedKeepsTheText`, `internal/desk`, `internal/inbox` |
| What was not sent stays in the box, also without the chat | `TestSend_FailedKeepsTheText`, `TestSend_KeepsTheTextWithoutTheChat` |
| Too long, too late, empty: said before Chatwoot is asked | `TestSend_Limits` |
| Files: size, name, type, a slow and a broken upload, nothing left on disk | `TestSend_Files`, `TestSend_ASlowUploadOutlivesTheServersLimits`, `TestSend_AnUploadThatBreaksOffSendsNothing`, `TestUploadSlots` |
| Every other address still takes plain forms up to 64 KB only | `TestAppForms_OnlyTheReplyBoxTakesFiles` |
| A name before the first message | `TestSend_AsksForANameFirst` |
| What the page offers, by who has the chat | `TestInbox_ReplyBox`, `TestInbox_TheSharedPasswordOnlyReads` |
| The bot is quiet while a person has the chat, and a person's message is neither a customer's nor its own | `TestClassify` in `internal/webhook`, `TestStaffReplyCancelsAWaitingReply`, `TestWaitingReplyChecksTheChatIsStillTheBots`, `TestPauseCancelsAWaitingReply` in `internal/bot` |
| Single chats stay off the lists of changes | `TestPostgres_ChatActionsAreKeptButNotListed` |

## Only the LOCAL walk covers

No Go test runs `admin.js`. A browser walk against an imitation of Chatwoot,
kept outside this repository, does. The imitation enforces the two limits above.

- A new message appears by itself; the typed search, focus and place stay.
- Nothing is asked while the tab is hidden; less is asked during an outage, and
  it recovers by itself.
- A refresh leaves found chats in place.
- An open page goes to sign-in when its session reaches the idle limit.
- Ten open tabs stay within Chatwoot's limits.
- A double click, a reload and Back send nothing twice.
- A draft survives a reload and an ended session, comes back to its person
  only, and is gone after signing out.
- While somebody writes, a new message is announced and does not redraw the
  page.
- A file can be taken back; one that is too big is refused before it is sent.

## Evidence

2026-12-24, LOCAL, Chrome, the built program with a throwaway database and the
imitation: the walk had no failure and no refused request with ten tabs open,
a 30 MB file, and four chats with messages of 150,000 Thai letters. Pages seen
at 1280 and 390 px, light and dark, English and Thai.

Answering, same day and set-up: every action, each refusal, a lost answer, two
people taking one chat, files, a phone without script, both languages.

## Known and accepted

- Somebody answering in Chatwoot itself in the same second can still cross with
  a reply from here: Chatwoot has no "only if nobody took it".
- A private note in a chat the bot has makes the bot drop the reply it was about
  to send; it answers the customer's next message. Any staff note always did.
- Chatwoot fills in `{{...}}` in what agents write; a reply with such text
  arrives filled in or without it.
- Chatwoot hands a message to the channel after it has answered us. A channel's
  own refusal shows a moment later, as "Not delivered" with the reason.

## Not verified

- Against a real Chatwoot: taking over, giving back, closing, writing and files,
  and what a real channel answers. No Platform App existed on LOCAL.
- A real Chatwoot: the filter's fields, both kinds of file storage through
  `/proxy/`, and the speed of its message search.
- Chatwoot streams each file on one of its few web threads (5 in PRODUCTION, 3
  on STAGING). At most 2 large files are open at once; the effect of slow
  phones on a busy server was not measured.
- Safari, Firefox and a real screen reader.
- STAGING and PRODUCTION.
