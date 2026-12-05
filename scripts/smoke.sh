#!/usr/bin/env bash
# Live smoke test (fork): build the proxy, start it with the keys in ./.env and
# a throwaway keystore, send model "auto" once without and once with streaming,
# then stop it. Prints which model answered; never prints a key.
#
#   scripts/smoke.sh [--test-keys] [port]      default port 18080
#
# --test-keys also lists the keystore (masked) and runs POST /api/keys/{id}/test
# on every active Key: one small chat request per Key.
#
# AGG_DATA_DIR defaults to a fresh temp dir so the real keystore is untouched;
# set it to test against an existing one.
set -euo pipefail
cd "$(dirname "$0")/.."

test_keys=false
if [[ "${1:-}" == "--test-keys" ]]; then test_keys=true; shift; fi
port="${1:-18080}"
data="${AGG_DATA_DIR:-$(mktemp -d)}"
log="$(mktemp)"

go build -o bin/free-llm-proxy ./cmd/free-llm-proxy
AGG_DATA_DIR="$data" bin/free-llm-proxy -p "$port" >"$log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true' EXIT

token="${PROXY_AUTH_TOKEN:-}"
if [[ -z "$token" && -f .env ]]; then
  token="$(sed -n 's/^PROXY_AUTH_TOKEN=//p' .env | tail -1 | tr -d '"'"'"' ')"
fi
auth=()
[[ -n "$token" ]] && auth=(-H "Authorization: Bearer $token")

base="http://127.0.0.1:$port"
for _ in $(seq 50); do
  curl -sf "${auth[@]+"${auth[@]}"}" "$base/health" >/dev/null && break
  sleep 0.2
done
if ! kill -0 "$pid" 2>/dev/null || ! grep -q "listening on" "$log"; then
  echo "proxy did not start (port $port taken?):" >&2
  tail -5 "$log" >&2
  exit 1
fi
grep -E "keystore|providers ready|skipped" "$log" || true

chat() {
  curl -sS -m 90 "${auth[@]+"${auth[@]}"}" "$base/v1/chat/completions" \
    -H 'Content-Type: application/json' -d "$1"
}

echo "--- non-streaming"
chat '{"model":"auto","messages":[{"role":"user","content":"Reply with OK."}]}' |
  python3 -c 'import sys,json; d=json.load(sys.stdin); print(d.get("model"), "->", (d.get("choices") or [{}])[0].get("message",{}).get("content","")[:60] or d)'

echo "--- streaming"
chat '{"model":"auto","stream":true,"messages":[{"role":"user","content":"Count 1 to 3."}]}' |
  python3 -c '
import sys, json
model, text, usage = None, "", None
for line in sys.stdin:
    line = line.strip()
    if not line.startswith("data: ") or line == "data: [DONE]":
        continue
    d = json.loads(line[6:])
    model = d.get("model", model)
    usage = d.get("usage") or usage
    for c in d.get("choices", []):
        text += (c.get("delta") or {}).get("content") or ""
print(model, "->", text[:60], "| usage in stream:", bool(usage))
'
if $test_keys; then
  echo "--- keys"
  keys=$(curl -sS "${auth[@]+"${auth[@]}"}" "$base/api/keys")
  python3 -c 'import sys,json; [print(k["provider"], k["id"], k["secret"], "active" if k["active"] else "inactive") for k in json.load(sys.stdin)["keys"]]' <<<"$keys"
  for id in $(python3 -c 'import sys,json; print(" ".join(k["id"] for k in json.load(sys.stdin)["keys"] if k["active"]))' <<<"$keys"); do
    curl -sS -m 90 -X POST "${auth[@]+"${auth[@]}"}" "$base/api/keys/$id/test" |
      python3 -c 'import sys,json; d=json.load(sys.stdin); print("test", sys.argv[1], "ok" if d.get("ok") else "FAIL", d.get("status"), d.get("model"), str(d.get("latency_ms"))+"ms", (d.get("error") or "")[:100])' "$id"
  done
fi
echo "--- keystore: $data"
