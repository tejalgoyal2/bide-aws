"""Ablations and alternatives on the same split as train.py (fit 12-17 +
12-18 with the tree count fixed from train.py, test 12-19). Prints MAE."""
import json, numpy as np, polars as pl, lightgbm as lgb
import train as T

d = {k: T.load(k) for k in ("17", "18", "19")}
routes = {r: i for i, r in enumerate(sorted(d["17"]["route"].unique().to_list()))}
d = {k: T.prep(v, routes) for k, v in d.items()}
fit = pl.concat([d["17"], d["18"]]); test = d["19"]
best = json.load(open("out/results.json"))["best_iteration"]
base = dict(objective="l1", learning_rate=0.08, num_leaves=63, min_data_in_leaf=500, feature_fraction=0.8,
            bagging_fraction=0.7, bagging_freq=1, lambda_l2=10, max_bin=127, verbose=-1, num_threads=8, seed=7)
A = test["A"].to_numpy(); offi = test["official_adj"].to_numpy()

def run(name, feats, target="resid", **over):
    p = {**base, **over}
    y = fit["y"].to_numpy() if target == "resid" else (fit["A"] - fit["made"]).to_numpy()
    cat = ["route_code"] if "route_code" in feats else []
    m = lgb.train(p, lgb.Dataset(fit.select(feats).to_numpy().astype(np.float32), y, feature_name=feats, categorical_feature=cat), best)
    pr = m.predict(test.select(feats).to_numpy().astype(np.float32))
    pred = offi + pr if target == "resid" else test["made"].to_numpy() + pr
    print(f"{name:34s} MAE {np.abs(pred - A).mean():.2f}", flush=True)

F = T.FEATURES
sched_only = ["official_lead", "official_delay", "sched_lead", "bide_lead", "official_minus_bide", "has", "hour_made", "route_code", "seq", "stops_before", "stops_total"]
veh = ["arr_stale", "arr_delay", "rep_n", "rep_stale", "rep_seqgap", "rep_status", "rep_delay"]
net = ["route_delay_mean10", "route_n10", "route_last_delay", "route_last_age", "stop_delay_mean30", "stop_n30", "stop_last_delay", "stop_last_age"]
run("all features (train.py)", F)
run("no vehicle/network (baseline inputs)", sched_only)
run("+ vehicle only", sched_only + veh)
run("+ network only", sched_only + net)
run("all, target A-made", F, target="made")
run("all, L2 objective", F, objective="l2")
run("all, huber", F, objective="huber", alpha=60.0)
run("all, 31 leaves", F, num_leaves=31)
