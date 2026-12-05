#!/usr/bin/env bash
# Pull the latest kaiser-data/free-llm-proxy-router into this fork (ADR 0007).
#
#   scripts/sync-upstream.sh            # merge upstream/main into the current branch, then test
#   scripts/sync-upstream.sh --dry-run  # only show what would come in
#
# Merges (never rebases: main is published). Stops on a dirty tree, a merge conflict or a red test;
# on a conflict it prints the FORK.md Seam rows of the conflicted files.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"
dry=false; [[ "${1:-}" == "--dry-run" ]] && dry=true

git remote get-url upstream >/dev/null 2>&1 \
  || git remote add upstream https://github.com/kaiser-data/free-llm-proxy-router.git

git fetch --quiet upstream
incoming=$(git log --oneline HEAD..upstream/main)
if [[ -z "$incoming" ]]; then
  echo "sync: already up to date with upstream/main ($(git rev-parse --short upstream/main))."
  exit 0
fi
echo "sync: incoming from upstream/main:"
echo "$incoming" | sed 's/^/  /'
echo "sync: upstream files touched that hold a Seam:"
git diff --name-only HEAD...upstream/main | while read -r f; do
  grep -F "\`$f\`" FORK.md || true
done | sed 's/^/  /'
$dry && exit 0

if [[ -n "$(git status --porcelain --untracked-files=no)" ]]; then
  echo "sync: commit or stash your changes first (tracked files are modified)." >&2
  exit 1
fi

if ! git merge --no-ff --no-edit upstream/main; then
  echo >&2
  echo "sync: merge conflict. Seams in the conflicted files (see FORK.md):" >&2
  git diff --name-only --diff-filter=U | while read -r f; do
    grep -F "\`$f\`" FORK.md || echo "  $f (no Seam listed: an upstream-only file should not conflict, check why)"
  done >&2
  echo "sync: resolve, then run: go build ./... && go vet ./... && go test ./... && git commit" >&2
  exit 1
fi

echo "sync: merged; running checks"
go build ./...
go vet ./...
go test ./...
echo "sync: done. Upstream at $(git rev-parse --short upstream/main); push when ready."
