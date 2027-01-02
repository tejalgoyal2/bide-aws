# bide-ml phase 2: a model for the live site

Trained on 29 recorded days (2026-12-03 to 12-31) instead of two, tested on 19 of them. The chosen model ships in bide itself as **bide++**; its features, training and tests live in the bide repo (`shared/track.js`, `shared/usual.js`, `shared/learned.js`, `pipeline/train/`). This file records how it was chosen. Phase 1, the first challenger, is below.

## Result: four sealed days, 2026-12-28 to 12-31

Model and tables frozen on 12-27, looked at once after the model was chosen, scored by bide's own nightly scorer on every event (about 10 million).

| mean miss, s | 12-28 | 12-29 | 12-30 | 12-31 (to 18:15) | mean |
|---|---|---|---|---|---|
| BC Transit | 69.7 | 73.3 | 75.0 | 76.8 | 73.7 |
| bide | 70.8 | 77.0 | 78.3 | 81.2 | 76.8 |
| bide+ | 66.0 | 69.6 | 71.1 | 72.7 | 69.9 |
| first challenger, as it is | 62.9 | 66.7 | 67.4 | 69.4 | 66.6 |
| first challenger's features, retrained on 25 days* | 62.3 | 66.8 | 68.1 | 69.9 | 66.8 |
| **bide++** | **58.8** | **61.9** | **62.4** | **63.6** | **61.7** |

11.7% under bide+, 16.3% under BC Transit. Within a minute: 61.8% against 56.6% (bide+) and 54.7% (BC Transit). 90th percentile: 136 s against 153 and 163. *On the one-in-four sample, like everything in the next table; bide++ gets 61.9 on that sample, by separate Python code.

| minutes until the bus came | BC Transit | bide+ | first challenger | bide++ |
|---|---|---|---|---|
| 0-2 | 25.0 | 24.0 | 22.2 | 18.9 |
| 2-5 | 46.0 | 43.6 | 41.7 | 35.4 |
| 5-10 | 64.2 | 61.2 | 59.5 | 51.5 |
| 10-15 | 76.2 | 74.0 | 72.6 | 63.5 |
| 15-20 | 83.7 | 83.1 | 80.6 | 70.8 |
| 20-30 | 90.3 | 82.6 | 76.6 | 77.8 |

It was worse than bide+ on 10 of 248 route-days, all on small routes (70, 21N, 55, 26A, 63, 35, 85).

## The scoreboard's blind spot

The scoreboard's events are buses that **came within 30 minutes**. For a bus BC Transit shows 25 or more minutes away, that keeps the early ones and drops the late ones, so a model fitted on those events learns to say "early" far out. bide+ and the first challenger both do. Judged on every prediction by the lead BC Transit showed, which nothing later selects (sealed days):

| lead shown | BC Transit | bide+ | retrained first challenger | bide++ |
|---|---|---|---|---|
| up to 30 min | 77.2 | 75.3 | 68.8 | 64.5 |
| 30 to 75 min | 97.6 | **217.4** | 92.9 | 86.9 |

