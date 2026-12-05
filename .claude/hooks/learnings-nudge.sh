#!/usr/bin/env bash
# Stop hook: asks Claude to run the `retro` skill when real work happened since the last retro.
#
# Blocks the stop once (with a reason) only when ALL are true:
#   - this stop is not itself a continuation caused by this hook (stop_hook_active=false)
#   - the session's last edit to a non-harness file comes AFTER its last retro turn
#     (edits made before the user's next prompt belong to the retro: they are its output)
#     (harness files = CLAUDE.md, GLOSSARY.md, docs/adr/, .claude/, loop/; editing them never triggers)
#   - at least LLMAGG_NUDGE_MIN_SECONDS (default 1200) passed since this hook last nudged
# State per session lives in .claude/state/ (git-ignored).
# Changing this hook: pipe-test it against the real session transcript in ~/.claude/projects/<project>/
# and against synthetic ones. Edits made before the user's next prompt count as the retro's own output
# (it once fired on scripts/smoke.sh, which a retro had just written); isMeta lines are not user prompts.
set -euo pipefail

input=$(cat)
[[ "$(jq -r '.stop_hook_active // false' <<<"$input")" == "true" ]] && exit 0

session=$(jq -r '.session_id // "unknown"' <<<"$input")
transcript=$(jq -r '.transcript_path // empty' <<<"$input")
[[ -z "$transcript" || ! -f "$transcript" ]] && exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"
state_dir="$root/.claude/state"
mkdir -p "$state_dir"
state="$state_dir/nudge-$session"

last_nudge=0
[[ -f "$state" ]] && read -r last_nudge <"$state" || true
now=$(date +%s)
(( now - last_nudge < ${LLMAGG_NUDGE_MIN_SECONDS:-1200} )) && exit 0

# One marker per relevant transcript line: "E <line> <path>" for an edit, "R <line>" for a retro run,
# "U <line>" for a prompt the user typed (tool results and isMeta lines, such as injected skill
# text and hook feedback, are user-type lines too; they are skipped).
markers=$(jq -rR '
  (fromjson? // empty) as $m
  | if $m.type == "assistant" then
      $m.message.content[]?
      | select(.type == "tool_use")
      | if (.name | test("^(Edit|Write|MultiEdit|NotebookEdit)$")) then
          "E \(input_line_number) \(.input.file_path // .input.notebook_path // "")"
        elif .name == "Skill" and ((.input.skill // "") | test("(^|:)retro$")) then
          "R \(input_line_number)"
        else empty end
    elif $m.type == "user" and (($m.message.content | tostring) | test("<command-name>/?retro</command-name>")) then
      "R \(input_line_number)"
    elif $m.type == "user" and (($m.isMeta // false) | not) and (($m.message.content | type) == "string"
           or any($m.message.content[]?; .type == "text")) then
      "U \(input_line_number)"
    else empty end' "$transcript" 2>/dev/null || true)

harness='/CLAUDE\.md$|/GLOSSARY\.md$|/loop/|/docs/adr/|/\.claude/'
last_retro=$(awk '$1=="R"{n=$2} END{print n+0}' <<<"$markers")
# The retro turn ends at the first user prompt after it; with none yet, it is still running.
retro_end=$(awk -v r="$last_retro" '$1=="U" && $2>r {print $2; exit}' <<<"$markers")
(( last_retro > 0 )) && [[ -z "$retro_end" ]] && exit 0
retro_end=${retro_end:-0}
edited=$(awk -v r="$retro_end" '$1=="E" && $2>r {print $3}' <<<"$markers" \
  | grep -vE "$harness" | sort -u | head -20 || true)

[[ -z "$edited" ]] && exit 0

echo "$now" >"$state"
files=$(tr '\n' ' ' <<<"$edited")
jq -n --arg f "$files" '{
  decision: "block",
  reason: ("Harness check: you changed " + $f + "since the last retro. Run the `retro` skill now: record any lesson from this stretch of work (CLAUDE.md Learnings, ADR, GLOSSARY, loop/tasks.yaml, skill or hook), prune what went stale, then finish. If there is nothing new, say \"retro: no new learnings\" in one line and stop.")
}'
