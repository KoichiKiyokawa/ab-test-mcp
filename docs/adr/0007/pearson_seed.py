# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
import sys

sys.dont_write_bytecode = True
import numpy as np
from scipy.stats import chi2, chi2_contingency
import audit

audit.rng = np.random.default_rng(76010)
rng = np.random.default_rng(76011)
rows = []
for n in [50, 500]:
    plans = audit.assignments(n)
    for name, q in [
        ("none", [0.5] * 4),
        ("weak", [0.15, 0.15, 0.25, 0.25]),
        ("strong", [0.1, 0.1, 0.9, 0.9]),
    ]:
        for effect in [0, 0.05]:
            for method, g in zip(["random", "SF-H", "SF-X"], plans):
                m = g.sum(-1)
                k = rng.binomial(g, np.array(q) + np.array([0, effect])[:, None]).sum(
                    -1
                )
                pooled = k.sum(1) / (2 * n)
                se = np.sqrt(pooled * (1 - pooled) * (1 / m).sum(1))
                d = np.diff(k / m, axis=1).ravel()
                stat = np.divide(d * d, se * se, out=np.zeros_like(d), where=se > 0)
                for i in range(3):
                    ref = chi2_contingency(
                        np.column_stack([k[i], m[i] - k[i]]), correction=False
                    )
                    assert abs(ref.statistic - stat[i]) < 1e-10
                rows.append(
                    dict(
                        n=n,
                        case=name,
                        effect=effect,
                        method=method,
                        sd=d.std(ddof=1),
                        rms_se=np.sqrt(np.mean(se**2)),
                        reject=(chi2.sf(stat, 1) <= 0.05).mean(),
                        undefined=(se == 0).mean(),
                    )
                )
audit.save("pearson_seed.csv", rows)
