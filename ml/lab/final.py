"""The sealed days, Dec 28-31, looked at once, after the model was chosen.
bide's own scorer gives the headline on every event; this adds the retrained
first challenger and the view by lead shown, on the exported rows."""
import lab as L, gbm
for k in ("official", "bide", "bide+"):
    L.report("final:" + k, {d: L.baselines(L.load(d)[1])[k] for a, b in L.FINAL for d in L.days(a, b)}, L.FINAL)
for k in ("first-challenger", "all"):
    err = {}
    mod, cols = gbm.fit(k, L.before(L.FINAL[0][0]))
    for d in L.days(*L.FINAL[0]):
        X, m = L.load(d); err[d] = L.errors(mod.predict(X[:, cols], num_threads=6), m)
    L.report("final:" + k, err, L.FINAL)
