# bide-ml phase 1: does a gradient-boosted model beat bide+?

An offline experiment on locally recorded BC Transit (Victoria) feeds. Every number below was measured by the commands at the end.

## Result (test day 2026-12-19, 2,320,298 events)

| predictor | MAE (s) | P90 abs error (s) |
|---|---|---|
| BC Transit official | 75.80 | 168.0 |
| bide | 80.08 | 174.5 |
| bide+ (params fitted on 12-18) | 72.21 | 157.3 |
| **LightGBM challenger** | **67.15** | **147.2** |

The challenger improves MAE by **11.4% over official** and **7.0% over bide+**. P90 improves 12.4% over official and 6.4% over bide+.

By time ahead of the arrival (`h = A − made`, the scoreboard's buckets, minutes, (lo, hi]):

| band | events | official | bide | bide+ | challenger | vs official | vs bide+ |
|---|---|---|---|---|---|---|---|
| 0–2 | 154,453 | 23.6 | 31.1 | 23.7 | 20.6 | 12.7% | 13.0% |
| 2–5 | 231,999 | 41.5 | 47.5 | 42.2 | 38.4 | 7.4% | 9.0% |
| 5–10 | 386,491 | 59.6 | 64.0 | 60.1 | 55.7 | 6.5% | 7.2% |
| 10–15 | 386,883 | 75.6 | 79.2 | 75.0 | 70.6 | 6.6% | 5.8% |
| 15–20 | 387,059 | 87.3 | 90.7 | 86.2 | 80.8 | 7.5% | 6.3% |
| 20–30 | 773,413 | 98.9 | 102.8 | 88.6 | 82.2 | 16.9% | 7.2% |

(MAE in seconds. P90 per band is in `ml/out/results.json`.)

**Checks.** On 12-19 the Go scorer, `bidectl score -date 2026-12-19 -params <12-18 fitted>`, gives official 75.8 and bide+ 72.2, the same as the exported rows. Event count and per-band MAEs match too. Parity with bide's JavaScript scorer (`parity/run.sh data 2026-12-17`): "identical: all 806 fields match". `go test ./...` passes.

## Data and split

- Local recordings in `data/` (gitignored): 2026-12-17 (2,315,584 events, Mac-sleep gaps), 2026-12-18 (1,421,816 events, gappier), 2026-12-19 (2,320,298 events, no gap over 10 min).
- Rows are exactly the events `score.Day` scores (the export shares `build()` with it). Ground truth is the scorer's observed arrival A, itself a midpoint estimate good to ±45 s.
- **Time split only.** Fit on 12-17, early-stop on 12-18 (tree count 196 of at most 300), refit on 12-17 + 12-18 with that count, test on 12-19. No random row splits. The test day is a Saturday and the training days a Thursday and Friday, so the weekend schedule is unseen; `dow` is therefore not a feature.
- **Fair bide+.** The 12-19 baselines use the params fitted on 12-18 (`params.fitted` from `bidectl score -date 2026-12-18`). The 12-18 rows use the params fitted on 12-17 and the 12-17 rows use bide's defaults, which are what bide would have used. The `bide` feature therefore comes from slightly different parameters on each day.

## Target and model

- Target: `A − (official + off)`, the correction to BC Transit's own prediction. A model that learns nothing returns the official prediction, so it starts from a strong baseline and spends its trees on corrections. `A − made` scored 67.22 against 67.15, so the choice barely matters.
- LightGBM, objective L1 (the metric is MAE), 196 trees, at most 63 leaves, learning rate 0.08, min 500 rows per leaf. Small enough for a 512 MB Lambda: the dump_model JSON is 4.7 MB, 735 KB gzipped.

## Leakage rules

Documented in code at `internal/score/features.go`. A row is a prediction made at `made`, the feed timestamp of a trip-update snapshot. A feature may use only:

1. vehicle reports whose `known` (the first vehicle snapshot that carried them) ≤ made. Columns `rep_*` and `arr_*`.
2. observed arrivals whose `known` ≤ made. Columns `route_*` (other trips on the same route, last 10 minutes) and `stop_*` (other trips at the same route and stop sequence, last 30 minutes). The row's own trip is excluded.
3. the trip-update snapshot at `made`: its stop list (`stops_before`, `stops_total`), predictions and delays (`official_*`).
4. the timetable (scheduled times, fixed before the day), `seq`, `route`.
5. the calendar: the hour of `made` (`hour_made`).

Not features: `A`, `h`, `hour` (the hour of the arrival), `service_date`, `trip`, `dow`, raw `official`/`sched` (their lead forms are used) and `bide+` (a prediction whose params change per day). `h` is also used to slice the report, never as an input.

One caveat: the timetable lookup for a stop comes from the whole day's trip updates, as bide's own scorer does. A scheduled time is fixed ahead of the day, so this does not carry information about the outcome.

## Feature importance (share of total gain)

route_code 23.3%, official_minus_bide 10.5%, official_lead 10.3%, hour_made 7.5%, arr_delay 7.4%, stops_total 5.2%, stops_before 4.6%, official_delay 3.8%, bide_lead 3.4%, rep_delay 3.3%, rep_seqgap 2.7%, route_delay_mean10 2.7%, stop_delay_mean30 2.1%, seq 2.1%, rep_n 2.1%, arr_stale 1.7%, route_n10 1.4%, rep_stale 1.1%, rep_status 1.1%, stop_last_delay 1.0%, route_last_delay 0.8%, sched_lead 0.8%, stop_n30 0.4%, route_last_age 0.3%, stop_last_age 0.2%, has 0.0%.

## Where the gain comes from (ablations, same split, `ml/ablate.py`)

| features | test MAE (s) |
|---|---|
| all | 67.15 |
| schedule-side only (lead, official delay, route, stop seq, stop counts, hour, bide) | 67.93 |
| + vehicle features | 67.15 |
| + route/stop-network features | 67.87 |

Most of the gain over bide+ (72.21) comes from learning per-route and per-lead corrections to the official prediction. Live vehicle features add 0.8 s (1.2%). Features about buses ahead on the route and at the stop add under 0.1 s on top of those. The claim is "a GBM on schedule-side inputs plus a few live features beats bide+ by 7%", not "live network state is the key".

## What didn't work

- Features about the buses ahead on the route and at the stop (`route_*`, `stop_*`) added almost nothing: 67.87 against 67.93 without them. They rank low in gain.
- L2 objective: 68.91. Huber (alpha 60): 67.29. 31 leaves: 67.22. L1 with 63 leaves was best.
- No hyperparameter search beyond these; the only tuning was early stopping on 12-18.

## Limits

- One test day, a Saturday, three days of data in total. The 7% over bide+ is a measurement on that day, not a claim about all days. More days are the next thing to get.
- Local numbers differ a little from bide's public scoreboard (which may use other snapshots); only the local numbers are used here.
- Go inference proof: `internal/gbt` evaluates the dumped model in pure Go. `go test ./internal/gbt` checks 1,000 test-day rows against Python's LightGBM; worst difference 0 (tolerance 1e-9). 
- Go scoring (phase 2): `score.Day` scores the challenger on the same events, with the features from the same code as `bidectl features`. On 2026-12-19 with 12-18's fitted settings it gives challenger MAE 67.1457 against Python's 67.1459 (both 67.1 as Stats rounds it; the 0.0002 s is the tie order of arrivals that were first seen in the same snapshot, which the export now fixes). `BIDE_RECORDED=1 go test ./internal/score` pins it on the recorded day. The model is `internal/challenger/model.json.gz`, written by `train.py`.
- Cost of running it in the scorer (`GOMAXPROCS=1 GOMEMLIMIT=400MiB`, this Mac): 2026-12-17, 13 s and 377 MB peak without it, 34 s and 457 MB with it; 2026-12-19, 11 s and 355 MB without, 31 s and 443 MB with. Live heap peaks at 148 MB without it, 184 MB (12-17) and 171 MB (12-19) with it.

## Reproduce

```sh
go build -o bin/bidectl ./cmd/bidectl
mkdir -p ml/out
for d in 17 18 19; do ./bin/bidectl score -dir data -date 2026-12-$d > ml/out/score-$d.json; done
python3 -c "import json;json.dump(json.load(open('ml/out/score-17.json'))['params']['fitted'],open('ml/out/fitted-17.json','w'))"
python3 -c "import json;json.dump(json.load(open('ml/out/score-18.json'))['params']['fitted'],open('ml/out/fitted-18.json','w'))"
./bin/bidectl features -dir data -date 2026-12-17 -out ml/out/f-17.csv.gz
./bin/bidectl features -dir data -date 2026-12-18 -params "$(cat ml/out/fitted-17.json)" -out ml/out/f-18.csv.gz
./bin/bidectl features -dir data -date 2026-12-19 -params "$(cat ml/out/fitted-18.json)" -out ml/out/f-19.csv.gz
# check against the Go scorer on the test day:
./bin/bidectl score -dir data -date 2026-12-19 -params "$(cat ml/out/fitted-18.json)" | grep -A3 '"official"' | head -5
cd ml && uv sync && uv run python train.py && uv run python ablate.py
cd .. && go test ./... && parity/run.sh data 2026-12-17
```
