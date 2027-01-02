"""Different kinds of model on the same blocks and rows as gbm.py.
usage: others.py history|xgb|cat|mlp ..."""
import sys, time, json
import numpy as np
import lab as L

report = L.report

def history():
    """No learning beyond averages: BC Transit plus its usual miss at this stop,
    and the bus's lateness now plus how much later buses usually get to here."""
    r1, r2 = {}, {}
    for a, b in L.DEV:
        for d in L.days(a, b):
            X, m = L.load(d); x = lambda n: X[:, L.F[n]]
            r1[d] = L.errors(np.nan_to_num(x("usual_miss")), m)
            g = x("arr_delay") + x("usual_growth") - x("official_delay")
            r2[d] = L.errors(np.where(np.isnan(g), np.nan_to_num(x("usual_miss")), g), m)
    report("usual-miss", r1); report("segment-times", r2)

def xgb():
    import xgboost as xg
    res = {}
    for a, b in L.DEV:
        X, m = L.table(L.before(a), 3); d = xg.QuantileDMatrix(X, L.target(m), max_bin=256); del X
        mod = xg.train(dict(objective="reg:absoluteerror", tree_method="hist", max_leaves=63, grow_policy="lossguide", max_depth=0, eta=0.08, subsample=0.7, colsample_bytree=0.8, min_child_weight=300, reg_lambda=10, nthread=6, max_bin=256), d, 200)
        for x in L.days(a, b):
            X, m = L.load(x); res[x] = L.errors(mod.inplace_predict(X), m)
    report("xgboost", res)

def cat():
    import catboost as cb
    res = {}
    for a, b in L.DEV:
        X, m = L.table(L.before(a), 3)
        mod = cb.CatBoostRegressor(loss_function="MAE", iterations=600, depth=8, learning_rate=0.12, thread_count=6, verbose=0, allow_writing_files=False).fit(X, L.target(m)); del X
        for x in L.days(a, b):
            X, m = L.load(x); res[x] = L.errors(mod.predict(X), m)
    report("catboost", res)

def mlp():
    import torch, torch.nn as nn
    torch.set_num_threads(6); torch.manual_seed(7)
    res = {}; ri = L.F["route"]
    class Net(nn.Module):
        def __init__(s, n):
            super().__init__(); s.emb = nn.Embedding(72, 12)
            s.f = nn.Sequential(nn.Linear(2 * n + 12, 256), nn.SiLU(), nn.Linear(256, 256), nn.SiLU(), nn.Linear(256, 128), nn.SiLU(), nn.Linear(128, 1))
        def forward(s, x, r): return s.f(torch.cat([x, s.emb(r)], 1))[:, 0]
    sq = lambda X: np.sign(X) * np.log1p(np.abs(X) / 30)
    for a, b in L.DEV:
        X, m = L.table(L.before(a), 3); r = np.nan_to_num(X[:, ri], nan=71).astype("i8"); X = sq(X)
        mu, sd = np.nanmean(X, 0), np.nanstd(X, 0) + 1e-3
        enc = lambda X: torch.from_numpy(np.hstack([np.nan_to_num((X - mu) / sd), np.isnan(X)]).astype("f4"))
        T = enc(X); R = torch.from_numpy(r); Y = torch.from_numpy((np.clip(L.target(m), -1200, 1200) / 60).astype("f4")); del X
        net = Net(T.shape[1] // 2); bs, ep = 4096, 4; steps = ep * (len(Y) // bs)
        opt = torch.optim.AdamW(net.parameters(), 2e-3, weight_decay=1e-4); sch = torch.optim.lr_scheduler.OneCycleLR(opt, 3e-3, total_steps=steps + 1)
        for _ in range(ep):
            p = torch.randperm(len(Y))
            for i in range(len(Y) // bs):
                j = p[i * bs:(i + 1) * bs]; loss = (net(T[j], R[j]) - Y[j]).abs().mean()
                opt.zero_grad(); loss.backward(); opt.step(); sch.step()
        del T
        for x in L.days(a, b):
            X, m = L.load(x); r = np.nan_to_num(X[:, ri], nan=71).astype("i8")
            with torch.no_grad(): res[x] = L.errors(torch.cat([net(t, q) for t, q in zip(enc(sq(X)).split(65536), torch.from_numpy(r).split(65536))]).numpy() * 60, m)
    report("neural-net", res)

def blend(*names):
    res = {d: np.mean([np.load(f"{L.PRED}/{n}.{d}.npy") for n in names], 0) for a, b in L.DEV for d in L.days(a, b)}
    report("blend:" + "+".join(names), res)

if __name__ == "__main__":
    if sys.argv[1] == "blend": blend(*sys.argv[2:])
    else:
        for n in sys.argv[1:]: t = time.time(); globals()[n](); print(f"   {time.time() - t:.0f}s")
