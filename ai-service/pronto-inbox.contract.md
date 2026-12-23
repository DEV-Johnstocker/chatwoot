# Pronto Inbox: reading chats — contract

A business's chats, read from Chatwoot and shown in Pronto to its owner, its
staff and the Pronto team. Issue: DEV-Johnstocker/chatwoot#1. Decisions:
`docs/decisions.md` ("Inbox: reading chats").

## Scope

| Part | Where |
|---|---|
| Views, counts, who sees which chat, sharing of answers | `internal/inbox/` |
| Reading Chatwoot with the reader token, within its limits | `internal/chatwoot/inbox.go`, `inbox_read.go` |
| Files of a message | `internal/media/open.go`, `internal/admin/inbox_file.go` |
| The page, on both addresses | `internal/admin/inbox.go`, `inbox.html` |
| New messages by themselves | `internal/admin/static/admin.js` |
| A look at a session that is no use of it | `PeekSession` in `internal/people/` |

Without script every part works by links; only new messages need a reload.

## Exclusions

- Replying, taking over, giving back, resolving, writing notes, sending files.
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

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
TEST_DATABASE_URL=postgres://... go test -p 1 ./internal/people ./internal/inbox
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

## Only the LOCAL walk covers

No Go test runs `admin.js`. A browser walk against an imitation of Chatwoot,
kept outside this repository, does. The imitation enforces the two limits above.

- A new message appears by itself; the typed search, focus and place stay.
- Nothing is asked while the tab is hidden; less is asked during an outage, and
  it recovers by itself.
- A refresh leaves found chats in place.
- An open page goes to sign-in when its session reaches the idle limit.
- Ten open tabs stay within Chatwoot's limits.

## Evidence

2026-12-24, LOCAL, Chrome, the built program with a throwaway database and the
imitation: the walk had no failure and no refused request with ten tabs open,
a 30 MB file, and four chats with messages of 150,000 Thai letters. Pages seen
at 1280 and 390 px, light and dark, English and Thai.

## Not verified

- A real Chatwoot: the filter's fields, both kinds of file storage through
  `/proxy/`, and the speed of its message search.
- Chatwoot streams each file on one of its few web threads (5 in PRODUCTION, 3
  on STAGING). At most 2 large files are open at once; the effect of slow
  phones on a busy server was not measured.
- Safari, Firefox and a real screen reader.
- STAGING and PRODUCTION.
