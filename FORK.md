# Fork ledger

This is a fork of [kaiser-data/free-llm-proxy-router](https://github.com/kaiser-data/free-llm-proxy-router). Fork code lives in new files (`pkg/agg/`, `scripts/sync-upstream.sh`, docs and harness files). This file lists every **Seam**, meaning every edit to an upstream file, so an upstream merge conflict can be traced to its reason in seconds. Rules: ADR 0007.

Sync with upstream: `scripts/sync-upstream.sh`.

## Fork-owned deploy files

`Dockerfile.agg` (multi-stage build; upstream's `Dockerfile` stays for goreleaser), `docker-compose.yaml` (Coolify app, T12) and `.dockerignore`. Upstream has none of these names, so syncs never conflict on them; if upstream adds a compose file, keep ours under its name.

## Fork-owned files inside upstream packages

New files, so merges never conflict on them: `pkg/ratelimit/agg_hooks.go` (+ test: `GlobalTracker.ActiveCooldowns`), `pkg/proxy/agg_exclude.go` (+ test: per-request provider exclusion, Seam S5), `pkg/proxy/agg_strict.go` (+ test: `X-Model-Fallback: none`, Seam S6), `pkg/proxy/agg_extra.go` (+ test: `AGG_EXTRA_MODELS`, Seam S7), `pkg/proxy/agg_hooks.go` (attempt observer incl. stream-usage scanning via the unexported `upstreamStream` fields, `KeyFingerprint`, mount hook, `Server.Config`/`Catalog`/`RateLimiter`/`AuthToken` accessors). They use upstream internals, so an upstream refactor can break their build: that shows up in `go build` right after a sync, `pkg/proxy/agg_hooks_test.go`.

## Seams

| # | Upstream file | What we changed and why | Status | Upstream PR |
|---|---|---|---|---|
| S0 | `.gitignore` | Appended a "llm-aggregator fork additions" block (data dir, Claude Code state). | in place | no |
| S1 | `pkg/proxy/fallback.go` | In `FallbackChain.attempt`, 2 lines around `fc.callOnce(...)`: `started := time.Now()` and `observeAttempt(...)`. The observer lives in the fork file `pkg/proxy/agg_hooks.go` and does nothing when none is installed. | in place (T04) | planned |
| S2 | `pkg/proxy/server.go` | In `Server.Start`, 1 line after `authMiddleware`: `handler = s.aggHandler(handler)`. Fork routes registered with `Server.Mount` (in `agg_hooks.go`) are served in front of upstream's auth, so the UI shell at `/` can load. Fork handlers check `Server.AuthToken()` themselves; all other paths fall through to upstream unchanged. | in place (T05) | planned |
| S3 | `cmd/free-llm-proxy/main.go` | 8 lines in `runProxy`, each marked `llm-aggregator Seam S3`: import `pkg/agg`; `aggApp, err := agg.Load(cfg)` (+ error return) after the CLI overrides; `aggApp.Attach(srv)` after `proxy.NewServer`; `aggApp.Reloaded(newCfg)` first in the `config.Watch` callback; `aggApp.SaveState()` at the end of `saveState` (every 5 min and on shutdown). Later tasks hang usage/admin off `agg.App`, not off new lines here. | in place (T06) | no |
| S4 | `pkg/config/dotenv.go` | Not needed: the keystore writes keys to `AGG_KEY_*` process env vars, which upstream's `lookupEnv` reads before any dotenv file. | dropped (T06) | no |
| S5 | `pkg/proxy/fallback.go` | First 3 lines of `FallbackChain.attempt`: `if providerExcluded(ctx, providerID) { return attemptResult{outcome: outSkipProvider} }`. Per-request provider exclusion (`X-Exclude-Providers`) and allowlist (`X-Only-Providers`), fork file `pkg/proxy/agg_exclude.go`; the fork's `aggHandler` moves the header into the request context). Covers the strategy chain and the direct-model route; a skip makes no call, so it costs no attempt. Without the header it does nothing. | in place | no |
| S6 | `pkg/proxy/server.go` | In `Server.serveDirectModel`, 4 lines before the strategy fallback: `if noModelFallback(r) { s.writeModelUnavailable(w, req.Model); return }`. Per-request opt-out of the silent fallback to the strategy chain when every entry of the named model failed (`X-Model-Fallback: none` answers 503 `model_unavailable` with `Retry-After`), fork file `pkg/proxy/agg_strict.go`. Without the header it does nothing. | in place | no |
| S7 | `pkg/proxy/server.go` | First line of `Server.UpdateCatalog`: `cat = withExtraModels(cat)`. Adds the `AGG_EXTRA_MODELS` provider/model entries (free, when missing) to every catalog swapped in, as a copy; fork file `pkg/proxy/agg_extra.go`. For Providers upstream's scan does not list (Cloudflare Workers AI). Unset, it does nothing. | in place | no |
| S8 | `pkg/proxy/server.go` | In `Server.serveDirectModel`, 1 line after the `FallbackChain` literal: `chain.Cfg = strictConfig(r, cfg)`. With `X-Model-Fallback: none` the direct route waits for a stream's first token without `fallback.first_token_timeout` (no other model to walk on to; the provider timeout and request timeout still bound it), fork file `pkg/proxy/agg_strict.go`. Cloudflare Workers AI queues gpt-oss-120b up to 25 s before the first byte. Without the header it does nothing. | in place | no |

When adding a Seam: add a row here first, keep the edit as small and behaviour-neutral as possible, and cover it with a test that runs next to upstream's tests.
