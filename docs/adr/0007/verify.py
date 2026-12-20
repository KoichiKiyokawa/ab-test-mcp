# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Independent checks of selected calculations. Run with uv run verify.py."""

import sys

sys.dont_write_bytecode = True

import numpy as np
from scipy.stats import fisher_exact, ttest_ind, hypergeom
from scipy.optimize import minimize_scalar
from scipy.special import ndtr
import audit

for n, x, y in [(30, 10, 19), (50, 22, 32), (100, 6, 12), (100, 0, 1), (500, 10, 24)]:
    a = (np.arange(n) < x).astype(float)
    b = (np.arange(n) < y).astype(float)
    p = audit.welch((y - x) / n, np.array([a.var(ddof=1), b.var(ddof=1)]) / n, n)[0]
    assert abs(p - ttest_ind(a, b, equal_var=False).pvalue) < 1e-12
    fisher = fisher_exact([[x, n - x], [y, n - y]]).pvalue
    assert abs(fisher - min(1, 2 * hypergeom.cdf(x, 2 * n, x + y, n))) < 1e-12
    margin = 0.02

    def loss(q):
        r = q - margin
        return -(
            x * np.log(q)
            + (n - x) * np.log1p(-q)
            + y * np.log(r)
            + (n - y) * np.log1p(-r)
        )

    q = minimize_scalar(
        loss, bounds=(margin, 1), method="bounded", options={"xatol": 1e-13}
    ).x
    r = q - margin
    expected = ndtr(-((y - x) / n + margin) / np.sqrt((q * (1 - q) + r * (1 - r)) / n))
    assert abs(expected - audit.constrained_score(x, y, n, margin)) < 1e-6

g = np.array([[[50, 10, 20, 30], [30, 20, 20, 30]]])
k = np.array([[[5, 3, 9, 21], [6, 5, 12, 23]]])
x, y = [], []
for cells, events in zip(g[0], k[0]):
    x.append(np.repeat([0.0, 0.0, 1.0, 1.0], cells))
    y.append(np.concatenate([(np.arange(m) < l) * 1.0 for m, l in zip(cells, events)]))
theta = sum(np.dot(u - u.mean(), v - v.mean()) for u, v in zip(x, y)) / sum(
    np.dot(u - u.mean(), u - u.mean()) for u in x
)
a, b = [v - theta * u for u, v in zip(x, y)]
diff, p, se, df, _ = audit.analyze(g, k, True)
ref = ttest_ind(a, b, equal_var=False)
np.testing.assert_allclose(
    [diff[0], p[0], df[0], se[0]],
    [
        b.mean() - a.mean(),
        ref.pvalue,
        ref.df,
        np.sqrt(a.var(ddof=1) / len(a) + b.var(ddof=1) / len(b)),
    ],
)
print("OK")
