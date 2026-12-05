---
status: accepted
---

# Keep the fork mergeable: our own packages, listed Seams, merge not rebase

The user wants to keep pulling upstream updates. So all fork code lives in new packages under `pkg/agg/` (plus `scripts/`, docs and harness files). An edit to an upstream file is allowed only as a **Seam**: small, behaviour-neutral, recorded in `FORK.md`, and offered upstream as a PR when it is generally useful. Upstream files are never reformatted or refactored. `main` is published, so upstream comes in with `git merge upstream/main` (`scripts/sync-upstream.sh`), never with a rebase. Upstream's own test suite must pass after every merge.

## Consequences

- When upstream changes a file that holds a Seam, the merge conflict is limited to the lines `FORK.md` lists.
- If a feature can't be built from new packages plus a small Seam, prefer proposing the hook upstream over a larger local edit.
