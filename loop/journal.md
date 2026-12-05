# Loop journal

One row per run, newest last. Format and run-log template: `loop/README.md`.

Rows marked *backfilled* were written when the journal was created (2026-12-05) for tasks done earlier in the same session, before run logs existed. Times come from the proxy's own log lines where there were any (T01–T05 have the date only); their details live in the plan, `FORK.md` and git history.

| End (UTC) | Task | Outcome | Verify | Run log |
|---|---|---|---|---|
| 2026-12-05 | T01 | done | pass | *backfilled* |
| 2026-12-05 | T02 | done | pass | *backfilled* |
| 2026-12-05 | T03 | done | pass | *backfilled* |
| 2026-12-05 | T04 | done | pass | *backfilled* |
| 2026-12-05 | T05 | done | pass | *backfilled* |
| 2026-12-05T03:27Z | T03b | done | pass | *backfilled*: live run with the user's keys, gemini answered `auto` |
| 2026-12-05T03:33Z | T06 | done | pass | *backfilled*: keystore + Seam S3, S4 dropped |
| 2026-12-05T03:43Z | T07 | done | pass | *backfilled*: keys admin API; fixed mounted-route path values |
| 2026-12-05T03:50Z | T08 | done | pass | *backfilled*: per-key usage incl. stream tokens |
| 2026-12-05T03:55Z | T09 | done | pass | [run](runs/2026-12-05/035500Z-T09.md) |
| 2026-12-05T04:03Z | T10 | review | pass | [run](runs/2026-12-05/040300Z-T10.md) |
| 2026-12-05T04:12Z | T14 | done | pass | [run](runs/2026-12-05/041200Z-T14.md) |
| 2026-12-05T04:13Z | T15 | done | pass | [run](runs/2026-12-05/041300Z-T15.md) |
| 2026-12-05T04:20Z | T11 | review | pass | pushed b5a89c4, 4/4 commits verified; two security reviews (T15 and T16/T17 came out of them) |
| 2026-12-05T04:29Z | T12 | review | pass | deployed to api.llm.dhafinfawwaz.com (compose, Coolify); details in tasks.yaml T12 |
| 2026-12-05T04:36Z | T18 | done | pass | AGG_CATALOG_URL turns on upstream's replica from agg.Load (no new Seam) |
| 2026-12-05T04:36Z | T17 | done | pass | AGG_ADMIN_TOKEN for /api/*, /api/session gives the UI the proxy token |
| 2026-12-05T04:36Z | T19 | review | pass | upload-keys.py + docs/using-the-api.md; the user runs the real upload |
| 2026-12-05T04:41Z | T12 | review | pass | redeployed c4be440: 4 Providers ready, catalog replica pulled and hot-reloaded, admin token generated (runtime only), / 200, /v1 + /api 401, cross-site 403 |
| 2026-12-05T04:46Z | T20 | done | pass | OpenRouter free requests left per Key from /api/v1/key (live: 47 of 50) |
| 2026-12-05T04:51Z | T10 T11 T16 T19 | done | pass | user waived light mode and Playground checks; push and upload scripts proven in use |
| 2026-12-05T04:52Z | T13 | done | n/a | user declined upstream PRs; drafts kept, Seams stay local |
