# Parity: the Go scorer against bide's JavaScript scorer

`reference/` holds bide's scorer exactly as it runs in production (copied from
github.com/tejalgoyal2/bide at commit b814604, unmodified). `run.sh` scores one
service day from the same snapshot files with both, and `compare.mjs` reports
every field of the scoreboard that differs. `generated` (a timestamp) is the
only field ignored.

    ./parity/run.sh data 2026-12-17 '{"rho":0.95,"gamma":0.5,"beta":0,"c":0}'

The JavaScript scorer reads snapshots over HTTP from bide's Worker; here
`bidectl serve` answers the same two endpoints from local files.
