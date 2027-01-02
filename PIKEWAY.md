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
- Reviewed upstream commits are recorded only in `docs/pikeway/upstream-ledger.tsv` (Sub2API),
  `docs/pikeway/cliproxyapi-ledger.tsv` (CLIProxyAPI) and `docs/pikeway/tokenrouter-ledger.tsv` (TokenRouter);
  features worth taking from Magpie only in `docs/pikeway/magpie-ledger.tsv`. Update the row in the same pull
  request as the code; never start another table. Format: `docs/pikeway/index.md`.
- Paused providers keep refreshing their OAuth tokens. Never import an account that still runs in another system
  unless its status here is inactive: both would rotate the same token.
- Copy code only from projects whose licence allows it, and keep their notices.
- Put our backend features in `backend/internal/pikeway/` (HTTP handlers in its `httpapi/`). Code that must live
  inside an upstream package, and all frontend code, goes in new `pikeway_*` / `pikeway*` / `Pikeway*` files.
  Hooks in upstream files stay one line, marked `Pikeway`.
- New packages and imports are registered in `tools/architecture/business.go`, new routes in
  `backend/internal/app/testdata/routes.json`. After changing wire sets, run
  `cd backend && go run github.com/google/wire/cmd/wire ./internal/app`.
- Our administrator operations set `Access: adminapi.SuperOnly`: staff roles get none of them. Offering one to staff
  means choosing another access mode and hiding the page control behind `useAdminPermission()`.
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
| Conversation log for administrators: inbound requests/replies and headers, plus bounded allowlisted outbound HTTP dispatch metadata with header provenance, build/config digests and response status. Off by default; retention (14 days) and size limit (20 GB) are set on the page. Outbound metadata excludes credentials, URLs, bodies and raw session IDs; migration 9055 | `internal/pikeway/conversation_*.go`, `internal/pikeway/postgres/`, `migrations/9000_*`; reads the request in `internal/gateway/httpapi/pikeway_capture.go` | `views/admin/PikewayConversationsView.vue` |
| Spending limits per user and provider platform: per calendar day, week (from Monday) and month in the server's time zone; 0 blocks the platform. Balance and subscription spending count, for teams at the payer. Checked when a provider is selected, so the group's other platforms still serve; if none is left the client gets 429. Usage is read from `usage_logs` with a cache of about 5 s, so a limit can be slightly exceeded. Token counting is exempt | `internal/pikeway/platform_quota.go`, `internal/pikeway/postgres/platform_quota_store.go`, `internal/gateway/requeststate/pikeway_quota.go`, `migrations/9002_*` | `components/pikeway/PlatformQuotaFields.vue` in the user edit form |
| Automatic use of a ChatGPT account's limit resets, per provider and off by default; a second switch also uses a reset about to expire. Checked every minute; the limit is read again before a reset is used, the one that expires first is taken, and an unconfirmed attempt is repeated with the same request, never with a second reset. The keys in the provider's `extra` are Sub2API's (`auto_reset_credit_*`) | `internal/pikeway/codex_auto_reset.go`, `internal/provider/pikeway_codex_reset.go` | `components/pikeway/CodexAutoResetFields.vue` in the provider edit form |
| Loop checks, one switch and on by default: a streamed reply that keeps repeating itself ends with the error `reply_loop`; a tool call that returned the same result 8 times in a row gets the model a reminder, and one more round is answered by the gateway without an upstream request or a charge. Most upstreams report usage last, so a stopped reply is still read and billed to its end | `internal/gateway/pikewayloop/` (rules from Magpie, MIT), `internal/gateway/httpapi/pikeway_loop_guard.go`, `internal/pikeway/loop_guard.go` | `views/admin/settings/PikewayLoopGuardSettings.vue` |
| Tool calls that a model wrote into its text become real calls, if the request offered the tool, the arguments are complete and the reply ended normally | `internal/protocol/pikewaycalls/` (rules from Magpie, MIT), `internal/protocol/convert/pikeway_text_calls.go`, `internal/gateway/httpapi/pikeway_text_calls.go` | |
| The model ChatGPT really ran, from its `openai-model` header, in the usage log | `internal/protocol/pikeway_served_model.go`, `internal/gateway/provider/capture/pikeway_served_model.go` | usage table (existing column) |
| Subscription codes with their own number of days; a negative number shortens the running subscription of that plan, for refunds. Without one to shorten the code stays unused | `internal/billing/pikeway_redeem_shorten.go`, `migrations/9001_*` | days field in the admin redeem page |

## Upstream review records

One row per commit in [`docs/pikeway/upstream-ledger.tsv`](docs/pikeway/upstream-ledger.tsv) (Sub2API),
[`docs/pikeway/cliproxyapi-ledger.tsv`](docs/pikeway/cliproxyapi-ledger.tsv) (CLIProxyAPI) or
[`docs/pikeway/tokenrouter-ledger.tsv`](docs/pikeway/tokenrouter-ledger.tsv) (TokenRouter), and one row
per feature in [`docs/pikeway/magpie-ledger.tsv`](docs/pikeway/magpie-ledger.tsv) (Magpie); the reviewed ranges are
in `docs/pikeway/upstream-sources.tsv`. [`docs/pikeway/index.md`](docs/pikeway/index.md) explains the columns and
statuses. `make check-docs` checks the form. A `ported` row is in the code, not necessarily deployed:
`python3 tools/check_upstream_ledger.py --deployed <sha>` lists what a deployed commit lacks. The tables used until
2026-12-31 are frozen in `docs/pikeway/archive/`.

## Live copy of Sub2API

Until customers move, `deploy/pikeway/sub2api-mirror/` copies the running Sub2API database into ours every 10
seconds, one way and without provider tokens. Rules and the cutover order: `docs/pikeway/sub2api_mirror.md`.

## Deployment

`TOKEN_PIKEWAY_DEPLOY_SSH=<user@host> deploy/pikeway/deploy.sh` from a clean checkout of a commit on `origin/main`:
frontend built locally, server binary in a memory-limited container on the host, thin image tagged with the sha, health check, automatic return to the previous image. The host address
is not written here because the repository is public.

First installation on a host: create `<dir>/.env` (mode 600) with `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`,
`TOTP_ENCRYPTION_KEY` (64 hex digits), `ADMIN_EMAIL` and `ADMIN_PASSWORD`, then deploy. The first start writes
`/app/data/config.yaml`; add to it and restart: `server.client_ip.trusted_proxies` (the proxy network's subnet, else
every request has the tunnel's address), `site.frontend_url`, `database.max_open_conns: 30` and `max_idle_conns: 10`
(PostgreSQL allows 60 connections).
