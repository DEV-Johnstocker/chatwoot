# Pronto sign-in — contract

Every person has their own sign-in to Pronto: the Pronto team at `/admin`,
clients on an address of their own. Issue: DEV-Johnstocker/chatwoot#1.
Decisions: `docs/decisions.md` ("Sign-in"). Production steps:
`deploy/README.md` ("Sign-in").

## Scope

| Part | Where |
|---|---|
| People, sessions, one-time links, backup codes (schema v30, additive) | `internal/people`, `internal/knowledge/schema_v30.sql` |
| Sign-in, one-time code, invitation, password reset pages | `internal/admin/signin.go` |
| Email over SMTP with TLS | `internal/mail` |
| Client address: sign-in pages and Inventory & prices, own businesses only | `internal/admin/approutes.go` |
| Team page: invite, resend, remove, disable, reset code | `internal/admin/team.go` |
| Settings, second listener, shutdown | `internal/config/signin.go`, `cmd/ai-service/signin.go` |

Roles: `team`, `client_owner`, `client_staff`. One email has one role.

The pages work without script. `admin.js` adds Copy, Show password and the
"2 selected" count; it holds nothing private, so with sign-in on it is served
without signing in, on both addresses.

Off until `PRONTO_SECRET_KEY` and `DATABASE_URL` are both set: `/admin` then
behaves as before, and `/admin/team` and the sign-in pages do not exist.

## Exclusions

- The Inbox: it came later (`docs/decisions.md`, "Inbox").
- Google or any other third-party sign-in.
- Self sign-up: people are invited.
- Retiring the shared password: it stays active. It can create only the first
  team person.
- One-time codes for clients.

## Acceptance gates

```bash
cd ai-service
gofmt -l . && go vet ./... && go test -race ./...
TEST_DATABASE_URL=postgres://…scratch… go test -p 1 ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
docker build -t chatwoot-ai-service:dev .
```

| Rule | Test |
|---|---|
| Without the key, `/admin` is unchanged and the new paths are 404 | `TestPeople_OffWithoutKey`, `TestConfig_AppOff` |
| A wrong setting stops the start and names the variable, never its value | `TestConfig_AppRefused` |
| The client address serves only its own routes | `TestApp_OnlyClientRoutes`, `TestAppServer_Separate` |
| Both addresses stop together; a port that cannot be had stops the start | `TestAppServer_Separate`, `TestAppServer_StopsWhenTheOtherFails`, `TestListen_EitherPortTaken` |
| A client reaches only their own businesses; a refusal changes nothing | `TestApp_OtherBusinessRefused`, `TestApp_OtherBusinessIDsRefused` |
| Refusals at sign-in do not tell who has an account | `TestSignIn_SameAnswerForEveryFailure`, `TestForgot_Silent` |
| Code guessing is bounded per session and per person | `TestCode_FiveTries`, `TestCode_TwentyWrongAnHour` |
| The shared password makes only the first team person, also with two requests at once | `TestTeam_SharedPasswordRefused`, `TestTeam_SharedPasswordCannotMakeTwoAtOnce` |
| Logs carry ids only | `TestLogs_NoSecrets`, `TestSignIn_SetupLeavesNoSecretInTheLog` |
| The QR code is that person's own link, drawn inside a page that is not stored | `TestSignIn_SetupQRCodeIsThisSessionsLink` |
| Only a working invitation link says what it is to | `TestWelcome_SaysWhatTheInvitationIsTo`, `TestWelcome_OnlyAWorkingInvitationSaysAnything` |
| Client staff withdraw their own waiting proposal and nothing else | `TestApp_StaffWithdrawTheirOwnProposal`, `TestApp_WithdrawRefused`, `TestPostgres_WithdrawRefusedChangesNothing` |
| Where the client address names a person, only a client person's email is shown (text a team member types is shown as written) | `TestApp_ClientNeverSeesATeamEmail`, `TestApp_NamesLeftOutWhenPeopleCannotBeRead` |

Manual, on STAGING after `deploy/README.md` steps 1–6: invite a client owner
and client staff, sign in as each on the client address at 1280 px and
390 px, propose a price as staff and confirm it as owner.

## Evidence

2026-12-23, LOCAL (throwaway pgvector container; no real SMTP server).

```
$ gofmt -l . && go vet ./... && go test -race -count=1 ./...
53 packages ok, 4 without test files                                exit 0
$ TEST_DATABASE_URL=<scratch> go test -p 1 -count=1 ./...
53 packages ok, 4 without test files                                exit 0
$ go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...             (go1.27.3)
Your code is affected by 7 vulnerabilities from the Go standard library.
                                                                    exit 1
$ GOTOOLCHAIN=go1.27.5 go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
Your code is affected by 0 vulnerabilities.                         exit 0
$ docker build -t chatwoot-ai-service:dev .
naming to docker.io/library/chatwoot-ai-service:dev done            exit 0
```

The seven findings are fixed in Go 1.27.4 and 1.27.5; CI and the image build
use the latest 1.27.x.

The built program, run with dummy settings against the scratch database
(main address 18480, client address 18490):

```
== sign-in off (no key)
18480/healthz -> 200
18480/admin -> 401
18480/admin/signin -> 404
18490/admin/signin -> 000   (nothing listens)
== sign-in on with client address
18480/healthz -> 200
18480/admin -> 303          (to the sign-in page)
18480/admin/signin -> 200
18490/admin/signin -> 200
18490/healthz -> 404
18490/admin/team -> 404
== client listener address already taken
exit 1  "APP_LISTEN_ADDR: listen tcp 127.0.0.1:55432: bind: address already in use"
```

`docker compose config` on both compose files, with dummy values for the
required variables and none of the sign-in ones: exit 0, the sign-in variables
empty, ports 8080 and 8090 exposed, only 8080 published (loopback).
`MAIL_FROM` resolves to Chatwoot's `MAILER_SENDER_EMAIL` when unset, to
itself when set, and to nothing on STAGING with neither.

Page improvements, same day, LOCAL: the built program in Chrome at 1280 and
390 px, light and dark. macOS's own QR reader read the code on the set-up page
as exactly its link; the key copied without spaces and the backup codes as ten
lines; with the keyboard, no item was hidden behind the status bar.

Not verified: real email delivery, the tunnel hostname, and anything on
STAGING or PRODUCTION.
