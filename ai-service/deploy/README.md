# Production deploy

How Chatwoot and ai-service run in production and how to release a change
(DEV-Johnstocker/chatwoot#1). This repository is public: hostnames of internal
tools, IP addresses, IDs and secrets are not written here. The owner holds
them; on John's machine they are in the workspace `.env.supabase` and Claude's
memory notes.

## What runs

Dokploy (v0.31) on the VPS deploys `ai-service/deploy/dokploy-compose.yml` from
branch `production` of this fork (staging deploys `develop`). Auto-deploy is
off. Only a promote (below) or `/deploy` moves `production`, so a redeploy
never picks up develop commits nobody approved.

| Service | Profile | Notes |
|---|---|---|
| `rails` | always | Chatwoot `v4.19.1`; runs `db:chatwoot_prepare` then Puma. Healthy when `/api` answers |
| `sidekiq` | always | Starts after `rails` is healthy, so jobs never meet an unmigrated schema |
| `redis` | always | Password in a private config file; append-only |
| `ai-service` | `ai` | Built from `ai-service/`; VPS loopback `127.0.0.1:18080` for `/admin` over SSH. With sign-in on, port 8090 (not published) is the client address |
| `cloudflared` | `admin` | Cloudflare Tunnel for `https://ai-admin.johnstockeraistudio.com`; ingress forwards only `^/admin`. With sign-in on, also the client hostname (see "Sign-in") |

Production sets `COMPOSE_PROFILES=ai,admin`. There is no Postgres service:
both apps use Supabase.

## Routing

Traefik (managed by Dokploy) serves `https://pronto.johnstockeraistudio.com`:

- `/webhooks/chatwoot` → `ai-service:8080` (the Agent Bot webhook URL).
- `/webhooks/messenger` → `ai-service:8080` (the Meta app's Messenger callback;
  ai-service checks the signature and forwards to Chatwoot's `/bot`, see
  `ad-tracking.contract.md`). Added 2026-12-08.
- everything else → `rails:3000`.

These domain rules live in the Dokploy UI, not in git. If you change them,
update this section in the same PR.

The old host `chat.johnstockeraistudio.com` (the address before the Pronto
rename on 2026-11-09) is proxied by Cloudflare and a zone redirect rule sends
every request to the same path on `pronto.` with a 308. The Messenger
callback in the Meta app is `https://pronto.johnstockeraistudio.com/webhooks/messenger`
(since 2026-12-08; before that `/bot`). Moving it back to `/bot` is the
rollback for ad tracking. The same Meta app and Page also feed STAGING, so
pointing the callback at STAGING takes Messenger away from PRODUCTION.
Keep the DNS records under `chat.`: Resend's sending records for
`alerts@chat.johnstockeraistudio.com` live there. The two Dokploy domains for
`chat.` are left in place, so removing the redirect rule and un-proxying the
record is a complete rollback.

## Environment

Set in the Dokploy environment tab. Names only; values never go in git or in
a chat.

- Chatwoot: `SECRET_KEY_BASE`, `FRONTEND_URL`, `CHATWOOT_DATABASE_URL`,
  `REDIS_PASSWORD`, `MAILER_SENDER_EMAIL`, `SMTP_ADDRESS`, `SMTP_PORT`,
  `SMTP_USERNAME`, `SMTP_PASSWORD`. A missing required value fails the deploy
  (`${VAR:?}`).
- ai-service: `CHATWOOT_BOT_TOKEN`, `CHATWOOT_WEBHOOK_SECRET`,
  `AI_ADMIN_PASSWORD`, `AI_DATABASE_URL`, `LLM_BASE_URL`, `LLM_API_KEY`,
  `LLM_MODEL`, `LLM_FALLBACK_*`, `EMBED_BASE_URL`, `EMBED_API_KEY`,
  `EMBED_MODEL`. Settings saved on `/admin` override the `LLM_*`/`EMBED_*`
  values. Optional: `EMBED_FALLBACK_*` (backup route to the same embedding
  model), `REPLY_DELAY` (default `4s`), `TYPING_SPEED` (default `12` characters a second, `0` = off), `TYPING_MAX` (default `8s`), `CHATWOOT_READER_TOKEN`,
  `BOT_RESOLVE_AFTER` (default `22h`, `0` = never resolve finished chats),
  `SLACK_ALERT_WEBHOOK_URL` (the bot's own alerts; an incoming webhook to
  `#chatwoot-ai-service`, may be the same one as `SLACK_BACKUP_WEBHOOK_URL`),
  `ALERT_HANDOFF_SHARE` (default `0.5`), `REPLY_LIMIT` (default `30`, `0` =
  off), `REPLY_LIMIT_WINDOW` (default `1h`). `ALERT_ENVIRONMENT` is set in the
  compose file. `BOT_NUDGE_AFTER` / `BOT_NUDGE_TEXT` / `BOT_NUDGE_ACCOUNTS`
  / `BOT_NUDGE_WRITE` (one follow-up to quiet priced chats; off by default,
  see the ai-service README). They are only the defaults: the owner's
  per-account choices on `/admin/nudge` are kept in `nudge-settings.json` on
  the data volume (not in the database backup either) and win.
  The alert and reply-limit variables are defaults: once the owner saves
  `/admin/alerts`, `/data/alert-settings.json` wins (it sits on the same
  volume as `settings.json` and, like it, is not in the database backup).
- `CHATWOOT_READER_TOKEN` is the access token of a dedicated Chatwoot user,
  "AI Reader", used to re-read chats, to assign handoffs by workload and to
  show chats in the Inbox (without it that page is off; when Chatwoot refuses
  it, the log says so at ERROR and the page shows an outage). Keep
  that user an **Agent** (never Administrator), a member **only** of the
  inboxes the bot answers, and **Offline** (it is never given chats, but an
  online status adds noise). Its token can act as an agent in those inboxes,
  so treat it as a password. Create the `bot-handoff`, `kb-gap` and
  `comment-lead` labels in Chatwoot (Settings, Labels) in every account the
  bot serves. Chatwoot stores a label the bot adds either way, but shows it
  on the chat and in filters only once the label exists there.
- Tunnel: `CF_TUNNEL_TOKEN`.
- Sign-in (all optional, see "Sign-in"): `PRONTO_SECRET_KEY`,
  `APP_LISTEN_ADDR`, `APP_PUBLIC_URL`, `ADMIN_PUBLIC_URL`, `MAIL_FROM`. It
  sends mail with Chatwoot's `SMTP_*` values above, from
  `MAILER_SENDER_EMAIL` when `MAIL_FROM` is empty.
- `CHATWOOT_WEB_THREADS` is set in the compose file, always to the same number
  as `RAILS_MAX_THREADS` (a test compares them): the Inbox leaves 2 of 5
  threads, or 1 of 3, to the bot. Not for Dokploy's environment. A missing or
  wrong number is logged as an error and taken as 3; the service starts.
- `CHATWOOT_PLATFORM_TOKEN` (optional, needs sign-in): the token of a Chatwoot
  Platform App made for this environment and given each business. People then
  answer chats under their own names; empty means a read-only Inbox. It can act
  as every person it made, so treat it as a password. While it is empty, people
  removed on *Team* are not taken out of Chatwoot; that is done when it is back.
  Keep the same Platform App: a new one may not use the people the old one made
  (see "Chat access could not be set up").
- GitHub Actions secrets (not Dokploy) for the nightly answer smoke check:
  `SMOKE_LLM_BASE_URL`, `SMOKE_LLM_API_KEY`, `SMOKE_LLM_MODEL`,
  `SMOKE_EMBED_BASE_URL`, `SMOKE_EMBED_API_KEY`, `SMOKE_EMBED_MODEL`. Use a
  separate, spend-limited key; it never touches production.
- Compose: `COMPOSE_PROFILES=ai,admin`, `COMPOSE_BAKE=false`.

## Sign-in

Each person's own sign-in is off until `PRONTO_SECRET_KEY` is set. Do the
steps in this order, on STAGING first and then on PRODUCTION, naming the
environment at each one. `example.com` stands for the real hostnames.

1. **Release schema v30 with sign-in off.** Set none of the sign-in variables
   yet. STAGING releases when `develop` deploys; after that deploy check that
   the five tables below and the `vector` extension exist. PRODUCTION: release by hand
   ("Release a change by hand": the promote refuses schema changes), taking the
   backup first and rebuilding `restore-check`; `Migrate` applies v30 when the
   new version starts. Then check that `pronto_users`, `pronto_user_accounts`,
   `pronto_sessions`, `pronto_links` and `pronto_backup_codes` and the
   `vector` extension exist, and that `/admin` is as before.
2. **Tunnel hostname (owner).** Cloudflare Zero Trust → the environment's
   tunnel → *Public hostnames* → add the client hostname, path
   `^/(admin.*)?$`, service `http://ai-service:8090` (STAGING:
   `http://stg-ai-service:8090`). **Do not add an Access application for it**,
   and check that no wildcard one covers it: clients cannot pass Access. The
   existing `/admin` hostname keeps its Access application and port 8080. The
   new hostname answers an error until step 4.
3. **Variables, all in one single save (owner).** Run
   `openssl rand -base64 32`, keep the output in a password manager, and enter
   these in the app's Dokploy environment, saving once:
   - `PRONTO_SECRET_KEY`: that output. Never in git or a chat. STAGING and
     PRODUCTION get different keys. Losing or changing it means everybody sets
     up their one-time code again (see "Getting back in").
   - `APP_LISTEN_ADDR=:8090`
   - `APP_PUBLIC_URL=https://app.example.com` (the client hostname)
   - `ADMIN_PUBLIC_URL=https://team.example.com` (the existing `/admin`
     hostname)

   **Never save `PRONTO_SECRET_KEY` or `APP_LISTEN_ADDR` alone:** either one
   without the rest stops ai-service at start, so the bot stops too, and a
   deploy can come at any time (STAGING deploys itself after a green push to
   `develop`). The log line names the variable at fault.

   Mail needs nothing new where Chatwoot's `SMTP_*` and `MAILER_SENDER_EMAIL`
   are set; set `MAIL_FROM` only for another sender. With `SMTP_ADDRESS` empty,
   as on STAGING by default, invitation links are shown to the inviter.
   Before saving, check that `MAILER_SENDER_EMAIL` is a valid address such as
   `"Pronto <no-reply@example.com>"`, and that the SMTP username and password
   are not set without `SMTP_ADDRESS`, since either stops the start once the
   key is set.
4. **Redeploy and check.** `https://app.example.com/admin/signin` answers 200
   without an Access prompt, `/healthz` and `/admin/team` there answer 404, and
   the `/admin` hostname still asks for Access.
5. **Let team people through Access (owner), before inviting them.** The
   `/admin` hostname admits only the emails its Access *Allow* policy names, so
   a Pronto team person whose email is not in it cannot open their link. Add
   the email to that policy, and remove it again after you disable the person.
   (On STAGING that one Access application also covers the Chatwoot hostname.)
   Passing Access does not sign anybody in to ai-service: they still meet the
   personal sign-in page. The one exception is an owner shortcut, where
   `CF_ACCESS_ADMIN_AUD` and `ADMIN_EMAILS` are configured; the compose files
   do not pass them.
6. **First Pronto team person, straight away.** Open `/admin?basic=1` on the
   `/admin` hostname (or over the SSH tunnel) and give the shared password.
   Do this in a private window and close it afterwards: a browser keeps
   sending the shared password, and later work would be recorded as "admin
   password".
   Then *Team* → invite yourself as *Pronto team*, open the link, set your
   password, sign in and set up the one-time code. Until this is done, whoever
   holds the shared password can do it. Wrong address: disable it on *Team* and
   invite the right one.
7. **Everybody else.** Sign in as that person, then invite them. The shared
   password gets a refusal. Clients need no Access step. Invite a **second
   Pronto team person** straight away: the only team person cannot be disabled
   and, with mail off, cannot get a new password.

**Switch it off:** remove `PRONTO_SECRET_KEY` **and** `APP_LISTEN_ADDR` in one
save (the listener without the key stops the start), redeploy, and `/admin` is
as before. Remove the client hostname from the tunnel, and from the Access
policy any email added for a team person. The tables stay, so setting the same
key again brings every sign-in back.

**Getting back in.**

- *Forgotten password, mail on:* "Forgot your password?" on the sign-in page.
- *Forgotten password, mail off:* on *Team*, **Disable** the person, then
  invite them again. This drops their other businesses, so invite them to each
  one again. It does not work for the only Pronto team person (see step 7).
- *`PRONTO_SECRET_KEY` lost or changed:* codes from the authenticator apps
  stop working with an error. Backup codes still work. On *Team*, use **Reset
  code** for each person; if nobody can sign in, do it with the shared
  password (in a private window, as in step 6).

**Chat access could not be set up.** Someone sees "Your chat access could not be
set up. Ask the Pronto team.", and the log has the error "Chatwoot user could
not be set up" with their `user_id`. Look at the end of that line:

- *`Non permissible resource`:* `CHATWOOT_PLATFORM_TOKEN` belongs to another
  Platform App than the one that made the person's Chatwoot user, for example
  because the app was made again. Put the old app's token back if it still
  exists. Otherwise give the new app the users, in the Chatwoot Rails console,
  with the app's own name:

  ```ruby
  app = PlatformApp.find_by!(name: "Pronto")
  User.where("email LIKE ?", "pronto-%@inbox.invalid").find_each do |user|
    app.platform_app_permissibles.find_or_create_by!(permissible: user)
  end
  ```

- *`status 401` without those words:* the token itself is wrong.

The next use of the Inbox tries again. People waiting to be taken out of
Chatwoot are tried again within the hour; until then they are still in it, but
Pronto no longer lets them in. Restoring one of the two databases needs no
repair: each user is found again by its address.

**After restoring a real backup**, sessions and links that were ended or used
since the backup work again. End them all:

```sql
DELETE FROM pronto_sessions;
UPDATE pronto_links SET used_at = now() WHERE used_at IS NULL;
```

People disabled since the backup are enabled again too: check who was disabled
since (your own records and the history of the old database, if it can still
be read) and disable them again on *Team*.

**Client addresses.** The per-address try limits read `CF-Connecting-IP`, and
only from a private or loopback peer, which the tunnel connector is; Cloudflare
sets that header itself on the requests it forwards. Never publish port 8090 or
give it a Dokploy domain. Another container on the same Docker network could
send its own header; the limits across all addresses still hold.

## Staging

A second Dokploy app on the same VPS runs `deploy/dokploy-compose.staging.yml`
(DEV-Johnstocker/chatwoot#37). It is the production stack with its own
Postgres 17 + pgvector container instead of Supabase, memory and CPU caps
(about 2.3 GB in total; about 1 GB in use when idle), services named `stg-*`,
and no public route: one Cloudflare Tunnel serves both hostnames behind
Cloudflare Access, plus, with sign-in on, a client hostname without Access.
**Never add a Dokploy domain to the staging app**, and keep
its *Isolated Deployment* on, so staging never shares a network with
production.

| Hostname | Goes to | Access |
|---|---|---|
| `pronto-staging.johnstockeraistudio.com` | `stg-rails:3000`, except `/webhooks/chatwoot` → `stg-ai-service:8080` | owner emails; `/webhooks/chatwoot` bypasses Access (HMAC-signed), added only after the real webhook secret is set |
| `ai-admin-staging.johnstockeraistudio.com` | `stg-ai-service:8080`, only `^/admin` | owner emails, and invited Pronto team people |
| `app-staging.example.com` (the client hostname, see "Sign-in") | `stg-ai-service:8090`, only `^/(admin.*)?$` | **none**: clients sign in themselves |

The old staging host `chat-staging.johnstockeraistudio.com` redirects (308)
to `pronto-staging` through the same Cloudflare redirect rule set.

Inside the stack, ai-service calls Chatwoot at `http://stg-rails:3000`
(`FORCE_SSL` is off; Cloudflare terminates TLS). Staging data is fake: never
copy production customer data into it. `/admin` over SSH:
`ssh -N -L 8082:127.0.0.1:18081 llmopshostinger` → `http://localhost:8082/admin`.

**Environment (staging app, Dokploy):** `SECRET_KEY_BASE`, `FRONTEND_URL`
(`https://pronto-staging.johnstockeraistudio.com`), `STAGING_DB_PASSWORD`,
`AI_DB_PASSWORD` (ai-service's own database role), `REDIS_PASSWORD`,
`AI_ADMIN_PASSWORD`, `CF_TUNNEL_TOKEN` (the staging tunnel's, not
production's), `LLM_API_KEY`/`EMBED_API_KEY` (the spend-limited CI key),
`LLM_MODEL`, `EMBED_MODEL`, `CHATWOOT_BOT_TOKEN`, `CHATWOOT_WEBHOOK_SECRET`
(both required: random placeholders from `openssl rand -hex 32` until the
Agent Bot exists), `COMPOSE_PROFILES` (empty until the bot exists, then
`ai`), `COMPOSE_BAKE=false`. SMTP is optional.
**Uploads (R2):** STAGING keeps Chatwoot uploads in the private R2 bucket
`pronto-staging-uploads`. Facebook fetches pictures from short-lived signed R2
links, because it cannot pass Cloudflare Access or the zone's managed
robots.txt on `pronto-staging`. Set `ACTIVE_STORAGE_SERVICE=s3_compatible`,
`STORAGE_BUCKET_NAME=pronto-staging-uploads`,
`STORAGE_ENDPOINT=https://<account id>.r2.cloudflarestorage.com`, and an R2
API key limited to that bucket as `STORAGE_ACCESS_KEY_ID`/`STORAGE_SECRET_ACCESS_KEY`.
Without these, uploads stay on the `storage_data` volume. Files uploaded
before the switch stay there and are not copied.
Never reuse a production secret. The staging compose ID goes in the
workspace `.env.supabase` as `DOKPLOY_STAGING_COMPOSE_ID`.

**Commands:** `dokploy.py --target staging status|deploy|verify`. It refuses
if the staging compose ID equals production's, refuses a deploy with less
than 10 GB free on the VPS, and `verify` checks that Access guards
`/api`, `/installation/onboarding` and the staging `/admin`. Seed the sample shop and
check answers in one step:

```bash
ssh llmopshostinger 'docker exec <staging-app>-stg-ai-service-1 /answer-eval \
  -seed-kb /testdata/sample-kb/faq.json -cases /testdata/answers-smoke.json -min-pass 0.8 -strict-faithful'
```

`-seed-kb` refuses an account that already holds knowledge it did not add.

**Reset** (destroys staging data only): stop the staging app in Dokploy,
delete its `postgres_data`, `redis_data`, `storage_data` and `ai_data`
volumes, then redo first-time setup steps 4–6 below.

**First-time setup (owner):**

1. Dokploy → the project → *Create service* → *Compose*: name `chatwoot-staging`,
   provider GitHub, this repository, branch `develop`, compose path
   `ai-service/deploy/dokploy-compose.staging.yml`, auto-deploy off. No domains.
2. Cloudflare Zero Trust → *Networks → Tunnels* → create tunnel
   `chatwoot-staging` (cloudflared). Copy its token into the staging env as
   `CF_TUNNEL_TOKEN`. Public hostnames: `chat-staging` (any path) →
   `http://stg-rails:3000`; `ai-admin-staging` path `^/admin` →
   `http://stg-ai-service:8080`.
3. Cloudflare Zero Trust → *Access → Applications*: one app for
   `pronto-staging.johnstockeraistudio.com` and `ai-admin-staging…` with an
   *Allow* policy for the owner emails. Do this **before** the first deploy:
   Chatwoot's onboarding page lets the first visitor create the super admin.
4. Fill the staging env (above) with `COMPOSE_PROFILES` empty, deploy, then
   `dokploy.py --target staging verify`.
5. Chatwoot first login (through Access): create the super admin on the
   onboarding page, an account, a Website inbox, and an Agent Bot whose
   webhook URL is `https://pronto-staging.johnstockeraistudio.com/webhooks/chatwoot`;
   connect the bot to the inbox. The URL must be the public one: Chatwoot
   refuses webhook hosts without a public IP ("has no public ip addresses"),
   so `http://stg-ai-service:8080` does not work in production mode.
6. Put the bot's real token and secret in the staging env, set
   `COMPOSE_PROFILES=ai`, deploy again. Only now add the tunnel route
   `chat-staging` path `^/webhooks/chatwoot` → `http://stg-ai-service:8080`
   and drag it to **first place** (routes match top to bottom; below the
   catch-all it never matches), plus a second Access app for
   `pronto-staging.johnstockeraistudio.com/webhooks/chatwoot` with a *Bypass*
   policy (Everyone). Then seed the sample shop into the bot's account
   (`-seed-account <id>`; the first account Chatwoot creates is not always 1).

**Auto-deploy (#38):** `.github/workflows/ai-service-staging.yml` runs after
the `ai-service` CI succeeds on a push to `develop`. It deploys staging,
runs `verify` and the answer smoke check on staging, and sets the commit
status `staging` (pending → success/failure). One run at a time; a newer
commit replaces a queued one. A failed check leaves the new version running
and marks `staging` red. Manual run with *fail_verify* proves the red path.

- Dokploy: the token in `DOKPLOY_STAGING_API_KEY` belongs to a member user
  that can reach the staging environment only; every run first checks it
  cannot read the production compose and stops if it can.
- VPS: the key in `STAGING_SSH_KEY` is bound in `/root/.ssh/authorized_keys`
  to the forced command `/usr/local/bin/staging-ci`
  (`deploy/staging/staging-ci.sh`), which accepts only `free-gb`,
  `containers` and `smoke`. `smoke` runs the 15 cases in
  `testdata/answers-smoke-studio.json` on staging account 1, the ai-studio
  business with its own profile and knowledge base (owner's choice,
  2026-11-18). Keep account 1 like production and try experiments on
  account 3, or they change the release check. Cases the AI provider could not
  finish (429 on the primary and the fallback) are reported as skipped and
  left out of the pass rate; at least 5 must complete. After changing the script,
  copy it to `/usr/local/bin/staging-ci` on the VPS again. When appending to `authorized_keys`, make sure
  the file ends with a newline first: a key glued onto the previous line
  breaks both keys.

## Promote to production

The usual release (#39). After a PR merges into `develop`, CI passes and the
staging workflow deploys and checks it (commit status `staging`). When that
staging run ends green, the promote workflow starts by itself on the newest
develop commit with green staging, and the owner gets one approval request.
It can also be run by hand: **Actions → ai-service promote → Run workflow** (or
`gh workflow run ai-service-promote.yml -f sha=<sha>`; empty = newest develop
commit with green staging).

No approval request is sent when production would not change: the range holds
only docs and tests (`*.md`, `ai-service/docs/`, `*_test.go`, the deploy and
promote `test_*.py`), or an automatic run finds production already on the
commit. `production` then stays where it is, and the next real promote ships
those commits too. `testdata/` counts as a real change: the image ships it.

A run waiting for approval holds the production queue. A newer automatic run
waits behind it (GitHub keeps only the newest waiting one); reject the older
run to let the newer one go, or approve it and the newer one follows.


1. `check` (no secrets) refuses a commit that is not on `develop`'s
   first-parent line, has no green `staging` status from the staging workflow,
   is older than production, or whose range can change a production database
   (`internal/knowledge/schema*.sql`, `internal/knowledge/postgres.go`, or
   `deploy/dokploy-compose.yml`, where a Chatwoot image bump runs Chatwoot's
   migrations). Its summary lists what would ship. `dry_run` stops here.
2. `promote` waits in the GitHub Environment `production` until the owner
   approves. It then fast-forwards `production` to the commit, deploys,
   checks that Dokploy deployed exactly that commit, and runs `verify` (public
   checks; the job has no SSH key, so container health is not read).
3. If deploy or verify fails after the branch moved, it moves `production`
   back to the previous commit and redeploys it.

Secrets: `DOKPLOY_URL` and `DOKPLOY_COMPOSE_ID` (repository) and
`DOKPLOY_PRODUCTION_API_KEY` (environment `production` only). The environment
has the owner as required reviewer and admits runs from `develop` only, so the
key never reaches a workflow file from another branch. Agents never approve a
pending production deployment; only the owner clicks it.

## Release a change by hand

For a schema change (the promote refuses it: the backup comes first) or when
GitHub is unavailable. In Claude Code, run `/deploy`
(`ai-service/.claude/skills/deploy/`): it runs steps 3–5 below with the
checks, using `dokploy.py status|deploy|verify`. Without Claude Code, follow
the steps by hand. Step 4 moves `production` first:
`git push origin <sha>:refs/heads/production` (fast-forward only).

1. Open a PR into `develop`; CI (`.github/workflows/ai-service.yml`) must pass
   on the exact head. Merge with `gh pr merge --match-head-commit <sha>`.
2. Schema change? Follow `../AGENTS.md` §5 first: backup → apply → check tables
   and the `vector` extension. `Postgres.Migrate` applies new versions on start.
   Before the deploy, rebuild `restore-check` from the commit being deployed
   and reinstall it in `/opt/aisvc-backup/` (see "Scheduled backups"): it
   checks the schema version and table list compiled into it, so an old binary
   fails the next nightly drill and sends a false alert. A new binary also
   passes on the previous version's dumps (its Migrate brings them up).
3. Check that no other deploy is running: Dokploy → Deployments, or the API
   `deployment.allByCompose`. Two sessions once deployed ten minutes apart.
4. Get the owner's go-ahead, then deploy: Dokploy → Deploy, or the API
   `compose.deploy` (`POST /api/compose.deploy` with header `x-api-key`).
5. Verify:
   - all containers up; `rails` and `redis` healthy; `sidekiq` without errors;
   - `https://pronto.johnstockeraistudio.com/api` → 200 and `/app/login` → 200;
   - `/admin` on the public domain → 404;
   - an unsigned `POST /webhooks/chatwoot` → 401;
   - `ai-admin.johnstockeraistudio.com/admin` asks for Cloudflare Access.

Rollback: move `production` back to the previous commit and deploy (the promote
workflow does this itself when verify fails), or revert the PR, merge and
promote again. Rolling back code does not roll
back a schema change.

- Below schema v15 code (or while old and new replicas overlap), a source an
  AI app proposed is not understood: AI approvals shows it as a blank card,
  and approving it there drops the proposal. Before such a rollback, approve
  or reject the waiting ones listed by `SELECT id, account_id, target FROM
  ai_pending_changes WHERE kind = 'source'`, or accept that the app must
  propose them again.
- Below schema v7 code (or while old and new replicas overlap), an app approved
  by a team member can become a grant with no approver, which removing that
  member does not disconnect. After such a rollback, check
  `SELECT id, client_name, created_at FROM oauth_grants WHERE approved_by IS NULL
  AND created_at > '<rollback time>'` and disconnect unexpected ones on
  Connect AI tools.
- Below schema v11 code, data feeds are not understood: an older binary may
  check a feed's file as if it were a web page, and removing a feed there
  leaves its row documents behind. Before such a rollback, remove the data
  files on Knowledge base (which deletes their rows), or accept that the
  older code keeps the rows it last saved.
- Below schema v4 code, expired and scheduled knowledge comes back: older code
  ignores `valid_from`/`valid_until`. Before such a rollback, delete or edit
  dated documents whose window is closed, or accept that the bot may quote
  them again.

## Restore drill

A backup counts only once it has been restored. `restore-drill.sh` restores a
`pg_dump -Fc` backup of the ai-service database into a throwaway
`pgvector/pgvector:pg17` container (data in RAM, port on 127.0.0.1 only,
removed on exit) and runs `restore-check`: `Migrate`, then the `vector`
extension, the schema version, every table `Migrate` creates, minimum row
counts and one vector query. It prints counts only, never row content. Run it
on the host that keeps the backups, so customer data stays there.

```bash
# on your machine, from ai-service/
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o restore-check ./cmd/restore-check
# copy restore-check and deploy/restore-drill.sh to the backup host, then there:
./restore-drill.sh <backup>.dump ./restore-check -min-rows kb_documents=1,kb_chunks=1,business_profiles=1
```

Exit 0 = pass, 1 = a check failed, 2 = the restore itself failed. Use the
Postgres major version of the source database (`RESTORE_DRILL_IMAGE`); a
Supabase dump needs its `extensions` schema, which the script recreates.
`restore-check` reads `RESTORE_DATABASE_URL` and refuses any non-local host,
so it cannot migrate production by mistake. Evidence and open gaps:
`restore-drill.contract.md`.

## Scheduled backups

`backup.sh` runs daily at 03:00 (VPS time, Asia/Bangkok) from a systemd
timer: a read-only `pg_dump -Fc -n public` of the production ai-service
database (URL read from the running container, pgx `pool_*` options
stripped, never printed), a `.sha256` next to it, then the restore drill on
that dump. Only after the drill passes does it delete dumps older than the
newest `BACKUP_KEEP_DAYS` dates (default 7); a dump that fails the drill is
kept as `aisvc-failed-*.dump` and older backups stay untouched.

Install or update on the VPS (as root), from the reviewed commit:

```bash
install -d -m 700 /opt/aisvc-backup
install -m 700 deploy/backup.sh deploy/restore-drill.sh restore-check /opt/aisvc-backup/
install -m 600 deploy/backup/aisvc-backup.env.example /etc/aisvc-backup.env   # first time; set BACKUP_SOURCE_CONTAINER
install -m 644 deploy/backup/aisvc-backup.service deploy/backup/aisvc-backup.timer /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now aisvc-backup.timer
systemctl start aisvc-backup.service          # one run now
journalctl -u aisvc-backup.service -n 50      # result: "OK ... verified"
systemctl list-timers aisvc-backup.timer      # next run
```

`restore-check` is the Linux build from "Restore drill" above. Tests for the
URL cleaning, retention and offsite settings: `bash deploy/backup_test.sh`
(CI runs them).

**Offsite copy (Cloudflare R2).** After the drill passes, the dump and its
`.sha256` are uploaded to `daily/` in a private R2 bucket with `curl
--aws-sigv4` (no extra tools). The upload carries the SHA-256, which R2
checks, and a HEAD afterwards must match the local size. A bucket lifecycle
rule deletes `daily/` objects after 30 days and aborts unfinished uploads
after 1 day. Set `R2_BACKUP_ENDPOINT` and `R2_BACKUP_BUCKET` in
`/etc/aisvc-backup.env`, and the keys of an R2 token limited to that bucket
(Object Read & Write) in `/etc/aisvc-backup-r2.env`, mode 600. An upload
failure keeps the verified local backup and exits 3, which marks the
systemd run failed. To restore from R2: download `daily/<name>` and its
`.sha256`, run `sha256sum -c`, then `restore-drill.sh` or `pg_restore`.

**Failure alert (email via Resend, and Slack).** `aisvc-backup.service` has
`OnFailure=aisvc-backup-alert@%n.service`, so `deploy/backup/alert.sh` runs
only when a backup run fails (exit 1, 2 or 3, timeout or kill) and sends the
unit, exit status in plain words and the last 30 log lines to every
configured channel; one failing does not stop the other. A successful run
sends nothing. Settings in `/etc/aisvc-backup-alert.env` (mode 600):
`RESEND_BACKUP_ALERT_KEY` (Resend key with Sending access for the sender's
domain only) and `ALERT_TO` for email; `SLACK_BACKUP_WEBHOOK_URL` (incoming
webhook of a Slack app with only the `incoming-webhook` scope, posting to
the project channel) for Slack. Install alongside the backup:

```bash
install -m 700 deploy/backup/alert.sh /opt/aisvc-backup/
install -m 644 'deploy/backup/aisvc-backup-alert@.service' /etc/systemd/system/
systemctl daemon-reload
# test the real path with a unit that fails on purpose:
systemd-run --unit=aisvc-backup-alerttest -p OnFailure=aisvc-backup-alert@aisvc-backup-alerttest.service.service /bin/sh -c 'exit 3'
```

Tests: `bash deploy/backup/alert_test.sh` (CI runs them).

## Model provider check (Slack)

On 2026-11-10 the OpenAI key behind both bots ran out of credit. Nothing
alerted, and the staging smoke check was the first sign. Now
`aisvc-openai-check.timer` runs `deploy/monitor/openai-check.sh` every 30
minutes on the VPS. For each running `*ai-service-1` container (production
and staging) it does two things:

- It sends one tiny embeddings request with the key and base URL from that
  container's env (`EMBED_*`, falling back to `LLM_*`). The cost is about
  $0.0000002 per run.
- When the primary fails, it probes the embeddings fallback
  (`EMBED_FALLBACK_*`). If the fallback answers, the state is a ⚠️ warning
  ("answering through fallback"), not a ❌ failure.
- It counts quota errors in the last 35 minutes of the container's log.
- When the container has a `META_PAGE_TOKEN` (Facebook comment leads), it asks
  Meta's `debug_token` whether that token is still valid. A rejected token is
  a ❌, a token expiring within 14 days is a ⚠️, both with a daily reminder.
  Containers without a Page token are skipped.

It posts to Slack `#chatwoot-ai-service` through the backup alert's webhook
(`SLACK_BACKUP_WEBHOOK_URL` in `/etc/aisvc-backup-alert.env`) in these
cases only:

- a target starts failing: out of credit, key rejected, or rate limit,
  server errors or no answer twice in a row;
- the failure changes kind;
- every 6 hours while it stays down;
- once when it recovers.

State is kept in `/var/lib/aisvc-openai-check/`. Keys go to curl through a
root-only config file and are never printed. Optional settings go in
`/etc/aisvc-openai-check.env` (`OPENAI_CHECK_CONTAINERS`, `REMIND_HOURS`).
Install or update:

```bash
install -d -m 700 /opt/aisvc-monitor
install -m 700 deploy/monitor/openai-check.sh /opt/aisvc-monitor/
install -m 644 deploy/monitor/aisvc-openai-check.service deploy/monitor/aisvc-openai-check.timer /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now aisvc-openai-check.timer
systemctl start aisvc-openai-check && journalctl -u aisvc-openai-check -n 20
```

Tests: `bash deploy/monitor/openai-check_test.sh` (CI runs them).

## Access

- SSH: `ssh llmopshostinger` (key-based alias on the owner's machine; plain
  root login is refused).
- `/admin` over SSH: `ssh -N -L 8081:127.0.0.1:18080 llmopshostinger`, then
  `http://localhost:8081/admin`.

## Gotchas

- Rails runs with `FORCE_SSL`. Plain `http://rails:3000` calls get redirected,
  so ai-service uses the public HTTPS URL, and the healthcheck sends
  `X-Forwarded-Proto: https`. The image has `busybox wget` but no curl.
- `${VAR:-}` passes an empty string, which overrides Chatwoot's
  `ENV.fetch(name, default)`. Required values use `${VAR:?}` instead.
- Compose does not recreate a container when only `depends_on` changes.
- Never set `SAFE_FETCH_ALLOW_PRIVATE_NETWORK`.
