#!/usr/bin/env bash
# Headless task loop (see loop/README.md). Each iteration is a fresh `claude -p` session running
# /work-task once: one task from loop/tasks.yaml, which writes its run log and journal row itself.
#
#   loop/run.sh            # up to 10 iterations
#   loop/run.sh 3          # up to 3
#   touch loop/STOP        # stop after the current iteration (the file is removed on exit)
#
# Stops on: a sentinel line (LOOP DONE / LOOP REVIEW / LOOP BLOCKED), claude exiting non-zero,
# loop/STOP, two iterations in a row that changed no task status (stall), or the iteration cap.
# Raw output of each iteration: loop/logs/<run-id>/iter-<n>.log (git-ignored).
#
# Permissions: headless runs refuse any Bash command not allowed in settings. Add what the tasks'
# `verify` lines need (go build/vet/test, gofmt, bash scripts/*.sh, bash loop/*.sh) to
# .claude/settings.local.json -> permissions.allow yourself; a refused command ends as a blocked task.
set -euo pipefail

max="${1:-10}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

run_id="$(date -u +%Y%m%dT%H%M%SZ)"
logdir="loop/logs/$run_id"
mkdir -p "$logdir" .claude/state
lock=".claude/state/loop.lock"
if ! mkdir "$lock" 2>/dev/null; then
  echo "another loop is running (remove $lock if it is stale)" >&2
  exit 1
fi
trap 'rm -rf "$lock" loop/STOP' EXIT

statuses() { grep -E '^\s+status:' loop/tasks.yaml | tr -d ' ' | paste -sd, -; }
journal_rows() { grep -c '^| 20' loop/journal.md 2>/dev/null || echo 0; }
say() { echo "=== $*" | tee -a "$logdir/loop.log"; }

stalls=0
say "run $run_id: up to $max iterations"
for ((i = 1; i <= max; i++)); do
  if [[ -f loop/STOP ]]; then say "loop/STOP found; stopping"; exit 0; fi
  before="$(statuses)"
  rows_before="$(journal_rows)"
  say "iteration $i/$max $(date -u +%H:%M:%SZ)"
  out="$logdir/iter-$i.log"
  if ! claude -p "/work-task" --permission-mode acceptEdits >"$out" 2>&1; then
    tail -20 "$out" | tee -a "$logdir/loop.log"
    say "claude exited non-zero; stopping"
    exit 1
  fi
  tail -5 "$out" | tee -a "$logdir/loop.log"
  if [[ "$(journal_rows)" == "$rows_before" ]]; then
    printf '| %s | ? | no run log written | - | raw: %s |\n' "$(date -u +%Y-%m-%dT%H:%MZ)" "$out" >>loop/journal.md
    say "iteration wrote no journal row; added a placeholder"
  fi
  if grep -qE '^LOOP (DONE|REVIEW|BLOCKED)' "$out"; then
    say "stopped on sentinel: $(grep -E '^LOOP ' "$out" | tail -1)"
    exit 0
  fi
  if [[ "$(statuses)" == "$before" ]]; then
    stalls=$((stalls + 1))
    if ((stalls >= 2)); then say "two iterations changed no task status; stopping"; exit 1; fi
  else
    stalls=0
  fi
done
say "reached $max iterations"
