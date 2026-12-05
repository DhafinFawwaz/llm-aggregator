# llm-aggregator

A personal fork of free-llm-proxy-router: one OpenAI-compatible endpoint over the free tiers of many LLM providers, for a single user who holds several keys per provider, with runtime key management, per-key usage and a web UI added.

## Language

### Proxy (upstream's vocabulary; keep it)

**Provider**:
An upstream LLM service with an OpenAI-compatible endpoint, such as Groq or Gemini, configured as one entry in the proxy config.
_Avoid_: vendor, backend, platform

**Key**:
One API credential for one Provider, owned by one account on that provider. A Provider can have several Keys. Its id is a hash of the secret, so it stays the same when Keys are reordered.
_Avoid_: token (except the proxy's own auth token), credential, account

**Key slot**:
A Key's position in a Provider's key list (`ENV`, `ENV_2`, …). Upstream tries slots in order and keys its cooldowns by slot.

**Strategy**:
A ranking of free models that a client selects through `model` (`auto`, `coding`, `speed`, `long_context`, …).
_Avoid_: priority list, ranking

**Fallback chain**:
The ordered attempts one request makes across models and Key slots until one answers.

**Cooldown**:
A time during which a Provider, a model, a model on one Key slot, or a Key slot is skipped because the Provider rate-limited it, rejected it or failed.
_Avoid_: bench, ban

**Catalog**:
The list of free models per Provider, rescanned weekly upstream and shipped in `configs/catalog.json`.

### Fork additions

**Usage**:
What this fork counted for a Key per UTC day: requests, successes, tokens, last error.

**Limit**:
A quota on a Key and how much of it remains, with its source: provider headers, provider account API, or documented free-tier numbers.
_Avoid_: quota (in code and API fields)

**Seam**:
An edit to an upstream file, kept small and listed in `FORK.md`.
_Avoid_: patch, hack
