---
name: work-task
description: Do exactly one task from loop/tasks.yaml (pick, implement, verify, update status, retro, run log). Use when the user says "next task", "work the plan", "continue", or runs /loop or loop/run.sh.
---

# Work one task

One task per run, so each run starts with a fresh context and a small scope. `loop/tasks.yaml` is the single source of truth for task status, `plan.md` holds the design that tasks point at, and every run leaves a run log and a journal row (`loop/README.md`).

## 1. Pick

Read `loop/tasks.yaml`. Note the start time (UTC): the run log needs it.

- A task with `status: doing` → resume it (a previous run stopped mid-task).
- Otherwise, take the first `status: todo` task whose `depends_on` are all `done`.
- None runnable → print one of these sentinel lines and stop. Inside `/loop`, also end the loop.
  - `LOOP DONE` when every task is `done`;
  - `LOOP REVIEW: <ids>` when what remains waits on `review` tasks (the user must check them);
  - `LOOP BLOCKED: <ids>` when what remains waits on `blocked` tasks. A task that waits on the user (e.g. T12: they create the Coolify app) is `blocked` with a `blocked_reason` saying what they must do; repeat that reason to the user.

Set the task to `status: doing` and save before touching code.

## 2. Load context

Read the `plan.md` section in `plan_ref`, the accepted ADRs in `docs/adr/`, `FORK.md`, `GLOSSARY.md`, and CLAUDE.md **Learnings**. Use the glossary's terms in code and API fields. Read the upstream code you will touch or call before designing. Fork code goes in `pkg/agg/`; an edit to an upstream file is a Seam, so add or update its `FORK.md` row in the same task (ADR 0007).

## 3. Implement

Work test-first (the `tdd` skill) inside the task's scope. If you discover work that the task does not need, add it as a new `todo` task instead of doing it.

Done when: the task's `acceptance` is met and the fork gate is green: `gofmt -l .` prints nothing, `go vet ./...` and `go test -race ./...` pass. Upstream's tests passing is what proves a Seam changed no upstream behaviour.

## 4. Verify

Run the task's `verify` command exactly as written and read its output.

- Exit 0 → `status: done`, set `done_at` (YYYY-MM-DD).
- `human_check: true` and verify green → `status: review`, and write in `notes` what the user must check.
- Red → fix and rerun. After 3 failed fix attempts → `status: blocked`, `blocked_reason: <one line>`.
- A task that changes how requests or keys flow also runs `scripts/smoke.sh` when `./.env` exists: unit tests use mock Providers, and only a live call catches a real Provider's surprise.
- A task that changes the web UI also gets a browser pass (Claude in Chrome, its own tab, closed afterwards) against a proxy running with the real keys: look at every tab it touched and read the console for errors. In T10 this caught three bugs the tests could not.

A task is never `done` on a verify you did not run in this session.

## 5. Retro

Run the `retro` skill.

## 6. Log

Write the run log `loop/runs/<YYYY-MM-DD>/<HHMMSS>Z-<id>.md` from the template in `loop/README.md`, and append its row to `loop/journal.md`. Take the row's time from `date -u +%Y-%m-%dT%H:%MZ` in the same command that writes the row (a remembered or guessed time was wrong twice). Also for a run that ends `blocked` or is cut short: the log is how the next run (or the user) learns what happened.

Done when: the run log names every file changed, the verify command with its exit code and output tail, each decision and where each lesson was routed; and the journal's last row links to it.

## 7. Commit (only if enabled)

When `settings.commit_each_task: true` in `loop/tasks.yaml`, commit the task's changes (run log and journal row included) following CLAUDE.md → **Git and GitHub** (signed, single author, no trailers), message `<id>: <title>`. Push only when `settings.push_each_task: true`.

## 8. Report

Three lines: `<id> <title>: <status>`, the verify command and its result, `next: <id> <title>` (or the sentinel line from step 1).
