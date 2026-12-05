# Using the llm-aggregator API from another project

The deploy at `https://api.llm.dhafinfawwaz.com` is an OpenAI-compatible endpoint over the free tiers of every Provider with a Key. Any OpenAI SDK works by changing the base URL and the key.

| Setting | Value |
|---|---|
| Base URL | `https://api.llm.dhafinfawwaz.com/v1` |
| API key | the proxy token: Coolify → app → Environment Variables → `SERVICE_PASSWORD_64_PROXYTOKEN` |
| Model | `auto` (recommended), a strategy, or `provider/model` |

The proxy token only reaches `/v1`. Key management (`/api/*` and the web UI) takes the separate admin token (`SERVICE_PASSWORD_64_ADMINTOKEN`), so keep that one out of apps.

## Examples

```bash
curl https://api.llm.dhafinfawwaz.com/v1/chat/completions \
  -H "Authorization: Bearer $LLM_PROXY_TOKEN" -H "Content-Type: application/json" \
  -d '{"model":"auto","messages":[{"role":"user","content":"Hello"}]}'
```

```python
from openai import OpenAI
client = OpenAI(base_url="https://api.llm.dhafinfawwaz.com/v1", api_key=os.environ["LLM_PROXY_TOKEN"])
r = client.chat.completions.create(model="auto", messages=[{"role": "user", "content": "Hello"}])
print(r.choices[0].message.content, r.model)  # r.model: the model that answered
```

```ts
import OpenAI from "openai";
const client = new OpenAI({ baseURL: "https://api.llm.dhafinfawwaz.com/v1", apiKey: process.env.LLM_PROXY_TOKEN });
const r = await client.chat.completions.create({ model: "auto", messages: [{ role: "user", content: "Hello" }] });
```

Streaming (`stream: true`) works; add `stream_options: {include_usage: true}` for token counts in the last chunk.

## Choosing a model

- `auto`: the proxy ranks free models and falls back across Providers and Keys on 429s, outages and bad keys. Start here.
- A strategy, when the task has a shape: `coding`, `tool-calling` (requests with `tools`), `long_context` or `context-fit` (long prompts), `speed`, `reliable`, `performance`, `economical`, `balanced`, `small`, `tiny`, `volume`, `parallel`, `similar`, `adaptive` (what `auto` uses).
- `provider/model` (for example `groq/openai/gpt-oss-20b`): tried first at that Provider. If it fails, the proxy silently answers with `auto`, so check `response.model` if the exact model matters, or send `X-Model-Fallback: none` to get a `503` with `Retry-After` instead of another model's answer (every Provider serving that model is still tried, and a slow stream is waited for past `first_token_timeout`, up to the Provider's `timeout`). A bare model id tries every Provider that serves it.
- `GET /v1/models` lists every id the proxy accepts. The Playground in the web UI shows which models your Keys can reach.

## Keeping prompts away from a Provider

Send `X-Exclude-Providers` with Provider IDs, comma separated (case ignored), and that request never reaches them, on `auto`, a strategy or a `provider/model` id:

```bash
curl https://api.llm.dhafinfawwaz.com/v1/chat/completions -H "Authorization: Bearer $LLM_PROXY_TOKEN" \
  -H "X-Exclude-Providers: gemini" -H "Content-Type: application/json" \
  -d '{"model":"auto","messages":[{"role":"user","content":"Hello"}]}'
```

Use it for private data: Gemini's free tier may use prompts for training. For stricter privacy name the only Providers you trust instead, so a Provider added to the proxy later never sees your prompts: `X-Only-Providers: groq,cerebras`. Both headers may be sent; a Provider must be allowed and not excluded. A skipped Provider costs no attempt. If only excluded Providers could answer, you get `503`. One limit: a cached answer (non-streaming, no tools, temperature 0 or unset) may have come from any Provider; send `temperature` above 0 or tools to avoid the cache. OpenRouter's free models include Google-hosted ones; exclude `openrouter` too if that matters.

## Providers that need deployment settings

Two environment variables on the proxy's deployment (Coolify) reach Providers upstream's catalog does not cover. `AGG_BASE_URL_<PROVIDER>` (the ID upper-cased, `-` as `_`) sets that Provider's base URL and enables it, for URLs that hold an account ID; `AGG_EXTRA_MODELS` lists `provider/model` ids to add to the catalog. Cloudflare Workers AI:

```
AGG_BASE_URL_CLOUDFLARE_WORKERS_AI=https://api.cloudflare.com/client/v4/accounts/<account id>/ai/v1
AGG_EXTRA_MODELS=cloudflare-workers-ai/@cf/openai/gpt-oss-120b,cloudflare-workers-ai/@cf/openai/gpt-oss-20b
```

then add a Workers AI token as the `cloudflare-workers-ai` Key in the web UI, and ask for `cloudflare-workers-ai/@cf/openai/gpt-oss-120b`.

## Errors to handle

- `503` with `X-Proxy-Exhausted: true` and `Retry-After`: every free option is cooling down or out of quota. OpenAI SDKs retry this on their own; give them `max_retries` of 2 or more.
- `400 invalid_request_error`: no model can take the request (too long, needs tools no free model has).
- `503 model_unavailable` with `Retry-After`: the request sent `X-Model-Fallback: none` and its model is cooling down or failing.
- `404 model_not_found`: the `provider/model` id is not in the free catalog.
- `401`: wrong or missing proxy token.

## Good to know

- Free tiers are small (Groq ~1,000 requests/day per model, OpenRouter 50/day, Gemini per-minute limits). Several Keys per Provider raise the ceiling; add them in the web UI.
- Gemini's free tier may use prompts for training. Send nothing private you would not want there, or disable Gemini's Keys.
- The Usage tab shows per-Key requests, tokens and the Limits each Provider reported.
