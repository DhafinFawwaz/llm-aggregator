# Task loop

The fork is built by a loop: each run takes one task from the queue, implements it test-first, proves it with the task's `verify` command, and leaves a record. The `work-task` skill (`.claude/skills/work-task/SKILL.md`) is the procedure for one run; this folder holds everything the loop reads and writes.

| Path | What | In git |
|---|---|---|
| `tasks.yaml` | The queue: one entry per task with status, dependencies, acceptance, `verify`. The only place task status lives. | yes |
| `journal.md` | One row per run, appended: when, task, outcome, verify result, link to the run log. Read it to see the history at a glance. | yes |
| `runs/<YYYY-MM-DD>/<HHMMSS>Z-<id>.md` | One log per run (template below): what changed, verify output, decisions, lessons. | yes |
| `logs/<run-id>/` | Raw output of headless iterations (`run.sh`). Bulky, so local only. | no |
| `run.sh` | Headless runner: fresh `claude -p "/work-task"` per iteration. | yes |
| `status.sh` | Queue summary, task in progress, last journal rows, whether a loop is running. | yes |
| `STOP` | Create it to stop `run.sh` after the current iteration. | no |

## Running it

- One task, in a session: `/work-task`. Several, in a session: `/loop /work-task`.
- Headless, unattended: `loop/run.sh [max]`. It stops on a sentinel (`LOOP DONE`, `LOOP REVIEW: <ids>`, `LOOP BLOCKED: <ids>`), when `claude` fails, on `loop/STOP`, after two iterations that changed no task status, or at `max`. A lock in `.claude/state/loop.lock` keeps two loops from running at once.
- Watch: `loop/status.sh`, or `tail -f loop/logs/<run-id>/loop.log`.

## Task statuses

`todo` → `doing` (set before touching code) → `done` (verify passed this run), or `review` (`human_check: true`: the user checks something by hand, written in `notes`), or `blocked` (`blocked_reason` says what is needed: 3 failed fix attempts, or a gate only the user can open, such as T12's Coolify app).

## Run log template

Write it at the end of the run, before the retro's commit (if commits are on). Keep it factual and short; link files instead of pasting code.

```markdown
# <id> <title>

- Run: <start UTC> → <end UTC> (<minutes> min), <session: interactive | headless run-id>
- Outcome: done | review | blocked | doing (interrupted)
- Verify: `<command>` → exit <n>

## Changes
- <path>: <what and why, one line>

## Verify output
<last ~10 lines of the verify command, keys never printed>

## Decisions
- <decision>: <reason> (or "none")

## Lessons
- <lesson> → <where it was routed: CLAUDE.md Learnings / ADR / task / skill>

## Next
<next task id and title, or the sentinel>
```

Then append one row to `journal.md`:

`| <end UTC, YYYY-MM-DDTHH:MMZ> | <id> | <outcome> | <verify: pass/fail> | [run](runs/<date>/<file>.md) |`

## Rules

Learned while building the loop (moved here from CLAUDE.md Learnings, 2026-12-05).

- `tasks.yaml`: free-text values containing `: ` break YAML, so single-quote `title`, `acceptance` and `verify`. Validate after each edit with `ruby -ryaml -e 'YAML.load_file("loop/tasks.yaml")'` (system Ruby is always present on macOS).
- The user wants every run traceable, not just a status field, so each `work-task` run writes `loop/runs/<date>/<time>Z-<id>.md` and a `loop/journal.md` row. Pipe-test `loop/run.sh` changes with a fake `claude` on `PATH` in a scratch copy, never against the real journal.
- Take run times from `date -u` and log lines, never estimates; the first journal backfill guessed times that ended up later than "now". The proxy logs in local time (UTC+7 on this Mac).
