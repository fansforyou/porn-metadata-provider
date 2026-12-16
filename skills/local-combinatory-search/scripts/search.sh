#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat >&2 <<'EOF'
Usage:
  search.sh [--port PORT] [--manual 0|1] [--year YEAR] [--filename PATH] [--keep] <search string>

Starts the local service if needed, then POSTs a match request to the combined
/all/library/metadata/matches endpoint and prints the JSON response.

Options:
  --port PORT      Port to use (default: 3300, or $PORT if set)
  --manual 0|1     Plex manual match flag (default: 1)
  --year YEAR      Optional year hint
  --filename PATH  Optional filename hint (defaults to the search string)
  --keep           Leave a server started by this script running
  -h, --help       Show this help
EOF
}

PORT="${PORT:-3300}"
MANUAL=1
YEAR=""
FILENAME=""
KEEP=0

args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --port) PORT="$2"; shift 2 ;;
    --manual) MANUAL="$2"; shift 2 ;;
    --year) YEAR="$2"; shift 2 ;;
    --filename) FILENAME="$2"; shift 2 ;;
    --keep) KEEP=1; shift ;;
    -h|--help) usage; exit 0 ;;
    --) shift; args+=("$@"); break ;;
    -*) echo "Unknown option: $1" >&2; usage; exit 2 ;;
    *) args+=("$1"); shift ;;
  esac
done

if [[ ${#args[@]} -ne 1 ]]; then
  usage
  exit 2
fi

QUERY="${args[0]}"
if [[ -z "$FILENAME" ]]; then
  FILENAME="$QUERY"
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$ROOT"

BASE_URL="http://127.0.0.1:${PORT}"
LOG_FILE="${TMPDIR:-/tmp}/porn-metadata-provider-combinatory-search-${PORT}.log"
STARTED_PID=""

cleanup() {
  if [[ -n "$STARTED_PID" && "$KEEP" -ne 1 ]]; then
    kill "$STARTED_PID" >/dev/null 2>&1 || true
    wait "$STARTED_PID" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

is_healthy() {
  curl -fsS --max-time 1 "${BASE_URL}/health" >/dev/null 2>&1
}

if ! is_healthy; then
  echo "Starting local service on ${BASE_URL} (log: ${LOG_FILE})..." >&2
  PORT="$PORT" go run ./cmd/server >"$LOG_FILE" 2>&1 &
  STARTED_PID=$!

  for _ in $(seq 1 60); do
    if is_healthy; then
      break
    fi
    if ! kill -0 "$STARTED_PID" >/dev/null 2>&1; then
      echo "Server exited before becoming healthy. Last log lines:" >&2
      tail -n 80 "$LOG_FILE" >&2 || true
      exit 1
    fi
    sleep 1
  done

  if ! is_healthy; then
    echo "Server did not become healthy at ${BASE_URL}. Last log lines:" >&2
    tail -n 80 "$LOG_FILE" >&2 || true
    exit 1
  fi
else
  echo "Using existing service at ${BASE_URL}" >&2
fi

payload="$(
  QUERY="$QUERY" FILENAME="$FILENAME" MANUAL="$MANUAL" YEAR="$YEAR" python3 - <<'PY'
import json, os
payload = {
    "type": 1,
    "title": os.environ["QUERY"],
    "filename": os.environ["FILENAME"],
    "manual": int(os.environ["MANUAL"]),
}
year = os.environ.get("YEAR", "")
if year:
    payload["year"] = int(year)
print(json.dumps(payload))
PY
)"

echo "POST ${BASE_URL}/all/library/metadata/matches" >&2
echo "Request: ${payload}" >&2

response="$(
  curl -sS --fail-with-body \
    -X POST "${BASE_URL}/all/library/metadata/matches" \
    -H 'Content-Type: application/json' \
    -H 'X-Plex-Container-Start: 0' \
    -H 'X-Plex-Container-Size: 20' \
    -d "$payload"
)"

RESPONSE="$response" python3 - <<'PY'
import json, os, sys
raw = os.environ["RESPONSE"]
try:
    data = json.loads(raw)
except Exception:
    sys.stdout.write(raw)
    if not raw.endswith("\n"):
        sys.stdout.write("\n")
    raise SystemExit(0)

mc = data.get("MediaContainer", {})
for m in mc.get("Metadata", []):
    roles = [r.get("tag") for r in m.get("Role", []) if r.get("tag")]
    role_details = [
        {"tag": r.get("tag"), "role": r.get("role")}
        for r in m.get("Role", [])
        if r.get("tag")
    ]
    summary = {
        "title": m.get("title"),
        "year": m.get("year"),
        "guid": m.get("guid"),
        "roles": roles,
        "roleDetails": role_details,
    }
    print("MATCH:", json.dumps(summary, ensure_ascii=False))

print("JSON:")
print(json.dumps(data, indent=2, ensure_ascii=False))
PY

if [[ -n "$STARTED_PID" && "$KEEP" -eq 1 ]]; then
  echo "Server left running (pid ${STARTED_PID}, log ${LOG_FILE})." >&2
fi
