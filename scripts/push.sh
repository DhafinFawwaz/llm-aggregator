#!/usr/bin/env bash
# Push main to origin after the checks a public fork needs (T16):
#   1. the repo-local identity and SSH signing are set (CLAUDE.md -> Git and GitHub);
#   2. the work tree is clean, so what is checked is exactly what is pushed;
#   3. every unpushed commit is authored by that address and signed (%G? = G);
#   4. no line those commits add (in any of them, not just at HEAD) holds a
#      ./.env value, a key pattern, a home-directory path or a denylist term;
#   5. push, then wait for GitHub to report HEAD as verified.
#
# Usage: scripts/push.sh [--dry-run]     (--dry-run stops after step 4)
#
# The denylist is $(git rev-parse --git-dir)/push-denylist: one term per line,
# matched case-insensitively. It lives inside .git so it is never committed:
# put personal words there (work account names, employer), not in this script.
# Findings print file and variable names only, never a value.
set -euo pipefail

want_email="dhafin.fawwaz@gmail.com"
repo="DhafinFawwaz/llm-aggregator"
dry=false
[[ "${1:-}" == "--dry-run" ]] && dry=true

cd "$(git rev-parse --show-toplevel)"
fail() { echo "push: $*" >&2; exit 1; }

# 1. identity
[[ "$(git config user.email)" == "$want_email" ]] || fail "repo-local user.email is not $want_email"
[[ "$(git config commit.gpgsign)" == "true" ]] || fail "commit.gpgsign is not true"
[[ "$(git config gpg.format)" == "ssh" ]] || fail "gpg.format is not ssh"
[[ "$(git branch --show-current)" == "main" ]] || fail "not on main"

# 2. clean tree
[[ -z "$(git status --porcelain)" ]] || fail "work tree has uncommitted changes; commit or stash them first"

# 3. commits to push
git fetch -q origin 2>/dev/null || true
if git rev-parse -q --verify origin/main >/dev/null; then
  base=origin/main
else
  base=upstream/main # first push: everything the fork added
fi
commits=$(git rev-list "$base"..HEAD)
[[ -n "$commits" ]] || { echo "push: nothing to push ($base is up to date)"; exit 0; }
bad=0
for c in $commits; do
  read -r sig email <<<"$(git log -1 --format='%G? %ae' "$c")"
  if [[ "$email" != "$want_email" ]]; then echo "commit ${c:0:7}: author $email" >&2; bad=1; fi
  if [[ "$sig" != "G" ]]; then echo "commit ${c:0:7}: signature status $sig, want G" >&2; bad=1; fi
done
[[ $bad == 0 ]] || fail "fix the commits above (amend or re-sign) before pushing"

# 4. content scan of every line the pushed commits add, in every commit (a key
#    committed and removed again before the push would still be in history)
git log -p --no-color --no-ext-diff --format='commit %h' "$base"..HEAD >"$(git rev-parse --git-dir)/push-patch"
python3 - "$(git rev-parse --git-dir)" <<'EOF'
import os, re, sys
gitdir = sys.argv[1]

values = {}
if os.path.exists(".env"):
    for line in open(".env"):
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        v = v.strip().strip("\"'")
        if len(v) >= 12:
            values[k.strip()] = v

deny = []
p = os.path.join(gitdir, "push-denylist")
if os.path.exists(p):
    deny = [t.strip().lower() for t in open(p) if t.strip() and not t.startswith("#")]

keys = re.compile(r"gsk_[A-Za-z0-9]{20,}|sk-or-v1-[a-f0-9]{20,}|sk-[A-Za-z0-9]{32,}|hf_[A-Za-z0-9]{20,}"
                  r"|AIza[0-9A-Za-z_\-]{30,}|AQ\.[A-Za-z0-9_\-]{20,}|ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{20,}"
                  r"|-----BEGIN [A-Z ]*PRIVATE KEY")
home = re.compile(r"/Users/(?!Shared\b)[A-Za-z0-9._-]+|/home/(?!nonroot\b)[A-Za-z0-9._-]+")  # nonroot: the distroless container user
# Upstream data full of ids that look like keys: only the .env-value check runs there.
data_files = {"configs/catalog.json", "FREE_MODELS.md"}

hits, lines, commit, path = set(), 0, "?", "?"
for raw in open(os.path.join(gitdir, "push-patch"), errors="ignore"):
    if raw.startswith("commit "):
        commit = raw.split()[1]
        continue
    if raw.startswith("+++ "):
        path = raw[6:].strip() if raw.startswith("+++ b/") else raw[4:].strip()
        continue
    if not raw.startswith("+"):
        continue
    line, lines = raw[1:], lines + 1
    where = f"{commit} {path}"
    for k, v in values.items():
        if v[:12] in line:
            hits.add(f"{where}: value of .env {k}")
    if path in data_files:
        continue
    for m in keys.finditer(line):
        hits.add(f"{where}: key pattern {m.group(0)[:5]}…")
    for m in home.finditer(line):
        hits.add(f"{where}: home path {m.group(0).split('/')[1]}/…")
    low = line.lower()
    for i, t in enumerate(deny):
        if t in low:
            hits.add(f"{where}: denylist term #{i + 1}")
for h in sorted(hits):
    print(h)
print(f"push: scanned {lines} added lines against {len(values)} .env values, key patterns, home paths and {len(deny)} denylist terms: {len(hits)} hits")
sys.exit(1 if hits else 0)
EOF
rm -f "$(git rev-parse --git-dir)/push-patch"

if $dry; then
  echo "push: --dry-run, $(wc -w <<<"$commits" | tr -d ' ') commits would go to origin/main"
  exit 0
fi

# 5. push and confirm
git push -u origin main
head=$(git rev-parse HEAD)
for _ in 1 2 3 4 5 6 7 8 9 10; do
  v=$(gh api "repos/$repo/commits/$head" --jq .commit.verification.verified 2>/dev/null || true)
  [[ "$v" == "true" ]] && { echo "push: ${head:0:7} pushed and verified on GitHub"; exit 0; }
  sleep 2
done
fail "${head:0:7} pushed, but GitHub does not report it as verified (gh api repos/$repo/commits/$head)"
