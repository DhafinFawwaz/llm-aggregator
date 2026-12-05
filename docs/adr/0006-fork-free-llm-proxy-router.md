---
status: accepted
---

# Fork free-llm-proxy-router (Go, on a VM) instead of writing our own

[free-llm-proxy-router](https://github.com/kaiser-data/free-llm-proxy-router) already does what plan.md set out to build, and it is tested against real free tiers: one ~12 MB Go binary with multi-key pooling, cooldowns, `auto` fallback, rate-limit headers and a weekly free-model catalog. What it lacks is a runtime key-management API, per-key usage and a UI. We fork it and add those, rather than rewriting it in Rust. That gives up Rust and serverless hosting, in exchange for a working proxy on day one and upstream's ongoing fixes and catalog updates, which we keep pulling.

## Considered options

- **Our own Rust service on a VM** (ADR 0002): matches the original "Rust" wish, but rediscovers every free-tier quirk upstream already handles.
- **Our own Rust on Vercel (beta Rust runtime) + Supabase**: serverless with a public URL, but the same rewrite cost plus a beta runtime, a 300 s request cap and two free-tier budgets to watch.
- **Fork + make it serverless**: upstream keeps counters, cooldowns, catalog watching and git sync in memory and on local disk. Moving them to a database means rewiring its core, which would make upstream merges painful.

## Consequences

- The language is Go; the repo layout is upstream's.
- Hosting is a long-running container (upstream's Dockerfile) on the user's Coolify/VM.
- Upstream decides routing behaviour (strategies, failure handling). Changes we want there go upstream as PRs.
