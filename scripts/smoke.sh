#!/bin/sh
# Smoke test one environment after a deploy. Usage: scripts/smoke.sh <env> <api-url>
#   staging: run the recorder once and the scorer on today, then check the API
#            serves what they wrote (staging has no schedules of its own).
#   prod:    check the API answers and the recorder's newest snapshot is fresh.
set -eu
ENV=$1 URL=${2%/}
fail() { echo "smoke test failed: $*" >&2; exit 1; }

if [ "$ENV" = staging ]; then
  aws lambda invoke --function-name bide-staging-ingest --cli-binary-format raw-in-base64-out \
    --payload '{"once":true}' /tmp/ingest.json >/dev/null
  cat /tmp/ingest.json; echo
  grep -q '"Errors":0' /tmp/ingest.json || fail "recorder reported errors"
  TODAY=$(TZ=America/Vancouver date -d '-3 hours' +%F)
  aws lambda invoke --function-name bide-staging-score --cli-binary-format raw-in-base64-out \
    --payload "{\"date\":\"$TODAY\"}" /tmp/score.json >/dev/null
  cat /tmp/score.json; echo
  grep -q '"date"' /tmp/score.json || fail "scorer did not score $TODAY"
fi

code=$(curl -s -o /tmp/health.json -w '%{http_code}' "$URL/api/health")
cat /tmp/health.json; echo
[ "$code" = 200 ] || fail "/api/health returned $code"
curl -sf "$URL/api/live" | head -c 300 >/dev/null || fail "/api/live"
curl -sf "$URL/api/scores" >/dev/null || fail "/api/scores"
echo "smoke test passed: $ENV"
