# llm-aggregator: plan

A personal fork of [kaiser-data/free-llm-proxy-router](https://github.com/kaiser-data/free-llm-proxy-router), a single Go binary that turns every free LLM tier into one OpenAI-compatible endpoint with `auto` fallback. The fork adds the three things upstream lacks: an **admin API to manage Keys at runtime**, **per-Key Usage and Limits**, and a **web UI** to test it all. It runs as a long-running service on a VM (Coolify) and **keeps pulling upstream updates**.

Companion files: decisions in [`docs/adr/`](docs/adr/), the list of upstream edits in [`FORK.md`](FORK.md), vocabulary in [`GLOSSARY.md`](GLOSSARY.md), task status in [`loop/tasks.yaml`](loop/tasks.yaml).

## 1. Why a fork (research summary)

- **The API shape:** OpenAI-compatible on both sides is right. Every free provider has an OpenAI-compatible endpoint, and every client speaks it.
- **The closest existing project is free-llm-proxy-router** (MIT, Go 1.23+, ~9.8k lines + ~6.1k lines of tests, 4 contributors, v0.1.13 on 2026-12-04). It already has: 16 providers, a free-model catalog rescanned weekly, `model: auto` + strategies, several keys per provider (`GROQ_API_KEY_2`…), cooldowns per model / per key slot / per key auth, rate-limit header parsing, OpenRouter's daily quota, SSE fallback before the first token, a first-token timeout, a 16 MB memory ceiling, ~12 MB RSS idle, and config hot reload. **It lacks:** a web UI, runtime key management, usage per key, and any usage or limit endpoint (it only has `/v1/chat/completions`, `/v1/models`, `/v1/completions`, `/health`).
- **Rejected alternatives** (details in ADRs 0002–0005, now superseded): our own Rust service, first on a VM and then on Vercel's Rust runtime with Supabase. Both meant rediscovering every free-tier quirk upstream already handles. Serverless doesn't fit upstream's in-memory state either. Other projects we looked at: [rotato](https://github.com/p32929/rotato) (UI, but no cross-provider fallback), [gpt-load](https://github.com/tbphp/gpt-load) (UI, not free-tier aware), [LLM-API-Key-Proxy](https://github.com/Mirrowel/LLM-API-Key-Proxy), [uni-api](https://github.com/yym68686/uni-api), [Portkey gateway](https://github.com/Portkey-AI/gateway).
- The Python `freellm` library (`~/tsunamiadvisor/expired-patent-opportunity-agent/llm`) remains a source of provider notes and signup steps for the UI.

## 2. Goals and non-goals

**Goals**
- Everything upstream does keeps working, and `go test ./...` stays green after every upstream merge.
- `scripts/sync-upstream.sh` pulls upstream in one command; merges stay small because our code lives in our own packages (ADR 0007).
- Keys can be added, labelled, disabled, tested and removed at runtime through `/api/keys` and the UI, with no restart.
- Per-Key Usage: requests, tokens and last error per day, plus provider-reported Limits (remaining, reset) where headers or account APIs give them.
- A single-page UI embedded in the binary: Playground, Keys, Usage, Models.
- Idle RSS stays within ~5 MB of upstream's (~12 MB).

**Non-goals**
- Serverless hosting; multiple users; billing.
- Changing upstream's routing, strategies or failure handling. If we want different behaviour, we propose it upstream.

## 3. Design

### 3.1 Upstream facts we build on (read from the code, 2026-12-05)

| Area | Where | Fact |
|---|---|---|
| Keys | `pkg/config/provider.go` `AllKeys()` | Keys come from `api_key` in config, then `<ENV>`, `<ENV>_2`, `<ENV>_3`… via process env or dotenv files. `AllKeys()` is **called on every attempt**, so changing the dotenv map takes effect on the next request. |
| Dotenv | `pkg/config/dotenv.go` | `loadDotenv` merges `./.env`, `<configDir>/.env`, `<configDir>/.secrets`, `~/.free-llm-proxy-router/.env`, `~/.free-llm-proxy-router/.secrets`; the **first file wins** per variable. `config.Load` reloads it. |
| Reload | `cmd/free-llm-proxy/main.go`, `pkg/proxy/server.go` | `config.Watch` (fsnotify) → `config.Load` → `srv.UpdateConfig(cfg)`. |
| Key choice | `pkg/proxy/fallback.go` `attempt()` | Keys are **slots by index**, tried in order. Cooldowns are keyed by slot (`cooldownKey(provider, model, slot, n)`, `authCooldownKey(provider, slot, n)`), so reordering or removing keys shifts slots. |
| Usage | `pkg/ratelimit` | `RecordRequest(model)` counts **per provider per model per day**, not per key; `Snapshot()` is saved to `usage.json` every 5 min and on shutdown. |
| HTTP | `pkg/proxy/server.go` `Start()` | A `http.ServeMux` built inside `Start` with 4 routes; auth token `proxy.auth_token` / `PROXY_AUTH_TOKEN`, required on non-loopback binds. |

### 3.2 What we add

All new code lives in new packages; each upstream edit is a **Seam** recorded in [`FORK.md`](FORK.md).

```
pkg/agg/            wiring called from main.go (Seam S3): Load, Attach, Reloaded
pkg/agg/keystore/   Keys file: stable ids, labels, enabled flag, order; feeds upstream's key lookup
pkg/agg/usage/      per-Key counters per UTC day (8 days kept) + latest Limits per model, fed by the attempt observer,
                    persisted to <data dir>/key-usage.json by upstream's saveState; streamed tokens come from the
                    stream's last usage chunk, scanned in agg_hooks.go when the stream closes
pkg/agg/admin/      /api/* handlers (keys, usage, providers, models, cooldowns), auth reusing proxy.auth_token
pkg/agg/web/        index.html (go:embed), served at /
scripts/sync-upstream.sh
```

**Seams (upstream edits), planned:**

| # | File | Edit | Upstream PR? |
|---|---|---|---|
| S1 | `pkg/proxy/fallback.go` | An optional `Observer` on `FallbackChain`, called once per upstream attempt with provider, model, key slot, key fingerprint, status, latency, usage tokens and response headers. Nil-safe, no behaviour change. | Yes, generally useful for metrics |
| S2 | `pkg/proxy/server.go` | `Server.Mount(pattern string, h http.Handler)` (or an `ExtraRoutes` option) applied when `Start` builds its mux. | Yes |
| S3 | `cmd/free-llm-proxy/main.go` | 7 lines: `agg.Load(cfg)` after config load, `Attach(srv)` after `NewServer`, `Reloaded(newCfg)` in the config watcher. | No (ours only) |
| ~~S4~~ | `pkg/config/dotenv.go` | Not needed: the keystore feeds keys through process env names no dotenv file uses (below). | – |

**Keys at runtime.** The keystore is one file, `<data dir>/keys.json` (mode 0600, atomic writes), holding each Key's id, provider, label, secret, enabled flag and added_at, in the user's order, plus the ids of deleted keys. The data dir is `$AGG_DATA_DIR`, default `~/.free-llm-proxy-router/agg` beside upstream's `usage.json`, so one volume keeps all state. A key's **id is a hash of its secret** (first 8 hex digits of sha256, the same `KeyFingerprint` the attempt observer reports), so it stays stable when slots shift. `Apply` points every Provider that has `api_key_env` (or stored Keys) at `AGG_KEY_<PROVIDER>`, `_2` … `_9` and writes its enabled Keys there with `os.Setenv`. Upstream's `AllKeys` reads process env before dotenv, and no dotenv file defines `AGG_*`, so a deleted key cannot come back from `.env` and no upstream edit is needed (S4 dropped). On startup and on each config reload, `Import` adds env keys the store neither holds nor has deleted, so `.env` and container env still work as a way to add keys. A literal `api_key` in config (local-server placeholders) is left alone. A store change copies the live config, applies, and calls `srv.UpdateConfig`. Upstream reads at most 9 keys per Provider. Slot cooldowns may land on a different key right after a change; that is accepted (they last at most an hour), and the Usage view shows cooldowns by key id resolved from the current order.

**Usage per Key.** The observer (S1) gives the slot; `keystore` maps slot → key id for the current order. `pkg/agg/usage` keeps, per key id and UTC day: requests, successes, tokens (from the response `usage`), last error, plus the latest rate-limit headers. It is persisted like upstream's `usage.json` (periodically and on shutdown). `/api/usage` returns that, upstream's per-model day counts from `Snapshot()`, and the active cooldowns.

### 3.3 HTTP API (added)

All `/api/*` routes need the upstream auth token (`Authorization: Bearer <proxy.auth_token>`). With no token set they answer only direct loopback clients (no `X-Forwarded-For`/`Forwarded`), because the upstream image listens on 0.0.0.0 with `--allow-no-auth` and a reverse proxy would otherwise expose key management. In both modes `/api/*` refuses another site's browser requests (an `Origin` that isn't this host, `Sec-Fetch-Site: cross-site`) and writes without `Content-Type: application/json`, which stops CSRF; with no token it also answers only loopback `Host` names, which stops DNS rebinding (T15, from the T11 security review). The UI keeps the token in `sessionStorage`. `/` serves the UI shell without auth. Secrets leave only masked (`gsk_…x9Qk`), and provider error text is redacted before it is returned.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/providers` | Providers from config: name, key env, documented limits, signup link (from freellm notes), key count, enabled |
| GET | `/api/keys` | Keys with masked secret (`gsk_…x9Qk`), label, enabled, status, cooldowns |
| POST | `/api/keys` | `{provider, secret, label?, validate?}`; one `/models` call first: only a 401/403 rejects the key (422), other failures save it and report the check; `validate:false` skips the call |
| PATCH | `/api/keys/{id}` | `label`, `enabled`, `position` (0-based among the Provider's Keys) |
| DELETE | `/api/keys/{id}` | |
| POST | `/api/keys/{id}/test` | One tiny chat call through that key only (`{model?}`; default: the first config/catalog model the Provider's live `/models` lists); status, latency, model, rate-limit headers |
| GET | `/api/usage` | Per key per day + Limits + upstream per-model counts + cooldowns |
| GET | `/api/models` | Catalog entries per provider (free models, context, tools) |

### 3.4 UI

One `index.html` (vanilla JS, no build step, < 40 KB) embedded with `go:embed`. It asks for the token once and keeps it in `localStorage`. Tabs:
1. **Playground**: model picker from `/v1/models` (`auto`, strategies, models), stream toggle; shows `X-Used-Model`, latency and usage.
2. **Keys**: add, label, reorder, enable/disable, test, delete; signup links.
3. **Usage**: per key today and the last 7 days, provider-reported remaining/reset, cooldowns.
4. **Models**: catalog browser with filters (provider, tools, context).

### 3.5 Staying in sync with upstream

- Remotes: `upstream` = kaiser-data/free-llm-proxy-router, `origin` = the user's GitHub fork (created at first push).
- `scripts/sync-upstream.sh`: fetch `upstream`, list incoming commits, `git merge --no-ff upstream/main`, then `go build ./... && go vet ./... && go test ./...`. It stops on a conflict or a red test and prints which Seam is involved (from `FORK.md`).
- `main` is published, so we **merge upstream, never rebase**.
- Upstream's scheduled catalog refresh (`refresh-catalog.yml`) does not run on forks; we get the refreshed `configs/catalog.json` / `FREE_MODELS.md` through the merge.
- S1 and S2 are offered upstream as PRs (only with the user's go-ahead). Each one accepted shrinks our diff.

### 3.6 Hosting

Upstream's `Dockerfile` does not compile: goreleaser builds the binaries and the Dockerfile only copies them into distroless. So the fork adds its own multi-stage `Dockerfile.agg` (golang build stage, same distroless runtime). Deploy on the user's Coolify/VM from `docker-compose.yaml` (compose build pack): a named volume on `/home/nonroot/.free-llm-proxy-router` (upstream state + the keystore; the image creates it owned by nonroot), `PROXY_AUTH_TOKEN` from Coolify's generated `SERVICE_PASSWORD_64_PROXYTOKEN` (the image drops `--allow-no-auth`, so it refuses to start without one), domain `https://api.llm.dhafinfawwaz.com:8080`, Coolify providing HTTPS. Measured locally: 36.8 MB image, ~10 MB RSS idle. `AGG_CATALOG_URL` turns on upstream's git-sync replica (T18), so the deploy pulls upstream's weekly catalog every 24h. `AGG_ADMIN_TOKEN` (generated by Coolify) is the only token `/api/*` and the UI accept; apps get only the proxy token, and the UI fetches it from `/api/session` (T17).

