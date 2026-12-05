---
status: superseded by ADR 0006 (its conclusion stands: long-running on a VM)
---

# A long-running service, not serverless

Vercel and Cloudflare Workers can be hosted for free, but routing depends on state that every request must see: cooldowns, least-used Key choice and Usage counters. Serverless invocations share nothing, so each request would need a round-trip to an external store, and Cloudflare KV's free tier allows only 1,000 writes/day. Gemini also rejects requests from some Cloudflare Workers egress IPs ("User location is not supported"), including in Southeast Asia. So the service stays one long-running binary with in-memory state and a JSON file, hosted on a free always-on VM or an existing VPS.

## Considered options

- **Cloudflare Workers + D1/Durable Objects** (Rust through workers-rs, or Portkey's gateway): free and global, but the store round-trip on every request and the Gemini location blocks rule it out.
- **Vercel Hobby (Next.js route handlers) + Upstash Redis**: one fixed region avoids the Gemini problem; max duration 300 s, personal use only. Still needs the external store and adds a Node runtime, for no gain over a ~10 MB binary.
