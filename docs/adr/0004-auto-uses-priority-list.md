---
status: superseded by ADR 0006 (upstream strategies decide `auto`)
---

# `auto` follows a priority list the user edits, not a quality ranking

freellm ranks models by LMArena Elo with fuzzy cross-provider id matching, adjusted by observed health. It is its most complex and most fragile part (about 400 lines, with heuristics for id normalisation). In v1, `auto` walks an ordered list of `provider/model` entries that the user edits in the UI, then the remaining discovered models. Health shows up only as key cooldowns, not as a score. Leaderboard ranking stays an optional phase-6 feature that can fill the list's default order without changing routing.
