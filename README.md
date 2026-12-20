# bide-aws

**bide's transit recorder and nightly scoreboard, rebuilt serverless on AWS, in Go.**

[bide](https://github.com/tejalgoyal2/bide) records every bus position and every arrival prediction BC Transit publishes for Victoria, BC. Each night it scores those predictions against when the buses really arrived, next to bide's own model. bide runs on Cloudflare. bide-aws is the same system on AWS, built to answer one question honestly: can it be rebuilt on a different cloud, in a different language, and produce **the same scoreboard**?

It runs alongside the Cloudflare version, and the two check each other.

```
BC Transit GTFS-Realtime (public)
        │  every 10 s (vehicles), every 60 s (predictions)
        ▼
EventBridge Scheduler ──1/min──► Lambda: ingest (Go) ──PutItem──► DynamoDB
                                                                  │  pk vp#<day> / tu#<day>, sk feed ts
EventBridge Scheduler ──4 am──► Lambda: score (Go) ◄──Query──────┤  TTL 30 days
                                         └──PutItem (day summary)─┤
Lambda function URL ──► Lambda: api (Go) ◄──Query─────────────────┘
        GET /api/scores · /api/live · /api/health

CloudWatch (EMF metrics, 7 alarms, dashboard) ──► SNS ──► email
Terraform (S3 state) · GitHub Actions: test → build → staging → approval → prod (OIDC)
```

## What's in it

| Part | What it does | Why this, not something else |
|---|---|---|
| `cmd/ingest` | Polls the vehicle feed six times a minute and trip updates once. Stores each new snapshot gzipped. | EventBridge can't fire faster than once a minute, so one invocation polls six times. A server would sit idle 99% of the time. |
| `cmd/score` | At 4 am Victoria time, scores yesterday's service day. | A port of bide's scorer, checked against it field by field (see *Parity*). |
| `cmd/api` | A public read API on a Lambda function URL. | No auth, request mapping or usage plans needed, so API Gateway would add cost and nothing else. |
| `internal/store` | One DynamoDB table. | Every read is a key lookup or a key range: "service day D's snapshots in time order" is one Query. TTL expires old data for free. |
| `infra/` | Terraform: a one-time bootstrap, plus one module for both staging and prod. | Staging is a full copy of prod with its schedules off. |
| `.github/workflows` | Test → build once → staging (apply + smoke test) → manual approval → prod. | Each environment assumes its own AWS role through OIDC. No AWS keys are stored anywhere. |

## Parity: the same scoreboard from two codebases

The Go scorer is checked against bide's production JavaScript scorer (vendored unmodified in `parity/reference`) in two ways:

- **Golden tests**, in CI on every push. Node runs bide's JavaScript on fixed inputs, and Go must return exactly the same results:
  - JavaScript-style rounding on 314 numbers
  - service-day boundaries across the clock changes, including BC's move to permanent UTC−7 on 1 Nov 2026
  - 400 model predictions
  - the parameter blending
  - the protobuf decoders, which must reproduce bide's stored trip-update format byte for byte
- **Whole-day parity:** `make parity DATE=…` scores one recorded day with both scorers and compares every field of the scoreboard.

Two traps had to be handled:
- **JavaScript's rounding rules.** `Math.round` rounds halves up, and `toFixed` rounds exact ties away from zero. Go does neither by default, so `internal/jsnum` reproduces both.
- **Fused multiply-add on arm64.** On arm64 (Graviton, Apple silicon) the Go compiler may turn `a*b + c` into one fused instruction that rounds once, where JavaScript rounds twice. A golden test caught it: `Math.round(0.95 * 10)` gave 9 instead of 10, after inlining fused the multiply into the subtraction. Every product that feeds a sum is now written as `float64(a*b)`, which the Go spec says forces separate rounding.

## bide-ml: a gradient-boosted challenger

An experiment on whether a LightGBM model can beat bide+. Test day 2026-12-19, 2,320,298 events, mean absolute error in seconds, all four scored on the same events:

| predictor | MAE | P90 abs error |
|---|---|---|
| BC Transit official | 75.80 | 168.0 |
| bide | 80.08 | 174.5 |
| bide+ (settings fitted on 12-18) | 72.21 | 157.3 |
| challenger | 67.15 | 147.2 |

That is 11.4% better than official and 7.0% better than bide+. Method, leakage rules and ablations are in [ml/RESULTS.md](ml/RESULTS.md).

Caveats:

- It was trained on two days (12-17, 12-18) and tested on one (12-19, a Saturday). One day is not a claim about all days.
- Most of the gain is learned per-route and per-lead corrections to the official prediction. Live vehicle features add about 0.8 s, and features about the buses ahead add under 0.1 s (see the ablation in RESULTS.md).
- The nightly score Lambda now runs the challenger as a shadow predictor, on the same events as the others, so it gets judged on a new day every night. The summary's `challenger` field holds its MAE overall, per bucket and per lead band beside bide+, and `ChallengerMAE` is the ninth custom metric. It changes nothing the scoreboard shows.
- Nothing promotes it automatically. Whether it replaces bide+ is a decision made by reading the nightly numbers.

The model is embedded in the binary (`internal/challenger`), computed with a pure-Go evaluator (`internal/gbt`) that matches Python's LightGBM, and fed by the same code that writes `bidectl features`. `bidectl score -model none` scores without it, which is what `parity/run.sh` does.

## Staying at $0

Everything is sized to the AWS always-free tier, and two budgets watch it (see `infra/bootstrap/budgets.tf`):

| Resource | Use | Always-free limit |
|---|---|---|
| Lambda compute | ingest ≈ 0.125 GB × ~52 s × 43,200 runs ≈ 281k GB-s/month, plus scoring ≈ 0.5 GB × ~10 min × 30 ≈ 9k | 400k GB-s |
| Lambda requests | ≈ 44k/month | 1M |
| DynamoDB | 22 read and 22 write units provisioned (prod 20, staging 2); about 2 GB stored | 25 RCU, 25 WCU, 25 GB |
| CloudWatch | 8 custom metrics, 7 alarms, 1 dashboard | 10, 10, 3 |
| EventBridge Scheduler | ≈ 44k invocations/month | 14M |

The scorer runs in 512 MB, the most this account's functions may use. A day holds about three million scored predictions, so it stores what one trip's predictions in one snapshot share once, re-reads each trip-update snapshot instead of keeping it expanded, and keeps snapshots gzipped until it reads them. On the same data that cut peak memory from 608 MB to 113 MB with byte-identical output.

On-demand DynamoDB would have been simpler, but the always-free tier covers only provisioned capacity. So the nightly read of a whole day (about 9k read units) is throttled to 20 units a second on purpose, and the scorer retries with backoff until it's done.

- `zero-spend` budget: alerts on the first cent actually billed.
- `gross-spend` budget: counts usage before credits. Anything outside the free tier shows up there long before it costs money.

## Run it locally

```bash
make test                 # unit and golden tests
make integration          # DynamoDB Local in Docker, via Testcontainers
go run ./cmd/bidectl record -dir data             # record the live feeds to files
make parity DATE=2026-12-17                       # score a recorded day with both scorers
```

## Deploying

See [docs/SETUP.md](docs/SETUP.md) for the one-time bootstrap: budgets first, then the state bucket, the GitHub OIDC provider and the deploy roles. After that, every push to `main` deploys.

The data is BC Transit's [open data](https://www.bctransit.com/open-data), used under its terms of use.
