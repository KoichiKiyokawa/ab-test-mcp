# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Sharp null, fixed horizon, 999 draws plus the observed assignment."""

import sys

sys.dont_write_bytecode = True
import numpy as np
from scipy.stats import hypergeom
import audit

rng = np.random.default_rng(20261223)
audit.rng = np.random.default_rng(20261224)
audit.R = 20000
B = 1000
rows = []


def allocation(n, g):
    if g is None:
        return rng.permuted(np.tile(np.arange(2 * n) < n, (B, 1)), axis=1).astype(float)
    pop = np.array([4, 1, 1, 4]) * n // 5
    return np.column_stack(
        [
            rng.permuted(np.arange(size) < g[:, 0, j, None], axis=1)
            for j, size in enumerate(pop)
        ]
    ).astype(float)


def run(n, sf):
    x = (np.arange(2 * n) >= n) * 1.0
    tests = ["Welch+CUPED", "FRT+CUPED", "FRT-raw"]
    if sf is None:
        tests.append("Fisher")
    counts = {}
    for i in range(0, audit.R, B):
        z = allocation(n, None if sf is None else sf[i : i + B])
        m = z.sum(1)[:, None]
        l = 2 * n - m
        a = (z @ x)[:, None]
        b = n - a
        xx = a * (1 - a / m) + b * (1 - b / l)
        for low, high, delta in [
            (0.5, 0.5, 0),
            (0.5, 0.5, 0.15),
            (0.1, 0.9, 0),
            (0.1, 0.9, 0.05),
            (0.05, 0.15, 0),
            (0.05, 0.15, 0.05),
        ]:
            y = (rng.random(z.shape) < (low + (high - low) * x + delta * z)).astype(
                float
            )
            k = z @ y.T
            j = y.sum(1) - k
            # Exact within-arm pooled slope refitted on every assignment.
            xy = y @ x - k * (a / m) - j * (b / l)
            theta = np.divide(xy, xx, out=np.zeros_like(xy), where=xx > 0)
            raw = k / m - j / l
            adj = raw - theta * (a / m - b / l)

            def frt(d):
                s = abs(d)
                return (s >= s.diagonal()[None, :] - 1e-12).mean(0)

            p = {"FRT+CUPED": frt(adj), "FRT-raw": frt(raw)}
            v = []
            for arm in [z, 1 - z]:
                size = arm.sum(1)
                residual = y - theta.diagonal()[:, None] * x
                mu = (arm * residual).sum(1) / size
                ss = (arm * (residual - mu[:, None]) ** 2).sum(1)
                ss[ss < 1e-20] = 0
                v.append(ss / (size * (size - 1)))
            p["Welch+CUPED"] = audit.welch(
                adj.diagonal(), np.column_stack(v), np.column_stack([m, l])
            )[0]
            if sf is None:
                p["Fisher"] = np.minimum(
                    1,
                    2
                    * hypergeom.cdf(
                        np.minimum(k.diagonal(), j.diagonal()), 2 * n, y.sum(1), n
                    ),
                )
                assert np.all((p["Fisher"] <= 0.05) == (p["Fisher"] < 0.050000000001))
            for test in tests:
                counts.setdefault((low, high, delta, test), []).append(
                    (p[test] <= 0.05).mean()
                )
    for (low, high, delta, test), r in counts.items():
        rows.append(
            dict(
                n=n,
                design="random" if sf is None else "SF-X",
                low=low,
                high=high,
                delta=delta,
                test=test,
                reject=np.mean(r),
                block_se=np.std(r, ddof=1) / np.sqrt(len(r)),
            )
        )


for n in [10, 30, 50, 100]:
    run(n, None)
    if n >= 30:
        run(n, audit.assignments(n)[2])
    audit.save("randomization.csv", rows)
