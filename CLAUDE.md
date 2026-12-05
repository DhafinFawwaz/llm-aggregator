# llm-aggregator

A personal fork of [kaiser-data/free-llm-proxy-router](https://github.com/kaiser-data/free-llm-proxy-router) (Go): one OpenAI-compatible endpoint over free LLM tiers. The fork adds runtime Key management, per-Key Usage and Limits, and an embedded web UI, and keeps pulling upstream updates. Status: `loop/status.sh` shows it (T01–T07 done at the 2026-12-05 retro). Live check against real Providers: `scripts/smoke.sh` (uses `./.env`, a throwaway keystore, never prints keys); `--test-keys` also tests each active Key (one request each).

## Map

- `plan.md`: design and research. Its section numbers are what `plan_ref` in tasks points at.
- `loop/`: the task loop. `loop/tasks.yaml` is the queue with status, `loop/journal.md` one row per run, `loop/runs/` one log per run, `loop/status.sh` the overview; `loop/README.md` explains it. Work it with the `work-task` skill (`/work-task`, `/loop /work-task`, or `loop/run.sh` headless).
- `FORK.md`: every edit to an upstream file (a Seam). Read it before touching any upstream file; update it in the same change.
- `docs/adr/`: decisions; 0006 (fork) and 0007 (mergeable fork) are the live ones. Write one when a decision is hard to reverse, surprising, and a real trade-off.
- `docs/using-the-api.md`: how another project calls the deploy (base URL, tokens, models, errors). `scripts/upload-keys.py` adds `.env` keys to a running proxy; the user runs it (Claude never sends real keys anywhere).
- `GLOSSARY.md`: vocabulary (upstream's terms + fork additions). Use its terms in code, API fields and docs.
- Upstream's own docs: `README.md`, `docs/`, `configs/config.example.yaml`. Upstream's tests in `pkg/*/..._test.go` show how to test against mock providers.
- Provider signup notes for the UI: `~/tsunamiadvisor/expired-patent-opportunity-agent/llm/src/freellm/providers.yaml` (the Python `freellm` library).

## Fork rules (ADR 0007)

- Fork code lives in `pkg/agg/` (plus `scripts/`, docs, harness). Upstream files change only as small, behaviour-neutral Seams listed in `FORK.md`; never reformat or refactor upstream code.
- Gate for every change: `gofmt -l .` prints nothing, `go vet ./...`, `go test -race ./...`. Upstream's tests passing proves a Seam changed no upstream behaviour.
- Pull upstream with `scripts/sync-upstream.sh` (`--dry-run` to preview). Merge, never rebase: `main` is published. On a conflict, the script prints the affected `FORK.md` rows.
- Behaviour we'd like changed in routing or failure handling goes upstream as a PR (with the user's go-ahead), not into a bigger local Seam.

## Self-improving harness

Every stretch of work leaves this harness better:

- **Lesson** (a user correction, a surprise from a Provider, upstream code or a tool, a command that failed and the fix, a gotcha): record it in the same turn, routed as the `retro` skill says. Most lessons are one line under **Learnings** below.
- **Retro**: run the `retro` skill after each task and each plan phase. The Stop hook (`.claude/hooks/learnings-nudge.sh`) asks for one when non-harness files changed since the last retro.
- The harness may change itself: retro step 4 edits the skills, the hook or this file when they were noisy or missed something.
- Keep this file ≤ 150 lines. Retro moves clusters out to ADRs, skills or docs and leaves a pointer behind.
- Use the `grilling` skill to stress-test a plan or design before building it. The user welcomes it.
- For open questions, give a recommendation with the reason. The user follows the recommendations, so decide, record the decision (ADR or plan.md), and move on. Direction changes that are big and costly to reverse (language, hosting, fork vs rewrite) go to the user as one question with the recommended option first.

## Git and GitHub

- Remotes: `upstream` = kaiser-data/free-llm-proxy-router (set). `origin` = the user's GitHub fork, created at the first push (T11) with `gh repo fork kaiser-data/free-llm-proxy-router --fork-name llm-aggregator --clone=false`, then `git remote add origin https://github.com/DhafinFawwaz/llm-aggregator.git`. GitHub only allows a fork of a public repo to be public; that's fine because keys never enter the repo.
- Use `gh` (account `DhafinFawwaz`). The user said "glab", but glab is the GitLab CLI (logged in to a different, work account) and can't push to GitHub.
- Single author, verified: the repo-local identity is already set (`user.email dhafin.fawwaz@gmail.com`, SSH signing with `~/.ssh/github_signing.pub`, `commit.gpgsign true`). Check with `git config user.email` before committing; the global identity is the work address.
- Commit messages carry no `Co-Authored-By` trailer and no "Generated with" line. `.claude/settings.json` sets `attribution` to empty for this reason.
- Push with `scripts/push.sh` (`--dry-run` to check only): it checks identity, signatures and secrets, scans for personal terms listed in `.git/push-denylist` (local, never committed), pushes, and confirms GitHub shows HEAD verified.
- Commit or push only when the user asks, or when `loop/tasks.yaml` `settings.commit_each_task` / `push_each_task` is `true`. Opening PRs upstream always needs the user's go-ahead.

## Learnings

### Environment
- 2026-12-05 git: global `user.email` is a work address. The repo-local identity overrides it; if the repo is ever re-cloned, set the identity again before committing, or commits go to the wrong account and show as unverified.
- 2026-12-05 gh: `~/.ssh/github_signing.pub` is registered on GitHub as SSH signing key "macbook signing"; `dhafin.fawwaz@gmail.com` is the primary verified email, so SSH-signed commits with it show as Verified.
- 2026-12-05 go: Go 1.27.2 is installed via Homebrew; upstream needs 1.23+. At `728e524`, `go build`, `go vet` and `go test ./...` are green.
- 2026-12-05 go: `ServeMux.Handler(r)` finds the route but leaves `r.PathValue` empty; serve through `mux.ServeHTTP` (as `aggHandler` does). Test every mounted wildcard route through the real `Server.Start`, since a bare mux in unit tests hides this.
- 2026-12-05 hooks: a project hook written to `.claude/settings.json` mid-session fires in that same session, so no `/hooks` reload or restart is needed. A manual edit to Learnings doesn't count as a retro; only a `retro` skill run resets the nudge.
- 2026-12-05 harness: changes to `permissions.allow` in project settings are refused by the auto-mode classifier. Ask the user to add allow rules (headless `loop/run.sh` needs `go build/vet/test`, `gofmt`, `bash scripts/*.sh` and `bash loop/*.sh`) rather than writing them.
- 2026-12-05 workflow: the user works the queue hands-off ("keep going until all done, I'm leaving for hours"). Run task after task without check-ins, stopping only at real gates: anything outward-facing not already asked for.
- 2026-12-05 upstream: the user declined opening upstream PRs (T13 closed; drafts in `docs/upstream-prs.md`). Keep the Seams local; offer PRs again only if sync conflicts in them become a regular cost.
- 2026-12-05 ui: the user doesn't care about light mode and calls the Playground optional; the API for their other projects is what matters. Leave light-mode and Playground checks out of `human_check` notes.
- 2026-12-05 loop: rules for editing `loop/` (YAML quoting, run times, testing `run.sh`) are in `loop/README.md` → **Rules**; the nudge hook's own rules are in its header comment.
- 2026-12-05 python: `python3 -I` hides user site-packages (PyYAML lives there). Keep `-I` for untrusted inputs; run the repo's own scripts on trusted files without it.
- 2026-12-05 shell: the Bash tool runs zsh, where `${PIPESTATUS[0]}` is empty. Get a script's exit code from a separate, unpiped run (or zsh's `$pipestatus`).
- 2026-12-05 harness: work-task now asks for a browser pass on UI tasks (T10's stale reset wording, raw fetch error and hash navigation were only visible on screen).
- 2026-12-05 ports: other local services listen on 1808x (18083 answers "Auth Cookie is invalid"). `scripts/smoke.sh` now exits when the proxy fails to bind; pick another port if it does.
- 2026-12-05 deploy: the user creates Coolify apps by hand (creating through the Coolify MCP failed for their setup), but the MCP reads and updates the app fine (app `l4kkwgc0oso444ggs04ocgos`, compose build pack, `/docker-compose.yaml` on `main`, domain `api.llm.dhafinfawwaz.com`). Never put a token or key into Coolify yourself: the proxy token comes from Coolify's generated `SERVICE_PASSWORD_64_PROXYTOKEN`, and the user adds provider keys in the UI.
- 2026-12-05 push gate: a user-level plugin hook blocks `git push` until its `secure-review` skill stamps the **working tree** (not HEAD). Commit everything, start the review, and edit nothing until it finishes, or the stamp matches neither and the push stays blocked.
- 2026-12-05 coolify: on a compose app the per-service domain lives in the UI field "Domains for <service>" (`https://host:8080`); the API's `domains` only sets the app `fqdn`, which compose ignores, and the MCP drops `docker_compose_domains`. Coolify passes every env var as a Docker build arg by default, so untick "Available at Buildtime" for secrets. The Let's Encrypt cert arrives ~30 s after the first deploy (Traefik's default cert until then, curl exit 60).
- 2026-12-05 browser: Claude in Chrome's `find` also returns hidden elements; check `el.hidden` with `javascript_tool` before treating a banner as shown.
- 2026-12-05 local runs: start a test binary from the scratchpad with `configs/` copied beside it (`env -i HOME=…`). From the repo folder it loads the real `./.env` keys.
- 2026-12-05 push: the user pushes this repo themselves and asked that the plugin's secure-review never run here. When a push is due: commit, run `scripts/push.sh --dry-run`, then hand the user `! bash scripts/push.sh`.
- 2026-12-05 github: `gh search repos "<words>"` returned nothing for multi-word queries. Find prior art with web search, then read the candidates with `gh api repos/<o>/<r>` (stars, last push) and `gh api repos/<o>/<r>/readme -H "Accept: application/vnd.github.raw"`.

### Upstream code (read at 728e524)
- 2026-12-05 keys: our keystore sidesteps dotenv precedence by writing `AGG_KEY_*` process env vars (plan.md 3.2 "Keys at runtime"); with no `keys.json` the first start imports the `api_key_env` keys. Upstream reads at most 9 keys per Provider (`ENV`, `_2`…`_9`). Local providers carry placeholder literals (`api_key: "lm-studio"`); never treat a literal `api_key` as a managed key.
- 2026-12-05 keys: `ProviderConfig.AllKeys()` (`pkg/config/provider.go`) is called on every attempt and reads `<ENV>`, `<ENV>_2`… from process env, then the dotenv map. `config.Load` reloads the dotenv files, and the **first file wins** per variable (`./.env`, `<configDir>/.env`, `<configDir>/.secrets`, `~/.free-llm-proxy-router/.env|.secrets`). So a key written to a dotenv file takes effect after `config.Load` + `srv.UpdateConfig`, unless an earlier file sets the same variable.
- 2026-12-05 slots: `FallbackChain.attempt` (`pkg/proxy/fallback.go`) tries keys by slot index in order, and cooldowns are keyed by slot. Reordering or removing keys shifts which key a cooldown applies to.
- 2026-12-05 usage: upstream counts requests per provider per model per day (`ratelimit.RecordRequest`), not per key; the snapshot goes to `usage.json` every 5 min and on shutdown.
- 2026-12-05 state: upstream hardcodes `~/.free-llm-proxy-router/usage.json` and `reliability.json`; the fork's data dir defaults beside them (`agg/`, `$AGG_DATA_DIR` overrides), so one volume keeps all state. Without `config.yaml` the binary falls back to the bundled `configs/config.example.yaml`.
- 2026-12-05 docker: upstream's `Dockerfile` only copies goreleaser-built binaries (no build stage) and runs `--host 0.0.0.0 --allow-no-auth`, so the fork needs its own multi-stage Dockerfile, and the deploy needs `PROXY_AUTH_TOKEN` (without it the admin API answers only direct loopback clients).
- 2026-12-05 catalog: the bundled `configs/catalog.json` goes stale (Groq's `moonshotai/kimi-k2-instruct-0905` 404s), so pick models from a Provider's live `/models` and treat a 404 on a catalog model as "model gone", never as "bad key". With the stale catalog, `auto` wasted 6 Groq calls on 404 models per fresh start (2026-12-05), so the deploy should run `free-llm-scan update` on a schedule (T12).
- 2026-12-05 routing: a `model` that isn't a strategy goes to `serveDirectModel`, which tries every free catalog entry whose id equals it (a bare id like `openai/gpt-oss-20b` hits several Providers, in catalog order) or whose `provider/model` equals it (pins one Provider). When all of those fail it silently reruns the whole strategy chain, and `X-Used-Model` holds the body's `model` (never the Provider). Pin with `provider/model`, and detect a fallback by comparing the answering model (`TestModelPinning`).
- 2026-12-05 churn: upstream changed `pkg/proxy/server.go` in its last 3 commits (DNS pre-resolution, #74). Keep Seam S2 there as small as possible; expect conflicts in it on syncs.

### Providers
- 2026-12-05 groq: `x-ratelimit-limit|remaining|reset-requests` count requests per **day**, `…-tokens` count tokens per **minute**. Reset values are durations (`2m59.56s`, `14h12m`, `7.66s`), not timestamps. A 429 carries `retry-after` in seconds. Seen live on `openai/gpt-oss-20b`: 1000 requests/day, 8000 tokens/min.
- 2026-12-05 gemini: answers `model: auto` first with the user's keys (`gemini-3.1-flash-lite-preview`); its streamed replies carry `usage` in the last chunk, so T08 can count stream tokens by reading the stream. Reportedly no rate-limit headers; a 429 `RESOURCE_EXHAUSTED` has a `retryDelay` that isn't reliable. Errors on the OpenAI endpoint come back as a root-level JSON array. Free-tier prompts may be used for training. Some server IPs (including Cloudflare Workers egress) get "User location is not supported"; check from the deploy host early.
- 2026-12-05 openrouter: free models are those with pricing prompt = completion = "0"; `/models` works without a key. `GET /api/v1/key` costs no quota and reports `data.free_model_daily_requests {used, limit, remaining}` plus credit fields (verified 2026-12-05; no reset time given). The Usage tab shows it (T20). 50 free requests/day, 1000 after a one-time $10 top-up. `/models` also lists paid models, so never pick a test model from it alone. No rate-limit headers on a 200 (Gemini neither).
- 2026-12-05 huggingface: free use is monthly credits; when they run out, chat returns 402 "Purchase pre-paid credits". The user's key hit this on 2026-12-05. Treat 402 as quota exhausted, not as a bad key.
