#!/usr/bin/env bash
# One-glance loop status: tasks by status, the task in progress, the last journal rows,
# and whether a loop is running.
#
#   loop/status.sh [rows]     default 8 journal rows
set -euo pipefail
cd "$(dirname "$0")/.."

python3 - "${1:-8}" <<'EOF'
import re, sys, collections
rows = int(sys.argv[1])
tasks, cur = [], None
for line in open("loop/tasks.yaml"):
    m = re.match(r"\s+- id: (\S+)", line)
    if m:
        cur = {"id": m.group(1)}
        tasks.append(cur)
    elif cur is not None:
        m = re.match(r"\s+(title|status|blocked_reason): '?(.*?)'?\s*$", line)
        if m:
            cur[m.group(1)] = m.group(2)
by = collections.defaultdict(list)
for t in tasks:
    by[t.get("status", "?")].append(t["id"])
print("tasks:", "  ".join(f"{s} {len(by[s])}" for s in ("done", "doing", "review", "todo", "blocked") if by[s]))
for s in ("doing", "review", "blocked"):
    for t in tasks:
        if t.get("status") == s:
            extra = f" - {t['blocked_reason']}" if s == "blocked" and "blocked_reason" in t else ""
            print(f"  {s:8} {t['id']:5} {t.get('title', '')}{extra}")
nxt = next((t for t in tasks if t.get("status") == "todo"), None)
if nxt:
    print(f"  next     {nxt['id']:5} {nxt.get('title', '')}")
print()
journal = [l.rstrip() for l in open("loop/journal.md") if l.startswith("| 20")]
print(f"journal (last {min(rows, len(journal))} of {len(journal)}):")
for l in journal[-rows:]:
    print(" ", l)
EOF
if [[ -d .claude/state/loop.lock ]]; then
  echo; echo "loop: running (latest raw logs: $(ls -td loop/logs/*/ 2>/dev/null | head -1))"
fi
