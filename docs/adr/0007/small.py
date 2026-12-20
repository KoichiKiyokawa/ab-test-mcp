# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Binary Welch sensitivity to arm size, without a production count filter."""

import sys

sys.dont_write_bytecode = True
import numpy as np
from scipy.special import stdtr
import audit

rng = np.random.default_rng(20261221)
R = 100000
rows = []


def run(n, design, m, x):
    for low, high in [(0.5, 0.5), (0.1, 0.9), (0.01, 0.99), (0.05, 0.15), (0.01, 0.03)]:
        for effect in [0, 0.05] if high in (0.9, 0.15) else [0]:
            shift = np.array([0, effect])
            a = rng.binomial(m - x, low + shift)
            b = rng.binomial(x, high + shift)
            y = a + b
            # Within-stratum SSE plus the remaining between-stratum SSE.
            # This avoids cancellation when Y is exactly X.
            u = a / np.maximum(m - x, 1)
            v = b / np.maximum(x, 1)
            w = x * (m - x) / m
            slopes = v - u
            denom = w.sum(1)
            theta = np.divide(
                (w * slopes).sum(1), denom, out=np.zeros_like(denom), where=denom > 0
            )
            for adj in [False, True]:
                t = theta[:, None] if adj else 0.0
                means = (y - t * x) / m
                d = means[:, 1] - means[:, 0]
                ss = a * (1 - u) + b * (1 - v) + w * (slopes - t) ** 2
                p, se, df = audit.welch(d, ss / (m * (m - 1)), m)
                valid = np.isfinite(p)
                with np.errstate(invalid="ignore", divide="ignore"):
                    covered = 2 * stdtr(df, -abs(d - effect) / se) >= 0.05
                reject = p <= 0.05
                gate = ((y >= 10) & (m - y >= 10)).all(1)
                rows.append(
                    dict(
                        n=n,
                        design=design,
                        low=low,
                        high=high,
                        delta=effect,
                        cuped=int(adj),
                        R=len(y),
                        undefined=1 - valid.mean(),
                        reject=reject.mean(),
                        reject_valid=reject[valid].mean(),
                        coverage_valid=covered[valid].mean(),
                        gate=gate.mean(),
                        gate_reject=(gate & reject).mean(),
                    )
                )


for n in [10, 20, 30, 40, 50, 100]:
    m = np.full((R, 2), n)
    k = rng.hypergeometric(n, n, n, R)
    run(n, "random", m, np.column_stack([k, n - k]))
    run(n, "balanced", m, m // 2)
audit.rng = np.random.default_rng(20261222)
for n in [30, 40, 50, 100]:
    g = audit.assignments(n)[2]
    run(n, "SF-X", g.sum(-1), g[..., 2:].sum(-1))
audit.save("small.csv", rows)
