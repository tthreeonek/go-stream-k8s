#!/usr/bin/env bash
set -Eeuo pipefail
URL=${STREAM_URL:-http://127.0.0.1:8080}
HOST=${STREAM_HOST:-stream.localhost}
BENCH=${BENCH:-./streambench}
OUT=${1:-bench-results}
mkdir -p "$OUT"
NS=stream
show() {
  date -u +%FT%TZ
  kubectl -n "$NS" get hpa stream-api
  kubectl -n "$NS" get deploy stream-api
  kubectl -n "$NS" top pods --no-headers | awk '/^stream-api/' || true
}
watch_hpa() {
  while true; do
    show
    sleep 10
  done
}
run() {
  local name=$1
  shift
  "$BENCH" "$@" | tee "$OUT/$name.json"
}
show > "$OUT/before.txt"
watch_hpa > "$OUT/hpa-watch.txt" 2>&1 &
observer=$!
trap 'kill "$observer" 2>/dev/null || true' EXIT
status=0
run ingest-500 -url "$URL/metrics" -host "$HOST" -rps 500 -seconds 300 -workers 32 -min-success-pct 99 -max-p95-ms 50 || status=1
run ingest-1100 -url "$URL/metrics" -host "$HOST" -rps 1100 -seconds 60 -workers 64 -min-success-rps 1000 -min-success-pct 99 -max-p95-ms 50 || status=1
show > "$OUT/after.txt"
kubectl -n "$NS" describe hpa stream-api > "$OUT/hpa-describe.txt"
kubectl -n "$NS" get events --sort-by=.metadata.creationTimestamp > "$OUT/events.txt"
kubectl -n "$NS" logs -l app.kubernetes.io/name=stream-api --tail=80 --prefix=true > "$OUT/api-logs.txt"
exit "$status"
