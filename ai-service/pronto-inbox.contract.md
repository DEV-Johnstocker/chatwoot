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
| Who gets Chatwoot's threads, in which order | `internal/turns/` |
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
rest is left for the bot. One business gets at most 800 of the 1200, so its
people cannot use up the others' share. One person gets 240 pages, questions
and files a minute (an open tab uses 12 to 24), 30 searches and 60 actions.

### Chatwoot's web threads

Chatwoot works on as many requests at once as it has threads
(`RAILS_MAX_THREADS`, one Puma process); the next one waits, the bot's too.
`CHATWOOT_WEB_THREADS` tells ai-service the same number, and everything the
Inbox does takes a place in one pool (`internal/turns`): reads, files, searches
and what people write.

| | PRODUCTION | STAGING |
|---|---|---|
| Threads | 5 | 3 |
| The Inbox holds at most | 3 | 2 |
| Always free for the bot and Chatwoot's own page | 2 | 1 |
| Of the Inbox's: kept for replies, notes, taking over, giving back, closing | 1 | 1 |
| Pages, pictures, searches, large files and replies with a file share | 2 | 1 |
| Searches and large files together, at once | 1 | 1 |
| Replies with a file, at once | 1 | 1 |

- Who is next: a reply, then a reply with a file, then pages and small pictures,
  then searches and files over 1 MB. Who has waited 2 seconds is as urgent as a
  reply with a file, so nothing waits for ever.
- Among equals the turn goes to the business, and in it to the person, that
  holds and had the least. A business alone may use all places of the table's
  fifth row; as soon as another one waits, the next free place is theirs. The
  longest wait behind somebody else is thus one search or one file.
- A place is held until Chatwoot has answered, also when the reader left:
  Chatwoot does not notice, and works on (rack-timeout ends it after 15 s).
- A file is read from Chatwoot whole before the phone gets any of it, up to 1 MB
  in memory, else in a temporary file without a name. A slow phone therefore
  holds none of Chatwoot's threads. At most 6 files are on disk, 4 for each
  business and 2 for each person, and 18 in memory, 12 and 6. More of them wait. A phone has a minute for each 256 KB and ten minutes for the
  whole file, so the largest one (40 MB) needs about 70 KB a second.
- A file waits up to 15 s for its turn before it is refused, a text 15 s, a
  message with a file a minute.
- A list asks for the last public words of a chat that ends with a note: one
  question for each such chat, at most 25 for a list, kept for 5 minutes.
- On STAGING a reply with a file can wait behind one search or download, and a
  page too. A text never does.

