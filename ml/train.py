"""Train and evaluate the bide-ml challenger. Time split only:
fit on 2026-12-17, early-stop on 2026-12-18 to pick the tree count, refit on
both days, test on 2026-12-19 (the one gap-free day). See RESULTS.md."""
import json, sys
import numpy as np, polars as pl, lightgbm as lgb

OUT = "out"
LEAD_EDGES = [120, 300, 600, 900, 1200, float("inf")]  # model.LeadBands

# Columns that are features. All are leakage-free at `made` (see the comment on
# score.Features in internal/score/features.go). Not used: A, h, hour (target
# side), service_date, trip, raw official/sched (their lead forms are used),
# bideplus (a prediction whose params differ per day), dow (the test day is the
# only Saturday).
FEATURES = [
    "route_code", "seq", "official_lead", "official_delay", "sched_lead", "bide_lead",
    "official_minus_bide", "has", "hour_made", "stops_before", "stops_total",
    "arr_stale", "arr_delay", "rep_n", "rep_stale", "rep_seqgap", "rep_status", "rep_delay",
    "route_delay_mean10", "route_n10", "route_last_delay", "route_last_age",
    "stop_delay_mean30", "stop_n30", "stop_last_delay", "stop_last_age",
]

def load(d):
    df = pl.read_csv(f"{OUT}/f-{d}.csv.gz", infer_schema=False)  # all text, then cast
    keep = {"service_date", "route", "trip"}
    return df.with_columns([pl.col(c).cast(pl.Float64) for c in df.columns if c not in keep])

def prep(df, routes):
    return df.with_columns(
        pl.col("route").replace_strict(routes, default=None, return_dtype=pl.Int32).alias("route_code"),
        (pl.col("bide") - pl.col("made")).alias("bide_lead"),
        (pl.col("official") + pl.col("off")).alias("official_adj"),
    ).with_columns((pl.col("A") - pl.col("official_adj")).alias("y"))

def xy(df):
    return df.select(FEATURES).to_numpy().astype(np.float32), df["y"].to_numpy()

def stats(err):
    a = np.abs(err)
    return dict(n=int(len(a)), mae=float(a.mean()), p90=float(np.sort(a)[int(len(a) * 0.9)]))

def main():
    d17, d18, d19 = load("17"), load("18"), load("19")
    routes = {r: i for i, r in enumerate(sorted(d17["route"].unique().to_list()))}
    d17, d18, d19 = prep(d17, routes), prep(d18, routes), prep(d19, routes)
    X17, y17 = xy(d17); X18, y18 = xy(d18); X19, y19 = xy(d19)
    params = dict(objective="l1", learning_rate=0.08, num_leaves=63, min_data_in_leaf=500,
                  feature_fraction=0.8, bagging_fraction=0.7, bagging_freq=1, lambda_l2=10,
                  max_bin=127, verbose=-1, num_threads=8, seed=7)
    cat = ["route_code"]
    m1 = lgb.train(params, lgb.Dataset(X17, y17, feature_name=FEATURES, categorical_feature=cat),
                   num_boost_round=300, valid_sets=[lgb.Dataset(X18, y18, feature_name=FEATURES, categorical_feature=cat)],
                   callbacks=[lgb.early_stopping(30), lgb.log_evaluation(25)])
    best = m1.best_iteration
    print("best iteration on 12-18:", best)
    X = np.vstack([X17, X18]); y = np.concatenate([y17, y18])
    m = lgb.train(params, lgb.Dataset(X, y, feature_name=FEATURES, categorical_feature=cat), num_boost_round=best)
    m.save_model(f"{OUT}/model.txt")
    import gzip
    # The Lambda embeds this file; bide_ml carries what Go needs to run it.
    dump = m.dump_model()
    dump["bide_ml"] = {"routes": sorted(routes, key=routes.get), "trained": ["2026-12-17", "2026-12-18"]}
    with open("../internal/challenger/model.json.gz", "wb") as raw:
        with gzip.GzipFile(fileobj=raw, mode="wb", mtime=0, compresslevel=9) as f:
            f.write(json.dumps(dump).encode())
    pred = m.predict(X19)

    A = d19["A"].to_numpy()
    cand = {
        "official": d19["official"].to_numpy() - A,
        "bide": d19["bide"].to_numpy() - A,
        "bide+": d19["bideplus"].to_numpy() - A,
        "challenger": (d19["official_adj"].to_numpy() + pred) - A,
    }
    # Bands by the true time ahead of the arrival (h = A - made), (lo, hi] in minutes,
    # exactly the scoreboard's buckets. This is only for slicing the report.
    band = np.digitize(d19["h"].to_numpy(), LEAD_EDGES[:-1], right=True)
    res = {"overall": {k: stats(v) for k, v in cand.items()}, "bands": []}
    for b in range(6):
        mk = band == b
        res["bands"].append({"band": b, "lo": ([0]+LEAD_EDGES)[b]//60, "hi": [2, 5, 10, 15, 20, 30][b],
                             **{k: stats(v[mk]) for k, v in cand.items()}})
    imp = sorted(zip(FEATURES, m.feature_importance("gain")), key=lambda t: -t[1])
    tot = sum(g for _, g in imp)
    res["importance"] = [(f, float(g / tot)) for f, g in imp]
    res["best_iteration"] = int(best)
    res["trees"] = int(m.num_trees())
    json.dump(res, open(f"{OUT}/results.json", "w"), indent=1)
    # Rows for the Go inference test.
    rng = np.random.default_rng(0)
    idx = np.sort(rng.choice(len(X19), 1000, replace=False))
    with gzip.open("../internal/gbt/testdata/check.json.gz", "wt") as f:
        json.dump({"features": FEATURES, "X": [[None if np.isnan(v) else float(v) for v in r] for r in X19[idx].astype(np.float64)],
                   "pred": [float(p) for p in m.predict(X19[idx].astype(np.float64))]}, f)
    for k, s in res["overall"].items():
        print(f"{k:11s} MAE {s['mae']:.2f}  P90 {s['p90']:.1f}  n={s['n']}")

if __name__ == "__main__":
    main()
