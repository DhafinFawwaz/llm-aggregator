---
status: superseded by ADR 0006
---

# State in one JSON file; keys stored in plaintext

It's a single-user tool with a handful of keys and counters, so keys, usage counters, the model cache and the priority list live in `data/state.json`. Writes are atomic (temp file + rename), the file is `0600` and `data/` is `0700`. Using no database keeps the binary small and the state readable by hand. Keys are not encrypted because the service has to read them unattended, and encrypting with a key stored next to them adds nothing. The protection is the file permissions and the localhost-by-default bind.

## Consequences

- Per-minute windows and cooldowns are kept only in memory and lost on restart. Day and total counters are flushed every 30 s.
- Revisit (new ADR) if the service ever serves more than one user or runs on a shared host.
