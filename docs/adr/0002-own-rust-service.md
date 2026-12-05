---
status: superseded by ADR 0006
---

# Our own small Rust service, not an existing gateway or the Python freellm

The goal is a single low-memory binary built around free tiers: many keys per provider, cooldowns, and knowing remaining quota. litellm-rs, onwards, AISIX and Radium are general gateways with far more surface than that and no quota tracking for free tiers. Wrapping the existing Python `freellm` (LiteLLM) in a server would cost 100+ MB RSS. So we write about 1.5k lines of axum + reqwest and port only freellm's data and rules (`providers.yaml`, free filters, error classification).

## Considered options

- litellm-rs API-only build: closest match, but its routing and state model are not built around free-tier keys, and adapting it means working inside a large codebase.
- freellm behind FastAPI: fastest to write, but fails the memory goal and inherits LiteLLM's weight.
- [free-llm-proxy-router](https://github.com/kaiser-data/free-llm-proxy-router) (Go, found 2026-12-05): almost the same design and memory profile, but no web UI, no runtime key-management API and no usage/limit endpoint, which are the user's main asks. We reuse its failure-handling table (plan.md 3.3) and treat it as the reference implementation. Revisit this ADR if it gains those features, or if contributing them upstream becomes cheaper than finishing our own.