Channels limit a reply too: Messenger and LINE 2,000 letters, Instagram 1,000,
WhatsApp 1,600, TikTok 6,000; a note 10,000 (`internal/inbox/acting.go`). A file
has at most 25 MB, on TikTok 3 MB. Files on their way: 2 for each person, 4 for
each business, 6 in all; a person sends at most 3 messages at once. Whether
somebody may send is asked before the form is read. Of a refused upload at most
1 MB more is read, and of one without a sign-in 256 KB. A refused action draws
the chat again and so counts as a page; past that limit the page says only what
went wrong and keeps the text.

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
| Requests are left for the bot, and by one business for the others | `TestInboxReader_LeavesRequestsForTheBot`, `TestInboxReader_ABusinessLeavesRequestsForOthers` |
| One person has a limit on every page, question and file; past it Chatwoot is asked nothing | `TestInbox_OnePersonCannotAskWithoutEnd` |
| One person looping over chats and one searching without end leave another business its pages | `TestInboxReader_NobodyHoldsUpAnotherBusiness` |
| With 3 and with 5 threads, all kinds of work going on: a call of the bot and a reply do not wait for it | `TestInboxLeavesThreadsForTheBot` (`cmd/ai-service`), `TestTurns_ReplyDoesNotWaitForTheRest` |
| The table of places; nobody starves; a place is held until Chatwoot answers | `internal/turns` |
| Each compose file gives ai-service Chatwoot's number of threads | `TestComposeFilesAgreeOnTheThreads` |
| No turn for an action: nothing is written, and it can be sent again | `TestTurns_WithoutOneNothingIsWritten`, `TestAct_NoTurnIsNotNow` |
| Very long messages are shortened; what cannot be read costs one part, not the page | `TestInboxReader_LongMessagesBlockNothing`, `TestInboxReader_AnEndlessAnswerStops`, `TestInbox_OneChatFailsAloneAndTheListStays` |
| Files come from Chatwoot's own address in either kind of storage; no redirect is followed | `TestOpen_OnlyStoredFilesOfTheChatwootHost` |
| A slow download is not cut off, a stopped one is; a large file waits for its turn, leaves room for pictures, and is done with Chatwoot before a slow phone is | `TestOpen_ALongReadIsNotCutOff`, `TestOpen_AStoreThatStopsIsLeft`, `TestInbox_ALargeFileOutlivesTheServersLimits`, `TestInbox_ALargePhotoWaitsForItsTurn`, `TestInbox_ASlowPhoneHoldsNoThread`, `TestFileSlots` |
| Only pictures known by their first bytes are shown; the rest are downloads | `TestInbox_PicturesAreKnownByTheirBytes`, `TestInbox_Files` |
| Search: filtered before it is cut, says what is missing, limited for each person, stops with its reader, never repeated by a refresh | `TestSearch_StaffSeeTheirsBehindWhatIsHidden`, `TestInbox_SearchSaysWhatIsMissing`, `TestInbox_SearchesOfOnePersonAreLimited`, `TestSearch_StopsWhenItsReaderHasLeft`, `TestInbox_ARefreshNeverSearches` |
| A reader token that Chatwoot refuses is a logged outage | `TestInboxReader_WhatARefusalMeans`, `TestInbox_TheReadersTokenIsAnOutage` |
| Staff notes say "Only your team sees this"; the bot's technical notes stay out | `TestInbox_NotesOfStaff` |
| Nobody who may not see every note can notice one: not by search, preview, time, order, counts, "changed", the length of a chat or a file's address (two limits: "Known and accepted", pages of 25 and rows without words) | `TestInbox_AHiddenNoteIsNotFoundBySearch`, `TestInboxFind_NamesOnlyNeverLooksInMessages`, `TestSearch_NamesOnly`, `TestInbox_AHiddenNoteChangesNothing`, `TestList_ANoteLeavesNoTrace`, `TestInbox_AHiddenNotesFileIsLikeNone` |
| A slow phone's file has an end, and one business leaves places for others | `TestSendSlowly_HasAnEnd`, `TestInbox_OneBusinessLeavesPlacesForFiles` |
| A client's people see only notes written by a person of Pronto, and only those notes' files; when the writers cannot be read, none | `TestInbox_NotesOnlyFromPeopleOfPronto`, `TestPostgres_ChatUserIsOnlyRead` |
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
| A refusal at a limit speaks of this try and sends the person to the chat; the notice of a kept text does not call it unsent | `TestSend_ARefusedUploadIsNotReadToItsEnd`, `TestAct_RefusedOnesCountAsPages`, `TestDrafts_TheNoticeDoesNotSayUnsent` |
| After a refusal the page says that the file has to be chosen again, only when there was one | `TestSend_SaysThatTheFileIsGone` |
| The note box says that a note stops the reply the bot is writing, only while the bot has the chat | `TestInbox_ANoteStopsTheBotsAnswerAndSaysSo` |
| Too long, too late, empty: said before Chatwoot is asked | `TestSend_Limits` |
| Refused actions count as pages, and what went wrong is said also without the chat | `TestAct_RefusedOnesCountAsPages`, `TestSend_SaysHowItWentWithoutTheChat` |
| Slow phones do not fill the memory the bot needs; a picture without a place there is refused after one wait | `TestInbox_SlowPhonesDoNotFillTheMemory`, `TestInbox_NoPlaceForASmallPicture` |
| Nobody holds a turn while they wait to be set up in Chatwoot | `TestHands_AreWaitedForWithoutATurn` |
| A wrong `CHATWOOT_WEB_THREADS` does not keep the service from starting | `TestLoad_ChatwootWebThreads`, `TestInboxTurns_AWrongNumberIsLogged` |
| Refused messages are read in 8 places, 2 for one person, for 10 seconds at most; without a place nothing is read, and a normal message still goes out | `TestSend_RefusedOnesAreReadInFewPlaces`, `TestSend_RefusedOnesDoNotFillTheMemory`, `TestSend_AnUnreadFormIsAnsweredAtOnce` |
| A refused upload is not read to its end; one business leaves places for the others | `TestSend_ARefusedUploadIsNotReadToItsEnd`, `TestSend_TheWholeBodyHasAnEnd`, `TestSignInAgain_ReadsLittleOfAStranger`, `TestSlots` |
| The bot's answer to a `#fix` note is for whoever may read that note, and leaves no trace for others | `TestInbox_TheAnswerToANote`, `TestInbox_AHiddenNoteChangesNothing` |
| Every signed-in page says whose drafts may stay | `TestPages_SayWhoseDraftsMayStay` |
| Files: size, name, type, a slow and a broken upload, nothing left on disk | `TestSend_Files`, `TestSend_ASlowUploadOutlivesTheServersLimits`, `TestSend_AnUploadThatBreaksOffSendsNothing`, `TestSlots` |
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
  only, and is gone after signing out or on any page of somebody else.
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
  to send; it answers the customer's next message. Any staff note always did, and
  the note box says so.
