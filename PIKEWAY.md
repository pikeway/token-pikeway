# Token Pikeway

Token Pikeway is Pikeway's modified version of [TokenRouter](https://github.com/TokenFlux/TokenRouter),
which is itself derived from [Sub2API](https://github.com/Wei-Shaw/sub2api). It is operated by Pikeway and is
not affiliated with, authorised or endorsed by TokenFlux. Licence: LGPL-3.0-or-later, see [LICENSE](LICENSE).

## Working rules

- **This repository is public.** Never commit secrets, server addresses, customer data or account names.
- Base: branch `main` started from TokenRouter commit `b6c70182c` with its full history, so new TokenRouter
  commits are merged with git (`git fetch tokenrouter && git merge tokenrouter/main`).
- Sub2API shares no recent history. Its changes are reviewed one by one and reimplemented, never merged.
  Name the original commit in the commit message.
- `docs/pikeway/sub2api-ledger.tsv` records the result of every reviewed Sub2API commit. Reviewed from the common
  base (2026-09-05) up to and including `9440458c1` (2026-12-28); the next review starts after it.
- Paused providers keep refreshing their OAuth tokens. Never import an account that still runs in another system
  unless its status here is inactive: both would rotate the same token.
- Copy code only from projects whose licence allows it, and keep their notices.
- Put our backend features in `backend/internal/pikeway/` (HTTP handlers in its `httpapi/`). Code that must live
  inside an upstream package, and all frontend code, goes in new `pikeway_*` / `pikeway*` / `Pikeway*` files.
  Hooks in upstream files stay one line, marked `Pikeway`.
- New packages and imports are registered in `tools/architecture/business.go`, new routes in
  `backend/internal/app/testdata/routes.json`. After changing wire sets, run
  `cd backend && go run github.com/google/wire/cmd/wire ./internal/app`.
- Migrations of ours use numbers from 9000 so they never collide with upstream's.
- Nothing merged from another project goes live without a person's approval.

## What we added

| Feature | Backend | Frontend |
| --- | --- | --- |
| Pool status page; per group: visible to users, users may switch accounts (exclusive groups only) | `internal/pikeway/pool_*.go` | `views/user/PikewayPoolStatusView.vue`, `components/pikeway/` |
| Claude plan (Pro, Max, ...) of OAuth providers, read once a day | `internal/pikeway/claude_plan.go`, `internal/upstream/anthropic/pikeway_profile.go` | provider list, pool page |
| Groups reserved for the official Antigravity client, per group off / log / block; that client's requests are forwarded without an added prompt or rewritten tool schemas | `internal/pikeway/antigravity_gate.go`, `internal/gateway/clientmeta/pikeway_antigravity.go`, `internal/gateway/httpapi/pikeway_antigravity_gate.go`, `internal/gateway/provider/generatecontent/pikeway_antigravity.go` | `components/pikeway/AntigravityGateSelect.vue` in the groups table |
| Antigravity upstream requests: client version 2.42.0 on the server's own platform; every dispatch, recoveries too, keeps the client's request id and carries a `request.sessionId` hashed from account, API key and conversation (label, `Conversation ID` in the system prompt, session header, first text) | `internal/upstream/antigravity/oauth.go`; `internal/gateway/provider/generatecontent/pikeway_antigravity.go` | |
| Antigravity models: tiers of Gemini 4 Carbon, 4 Hydrogen and Helium; retired names are sent as what Google still serves (3.8 Flash tiers as `-tiered`, 3.1 Flash Lite, the client's fixed web search model, as 3.5) unless the provider maps or refuses them. The list itself comes from each provider: sync its upstream models and save, an unsynced provider shows customers an empty list | `internal/provider/provider/pikeway_antigravity_model.go`, `internal/provider/modelrules/antigravity.go`, `internal/modelcatalog/model_supplements.json` | |
| RPM limit for every provider, not only Claude OAuth; counted when a request is sent, so failures and retries count (not turns over an upstream WebSocket) | `internal/app/pikeway_transport.go`; `isProviderSchedulableForRPM` in `internal/gateway/provider/selection/generic.go` | `components/pikeway/AccountRpmField.vue` in the provider edit form |
| Profit control, per group and off by default: a provider is used only if its cost multiplier is at most the customer's multiplier (own or plan price, peak hours) x (1 - minimum margin - safety buffer). Fixed when the request, the WebSocket turn or the Creative Studio task starts; checked when a provider is selected and again when its slot is free. Sessions stay bound to a skipped provider. Token counting and reading earlier videos are exempt. Without a provider the client gets 503 and the log `group_profit_control_no_provider`. The setting `pikeway_group_profit_control` and its endpoints are for administrators only | `internal/pikeway/profit_control.go`, `internal/gateway/requeststate/pikeway_profit.go` (the rule), `pikeway_profit.go` in `internal/gateway/provider/selection`, `internal/gateway/httpapi`, `internal/gateway/ws`, `internal/app` | `components/pikeway/ProfitControlFields.vue` in the group form |
| Claude usage-limit resets: read the count, use one after confirmation. The server picks the reset; a repeated or unconfirmed request never uses a second one | `internal/pikeway/claude_reset*.go`, `internal/upstream/anthropic/pikeway_oauth.go` | `components/pikeway/ClaudeResetCreditsCell.vue` in the provider list |
| Conversation log for administrators: requests, replies and headers (credentials masked). Off by default; retention (14 days) and size limit (20 GB) are set on the page | `internal/pikeway/conversation_*.go`, `internal/pikeway/postgres/`, `migrations/9000_*`; reads the request in `internal/gateway/httpapi/pikeway_capture.go` | `views/admin/PikewayConversationsView.vue` |
| Spending limits per user and provider platform: per calendar day, week (from Monday) and month in the server's time zone; 0 blocks the platform. Balance and subscription spending count, for teams at the payer. Checked when a provider is selected, so the group's other platforms still serve; if none is left the client gets 429. Usage is read from `usage_logs` with a cache of about 5 s, so a limit can be slightly exceeded. Token counting is exempt | `internal/pikeway/platform_quota.go`, `internal/pikeway/postgres/platform_quota_store.go`, `internal/gateway/requeststate/pikeway_quota.go`, `migrations/9002_*` | `components/pikeway/PlatformQuotaFields.vue` in the user edit form |
| Automatic use of a ChatGPT account's limit resets, per provider and off by default. Checked every minute; the limit is read again before a reset is used, the one that expires first is taken, and an unconfirmed attempt is repeated with the same request, never with a second reset. The keys in the provider's `extra` are Sub2API's (`auto_reset_credit_*`) | `internal/pikeway/codex_auto_reset.go`, `internal/provider/pikeway_codex_reset.go` | `components/pikeway/CodexAutoResetFields.vue` in the provider edit form |
| Subscription codes with their own number of days; a negative number shortens the running subscription of that plan, for refunds. Without one to shorten the code stays unused | `internal/billing/pikeway_redeem_shorten.go`, `migrations/9001_*` | days field in the admin redeem page |

## Sub2API review records

`docs/pikeway/sub2api-ledger.tsv` has one row per non-merge commit in
`ab99d56e9626e6cd731592dae8553c9758a0efa2..9440458c153348ee9e2d71c0092ce9a3903f3fc8` (1612 rows).
The range is based on ancestry; commits merged later may have earlier author dates. Merge commits are excluded.
Each row names the source commit, related pull request, result, local implementation commit and handling note.

`ported` means reimplemented here; `have` means equivalent behavior exists; `partial` / `partly-ported` identify
which part was adopted. `skip`, `not-applicable`, `not-needed` and `refused` retain their reasons.
`ask` and `deferred` are still unresolved, with the required decision or verification recorded in the note.
A recorded decision does not mean the feature was implemented or deployed.

The 2026-12-30 recheck of the 24 entries previously marked `refused` is recorded in
[`docs/pikeway/sub2api-refused-review.tsv`](docs/pikeway/sub2api-refused-review.tsv).
The 2026-12-31 reassessment replaces blanket exclusions with per-commit compatibility,
correctness, provenance and contract findings. Normal client compatibility and local administrator
policy are eligible for implementation; unresolved work is not a user-imposed prohibition.
The continued report and complete remaining-commit list are linked from `docs/pikeway/index.md`.

## Sub2API recheck on 2026-12-30

The new [review report](docs/pikeway/sub2api_recheck_20261230.md) and
[per-commit outcomes](docs/pikeway/sub2api-recheck-20261230.tsv) cover all 1614 non-merge commits through
`bc026cca91877a4a5d252628797b412952cbc54d`. The historical ledger above remains unchanged.
The [merge-resolution review](docs/pikeway/sub2api-merge-review-20261230.tsv) separately records 75 merges
with additional resolution changes. Unverified platform, performance and protocol differences remain explicit;
this is not a claim that every possible feature was migrated. Local implementations are not deployments.

## Deployment

`TOKEN_PIKEWAY_DEPLOY_SSH=<user@host> deploy/pikeway/deploy.sh` from a clean checkout of a commit on `origin/main`:
frontend built locally, server binary in a memory-limited container on the host, thin image tagged with the sha, health check, automatic return to the previous image. The host address
is not written here because the repository is public.

First installation on a host: create `<dir>/.env` (mode 600) with `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`,
`TOTP_ENCRYPTION_KEY` (64 hex digits), `ADMIN_EMAIL` and `ADMIN_PASSWORD`, then deploy. The first start writes
`/app/data/config.yaml`; add to it and restart: `server.client_ip.trusted_proxies` (the proxy network's subnet, else
every request has the tunnel's address), `site.frontend_url`, `database.max_open_conns: 30` and `max_idle_conns: 10`
(PostgreSQL allows 60 connections).