The departures board shows buses up to 75 minutes out, so bide+ was telling riders that distant buses come minutes too early. bide++ is trained on rows chosen by the lead shown (up to 75 minutes), whenever the bus then came. That costs it on the scoreboard (the same model trained on the scoreboard's own events gets 63.8 against 67.5 in development, and the first challenger beats it in the 20-30 band), but that other model misses by 240 s beyond 30 minutes. Right for riders beats right for the scoreboard. A scoreboard that picks events by lead shown would be fairer to everyone.

## What was tried (development: 15 days, 12-13 to 12-27)

Rolling origin: four blocks (12-13 to 16, 17 to 20, 21 to 23, 24 to 27), each tested by a model trained on all the days before it. Same rows for every model, one scored event in four. Baselines use the settings they really had each day. Mean of the 15 daily means, scoreboard's events; "shown" is every prediction 10-20 minutes ahead by lead shown.

| model | miss, s | shown 10-20 |
|---|---|---|
| BC Transit | 78.1 | 91.9 |
| bide+ | 74.0 | 88.1 |
| BC Transit plus its usual miss at the stop (no learning beyond averages) | 82.0 | 90.2 |
| lateness now plus how much later buses usually get (segment times) | 79.9 | 88.6 |
| LightGBM, first challenger's features | 71.5 | 81.6 |
| neural net (3 layers, route embedding) | 69.3 | 79.0 |
| XGBoost, all features | 68.1 | 77.6 |
| LightGBM, 100 trees of 31 leaves | 68.0 | |
| **LightGBM, 200 trees of 63 leaves (chosen)** | **67.5** | **77.3** |
| CatBoost, 600 trees of depth 8 | 67.4 | 77.1 |
| LightGBM + neural net, averaged | 67.2 | 76.8 |
| LightGBM, 300 trees of 127 leaves | 67.1 | 76.8 |
| LightGBM + CatBoost + neural net, averaged | 66.9 | |
| the chosen one trained only on the scoreboard's events | 63.8 | 76.9 |

The best three beat the chosen one by 0.6 s at most while days differ by 15 s, for three times the size or three kinds of model to run live. The simple one won. CatBoost and the net had no tuning beyond one sensible setting each; L2, Huber, quantile models and a 255-leaf forest were not tried on these rows (phase 1 found L1 best).

Left out of the chosen model, one group at a time:

| without | miss, s |
|---|---|
| nothing | 67.5 |
| the same bus's trip before (`blk_*`) | 68.1 |
| the bus's own reports | 68.2 |
| what is usual at the stop | 68.7 |
| the buses ahead, the route, the city | 68.8 |

The last matters most on odd days: on 12-25 it is the difference between 72.7 and 65.8.

What is new against the first challenger: the third part of a trip id is the block, so the same bus's lateness on its trip before is known (99% of consecutive trips in a block had the same vehicle); how much later the last three buses got between here and there; which way BC Transit's prediction moved in five minutes; speed and crowding; and a table of usual lateness per route, stop and two-hour slot. Trip ids are replaced every few weeks, so the table is keyed by route, stop number and last stop number.

## Checks

- **No looking ahead.** Adding 3.5 more hours of recordings after a moment changed none of the 322,166 rows before it.
- **Age.** On an earlier version of the rows (scoreboard events only): table refreshed nightly 62.7, frozen when training ended 62.9, 8 days older 63.5. Trained once on ten days and left alone for the next 15: 64.8 against bide+'s 74.0. So: retrain about monthly, no nightly machinery.
- **Between BC Transit's updates.** The scorer asks at the moment of each update; the site up to a minute later. On 12-26, 0, 30 and 55 s later: bide++ 62.2, 62.8, 63.3; bide+ 67.6, 68.4, 68.9; BC Transit 72.7, 73.8, 74.7.
- **No buses in the feed.** With every bus report hidden for a day, bide++ misses by 113 s against BC Transit's 73. It is already behind two to three minutes into a silence, so after two minutes without a report from any bus, bide+ answers instead, live and in the scorer. One quiet bus is fine: bide++ still does better there.

## Limits

- One month, December, with a holiday week in it. Nothing here says how it does in summer or after a big timetable change.
- Backtests. The live record starts with the first day that begins after the model was built.

## Reproduce

```sh
# in the bide repo: recordings -> rows -> shared/learned.bin (see its README)
npm run retrain -- --dir ../bide-data
# here: the comparison. Its libraries have no wheels for this project's Python, so it has its own environment.
cd ml/lab && uv venv -p 3.12 .venv && uv pip install -p .venv/bin/python lightgbm==4.7.0 xgboost==3.5.0 catboost==1.2.10 torch==2.16.0 numpy
.venv/bin/python lab.py            # baselines
.venv/bin/python gbm.py all near-only first-challenger no-usual no-block no-ahead no-vehicle small 127x300
.venv/bin/python others.py history xgb cat mlp && .venv/bin/python others.py blend all neural-net
.venv/bin/python final.py          # the sealed days
# in bide, the headline: train with --to 2026-12-27, then
#   node pipeline/score.mjs --date 2026-12-28 --backtest
# the first challenger as it is:
#   bin/bidectl score -dir ../bide-data -date 2026-12-28 -params "$(that day's params.used)"
```

---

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