- A client's people search names, phone numbers and chat numbers only, and the
  page says so. Chatwoot's search of messages also finds chats by private notes
  and does not say which message it found. The team searches messages too.
- For everybody a chat's preview, time and place in the list are those of the
  last public words, not of a note. When they cannot be read, the list shows no
  words and the time the customer has waited since, or the chat's beginning.
- When Chatwoot is busy the words before a note may not be read in time, and the
  chat's row then shows none. Somebody may guess from it that a note was written.
  Rows after one of the bot's own notes look the same.
- Chatwoot cuts a list into pages of 25 by its own time, which a note moves. A
  chat with a new note can thus stand on an earlier page than its shown time
  suggests, in the views Mine, Bot is answering, All open and the channels, when
  they hold more than 25 chats. Assignments and status changes move a chat the
  same way.
- `last_seen_at` of a session says when somebody last did something. An open page
  that only refreshes itself does not move it, so it is not a record of who had
  access to a chat, or for how long, and must not be used as one.
- What an Inbox action does in Chatwoot has a place in the pool. The bot's own
  calls and people on Chatwoot's page do not, so many of those at once can still
  make each other wait, and the Inbox.
- Chatwoot runs every outgoing message as a Liquid template. The Inbox refuses
  `{{` and `{%` in what a person writes, and everything ai-service sends goes
  through `internal/liquid`. Chatwoot's own page and the channels' own apps are
  not covered: what staff write there still runs.
- The bot's answer to a `#fix` note is shown when it was written since the bot
  names the note it answers. Older answers stay hidden, for the team too.
- Chatwoot's refusal of a message counts as "not sent" only for the refusals
  known in `internal/chatwoot`. Any other says "it is not certain", because
  Chatwoot can refuse after it has stored the message.
- Chatwoot hands a message to the channel after it has answered us. A channel's
  own refusal shows a moment later, as "Not delivered" with the reason.

## Not verified

- Against a real Chatwoot: taking over, giving back, closing, writing and files,
  and what a real channel answers. No Platform App existed on LOCAL.
- A real Chatwoot: the filter's fields, both kinds of file storage through
  `/proxy/`, and the speed of its message search.
- The threads were measured with imitations that work on 3 and on 5 requests at
  once, not with Puma itself.
- Safari, Firefox and a real screen reader.
- STAGING and PRODUCTION.
