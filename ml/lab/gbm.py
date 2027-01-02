"""LightGBM variants over the development blocks. usage: gbm.py name [name...]"""
import sys, time
import numpy as np, lightgbm as lgb
import lab as L
# The features of bide-aws's first challenger, as bide's code has them.
OLD = ["route","seq","official_lead","official_delay","sched_lead","bide_lead","official_minus_bide","has","clock","stops_before","stops_left","arr_stale","arr_delay","rep_stale","rep_gap","rep_status","rep_delay","route_delay","stop_delay","stop_age"]
no = lambda *p: [f for f in L.ALL if not f.startswith(p)]
base = dict(objective="l1", learning_rate=0.08, num_leaves=63, min_data_in_leaf=500, feature_fraction=0.8, bagging_fraction=0.7, bagging_freq=1, lambda_l2=10, max_bin=255, verbose=-1, num_threads=6, seed=7)
V = {
 "all": {},
 "first-challenger": dict(f=OLD),
 "no-usual": dict(f=no("usual_")),
 "no-block": dict(f=no("blk_")),
 "no-ahead": dict(f=no("lead_growth", "stop_", "route_", "net_")),
 "no-vehicle": dict(f=no("rep_", "speed", "occ", "arr_", "live_", "own_")),
 "near-only": dict(near=True),
 "small": dict(rounds=100, p=dict(num_leaves=31, learning_rate=0.15)),
 "127x300": dict(rounds=300, p=dict(num_leaves=127, learning_rate=0.06)),
}
def fit(name, tr):
    v = V[name]; f = v.get("f", L.ALL)
    X, m = L.table(tr, 3, [L.F[n] for n in f], v.get("near", False))
    ds = lgb.Dataset(X, L.target(m), feature_name=f); ds.construct(); del X, m
    return lgb.train({**base, **v.get("p", {})}, ds, v.get("rounds", 200)), [L.F[n] for n in f]
def run(name, blocks):
    err, t = {}, time.time()
    for a, b in blocks:
        mod, cols = fit(name, L.before(a))
        for d in L.days(a, b):
            X, m = L.load(d); err[d] = L.errors(mod.predict(X[:, cols], num_threads=6), m)
    L.report(name, err, blocks, f" ({time.time() - t:.0f}s)")
    return mod
if __name__ == "__main__":
    for name in sys.argv[1:]: run(name, L.DEV)
