---
status: superseded by ADR 0006 (upstream owns the proxy core)
---

# OpenAI-compatible on both sides, pass-through only

Every free provider we target already exposes an OpenAI Chat Completions endpoint (Gemini via `/v1beta/openai`), and every client we care about speaks it. So the service exposes `/v1/chat/completions` + `/v1/models` and forwards request bodies as `serde_json::Value`: it rewrites only `model` (and adds `stream_options` where allowed), swaps the auth header, and streams the upstream bytes back. It does no format translation.

## Consequences

- Providers without an OpenAI-compatible endpoint, and native-API features (Gemini's own API, Anthropic format), are out of scope. Adding one means writing a translator, which is a new ADR.
- Unknown request fields (tools, response_format, reasoning options) reach the provider untouched. Whether they work is up to the provider.
- Fallback on a stream is possible only before the first byte goes to the client.
