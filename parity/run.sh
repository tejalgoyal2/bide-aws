#!/bin/sh
# Score one service day with bide's JavaScript scorer and the Go port, from the
# same snapshot files, and compare. Usage: parity/run.sh <dir> <date> [params-json]
set -eu
DIR=$1 DATE=$2 PARAMS=${3:-'{"rho":0.95,"gamma":0.5,"beta":0,"c":0}'}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT=$ROOT/parity/out && mkdir -p "$OUT"
PORT=${PORT:-8787}
go build -o "$ROOT/bin/bidectl" "$ROOT/cmd/bidectl"
"$ROOT/bin/bidectl" serve -dir "$DIR" -addr "127.0.0.1:$PORT" 2>/dev/null &
SERVER=$!
trap 'kill $SERVER 2>/dev/null' EXIT
sleep 1
# The JS scorer needs a key set; the local server ignores it.
BIDE_URL=http://127.0.0.1:$PORT BIDE_KEY=parity-local \
  node "$ROOT/parity/reference/pipeline/score.mjs" --date "$DATE" --dry --params "$PARAMS" > "$OUT/js.log"
mv "$ROOT/parity/reference/pipeline/out/$DATE.json" "$OUT/js.json"
"$ROOT/bin/bidectl" score -dir "$DIR" -date "$DATE" -params "$PARAMS" -model none > "$OUT/go.json"
node "$ROOT/parity/compare.mjs" "$OUT/js.json" "$OUT/go.json"
