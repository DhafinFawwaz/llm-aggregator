---
name: retro
description: Turn the lessons of recent work into harness updates (CLAUDE.md Learnings, ADRs, GLOSSARY, loop/tasks.yaml, skills, hooks). Use at the end of a task or plan phase, when the Stop hook asks for a retro, or when the user says "retro".
---

# Retro

The harness of this repo improves itself: every stretch of work leaves it a little better for the next session. A retro is how. One retro covers the work since the previous retro.

## 1. Harvest

List every **lesson** from the work since the last retro. A lesson is any of:

- a correction or preference from the user;
- a surprise: a provider, crate, tool or API behaving differently from what plan.md, the docs or you expected;
- a command or approach that failed and the one that then worked;
- a decision made with a real trade-off;
- a procedure you did step by step that will be needed again;
- work discovered that is outside the current task.

Done when: you have gone through the conversation since the last retro and each lesson is on the list. An empty list is a valid result.

## 2. Route

Put each lesson in exactly one home (the first that fits):

| Lesson | Home |
|---|---|
| Hard to reverse + surprising + real trade-off | new ADR in `docs/adr/` (format: next number, title, 1–3 sentences of context, decision and why) |
| A project term settled or renamed | `GLOSSARY.md` |
| Work discovered, out of scope now | new task in `loop/tasks.yaml` (status `todo`, with `verify`) |
| A multi-step procedure done twice | a skill in `.claude/skills/<name>/SKILL.md` |
| Something that must happen every time, without relying on memory | a hook in `.claude/settings.json` + script in `.claude/hooks/` (pipe-test it before saving) |
| Any other fact, gotcha or preference | one line under the right heading in `CLAUDE.md` → **Learnings**: `- YYYY-MM-DD <area>: <fact>. <how to apply>` |

Write the lesson as the positive rule ("send `stream_options` only to providers with `stream_usage = true`"), with the reason.

Done when: every harvested lesson is written in its home.

## 3. Prune

Read `CLAUDE.md` top to bottom and:

- delete lines that the code, config or `--help` now states (the environment is the source of truth);
- merge lines that say the same thing; keep each meaning in one place;
- delete or fix lines that turned out wrong or stale;
- move a Learnings cluster (5+ lines on one area) into an ADR, a skill or a doc with a one-line pointer left behind.

Done when: `wc -l CLAUDE.md` is ≤ 150 and no two lines carry the same meaning.

## 4. Improve the improver

If this retro, the Stop hook nudge, or the `work-task` loop was noisy, missed a lesson, or routed it badly, fix the cause now: edit this skill, `.claude/skills/work-task/SKILL.md`, or `.claude/hooks/learnings-nudge.sh` (pipe-test a hook change with a synthetic transcript first). Add one Learnings line saying what changed and why.

## 5. Report

One line per change: `retro: <file> — <what>`. With no changes: `retro: no new learnings`.