## 4. Build phases

Tasks with status and `verify` commands are in [`loop/tasks.yaml`](loop/tasks.yaml); each run leaves a log in `loop/runs/` and a row in [`loop/journal.md`](loop/journal.md) (see [`loop/README.md`](loop/README.md)).

1. **Fork set-up and baseline:** working copy with the `upstream` remote, sync script, baseline tests green, run locally with one key.
2. **Seams:** S1 observer and S2 mount, each with tests proving upstream behaviour is unchanged.
3. **Keys:** keystore + `/api/keys` + reload; runtime add/remove proven by an integration test against a mock provider.
4. **Usage:** per-Key counters, Limits from headers, `/api/usage`, persistence.
5. **UI.**
6. **Ship:** GitHub fork + signed push, Coolify deploy, upstream PRs for S1/S2 if the user agrees.

## 5. Testing

- After every change: `gofmt -l .` prints nothing, then `go vet ./...` and `go test -race ./...`. **Upstream's tests are the regression suite for our Seams.**
- New packages get unit tests; admin endpoints get `httptest` integration tests with a mock provider (upstream's own tests show the pattern in `pkg/proxy/*_test.go`).
- Live checks (`human_check` tasks) use the user's real keys and are never run in CI.

## 6. Decisions

1. **Fork, not rewrite; Go, not Rust; VM, not serverless** (ADR 0006).
2. **Upstream-friendly fork:** new packages plus listed Seams; merge, never rebase (ADR 0007).
3. **GitHub:** GitHub only allows a fork of a public repo to be public. A public fork is fine because keys never enter the repo, and it makes "Sync fork" and upstream PRs easy. Created with `gh repo fork` at the first push, as `DhafinFawwaz/llm-aggregator`.
4. **Signed, single-author commits** as `dhafin.fawwaz@gmail.com` (CLAUDE.md → Git and GitHub). The local repo is already configured.

## Sources

- free-llm-proxy-router: [repo](https://github.com/kaiser-data/free-llm-proxy-router), code read at `728e524` (v0.1.13)
- Provider facts: [Groq rate limits](https://console.groq.com/docs/rate-limits), [OpenRouter limits](https://openrouter.ai/docs/api/reference/limits), [Gemini rate limits](https://ai.google.dev/gemini-api/docs/rate-limits.md.txt)
- Hosting research behind the superseded ADRs: [Vercel Rust runtime](https://vercel.com/docs/functions/runtimes/rust), [Vercel Hobby](https://vercel.com/docs/plans/hobby), [Supabase pausing](https://supabase.com/docs/guides/platform/free-project-pausing), [Cloudflare Workers limits](https://developers.cloudflare.com/workers/platform/limits/), [Gemini location errors from Workers](https://discuss.ai.google.dev/t/gemini-api-location-error-from-cloudflare-workers-in-india/191044)
