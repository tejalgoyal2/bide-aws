"""Shared pieces for the model comparison: the exported days, splits, scoring.

Rows come from bide's own scorer code (bide/pipeline/train/export.mjs and
usual.mjs), so every feature is built only from what was known when the
prediction was made. They are chosen by BC Transit's lead (up to 75 minutes),
one in four, or one in sixteen beyond 35 minutes."""
import json, os
import numpy as np

ROWS = os.environ.get("BIDE_ROWS", os.path.expanduser("~/Desktop/Vibin/bide-data/rows"))
PRED = os.environ.get("BIDE_PRED", os.path.expanduser("~/Desktop/Vibin/bide-data/pred"))
DAYS = [f"2026-12-{d:02d}" for d in range(3, 32)]
_j = json.load(open(f"{ROWS}/2026-12-05.json"))
META, BASE = _j["meta"], _j["features"]
USUAL = ["usual_delay", "usual_growth", "usual_miss"]
ALL = BASE + USUAL
M = {n: i for i, n in enumerate(META)}
F = {n: i for i, n in enumerate(ALL)}

# Rolling origin: train on every earlier day, test on the next block.
DEV = [("2026-12-13", "2026-12-16"), ("2026-12-17", "2026-12-20"), ("2026-12-21", "2026-12-23"), ("2026-12-24", "2026-12-27")]
# Looked at once, at the end.
FINAL = [("2026-12-28", "2026-12-31")]
days = lambda a, b: [d for d in DAYS if a <= d <= b]
before = lambda a: [d for d in DAYS if d < a]

def load(d):
    X = np.fromfile(f"{ROWS}/{d}.f32", "f4").reshape(-1, len(BASE))
    u = np.fromfile(f"{ROWS}/{d}.usual.f32", "f4").reshape(-1, 3)
    return np.hstack([X, u]), np.fromfile(f"{ROWS}/{d}.f64", "f8").reshape(-1, len(META))

def target(m):  # the correction to BC Transit's own prediction
    return m[:, M["A"]] - m[:, M["official"]] - m[:, M["off"]]
lead = lambda m: m[:, M["official"]] + m[:, M["off"]] - m[:, M["made"]]
ahead = lambda m: m[:, M["A"]] - m[:, M["made"]]

def table(ds, thin=1, cols=None, near_only=False):
    Xs, ms = [], []
    for d in ds:
        X, m = load(d)
        if near_only: k = ahead(m) <= 1800; X, m = X[k], m[k]
        X, m = X[::thin], m[::thin]
        Xs.append(X if cols is None else X[:, cols]); ms.append(m)
    return np.concatenate(Xs), np.concatenate(ms)

def baselines(m):
    A = m[:, M["A"]]
    return {"official": m[:, M["official"]] - A, "bide": m[:, M["bide"]] - A, "bide+": m[:, M["bidePlus"]] - A}
# Every model's prediction gets the same floor bide's do: never sooner than 15 s from now.
def errors(pred, m):
    return np.maximum(m[:, M["official"]] + m[:, M["off"]] + pred, m[:, M["made"]] + 15) - m[:, M["A"]]

AHEAD = np.array([2, 5, 10, 15, 20]) * 60          # the scoreboard's bands: time until the bus really came
LEAD = np.array([2, 5, 10, 20, 30, 45]) * 60       # the rider's view: the lead BC Transit showed
def score(e, m):
    """The scoreboard's events (bus came within 30 min), undoing the thinning;
    and every prediction by the lead shown, which no later knowledge selects."""
    w = np.where(lead(m) > 2100, 4.0, 1.0); a = np.abs(e); near = ahead(m) <= 1800
    avg = lambda v, k: float((v[k] * w[k]).sum() / w[k].sum())
    b = np.searchsorted(AHEAD, ahead(m)); l = np.searchsorted(LEAD, lead(m))
    return dict(mae=avg(a, near), ahead=[avg(a, near & (b == i)) for i in range(6)],
                lead=[avg(a, l == i) for i in range(7)], bias=[avg(e, l == i) for i in range(7)])

def report(name, err, blocks=DEV, note=""):
    """err: day -> errors on all its rows. Saves them for blends, prints one line."""
    os.makedirs(PRED, exist_ok=True); out = {}
    for a, b in blocks:
        for d in days(a, b):
            m = load(d)[1]; out[d] = score(err[d], m); np.save(f"{PRED}/{name}.{d}.npy", err[d].astype("f4"))
    json.dump(out, open(f"{PRED}/{name}.json", "w"))
    mean = lambda k: np.round(np.mean([x[k] for x in out.values()], 0), 1)
    print(f"{name:16s} {np.mean([x['mae'] for x in out.values()]):6.2f} | " + " ".join(f"{d[-2:]}:{x['mae']:.1f}" for d, x in out.items())
          + f" | ahead {mean('ahead')} | lead {mean('lead')} bias {mean('bias')}{note}", flush=True)

if __name__ == "__main__":
    for k in ("official", "bide", "bide+"):
        report(k, {d: baselines(load(d)[1])[k] for a, b in DEV for d in days(a, b)})
