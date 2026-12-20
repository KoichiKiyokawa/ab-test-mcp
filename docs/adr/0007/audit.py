# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Run with uv run audit.py. No production data."""

import csv
from pathlib import Path

import numpy as np
from scipy.optimize import brentq
from scipy.special import ndtr, stdtr, stdtrit
from scipy.stats import binom, hypergeom

OUT = Path(__file__).parent
R = 50000
rng = np.random.default_rng(20261220)


def save(name, rows):
    with (OUT / name).open("w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=rows[0], lineterminator="\n")
        w.writeheader()
        w.writerows(rows)


def welch(d, v, n, sides=2):
    # v contains the two contributions to variance of the mean difference.
    s = v.sum(axis=-1)
    with np.errstate(invalid="ignore", divide="ignore"):
        df = s**2 / (v**2 / (n - 1)).sum(axis=-1)
        t = d / np.sqrt(s)
    p = sides * stdtr(df, -abs(t) if sides == 2 else -t)
    return p, np.sqrt(s), df


def constrained_score(a, b, n, margin):
    # Restricted MLE under pA=q, pB=q-margin. Multiply the score by
    # q(1-q)(q-margin)(1-q+margin) on the interior.
    lo, hi = margin, 1.0
    for _ in range(45):
        q = (lo + hi) / 2
        r = q - margin
        grad = (a / n - q) * r * (1 - r) + (b / n - r) * q * (1 - q)
        lo, hi = np.where(grad > 0, q, lo), np.where(grad > 0, hi, q)
    return ndtr(-((b - a) / n + margin) / np.sqrt((q * (1 - q) + r * (1 - r)) / n))


def enumerate_counts():
    rows = []
    for n in [30, 50, 100, 200, 500, 1000]:
        a, b = np.indices((n + 1, n + 1))
        ok = (np.minimum(a, b) >= 10) & (np.maximum(a, b) <= n - 10)
        v = np.stack([a * (n - a), b * (n - b)], -1) / (n * n * (n - 1))
        d = (b - a) / n
        pw, _, _ = welch(d, v, n)
        pooled = (a + b) / (2 * n)
        with np.errstate(invalid="ignore", divide="ignore"):
            ps = 2 * ndtr(-abs(d) / np.sqrt(2 * pooled * (1 - pooled) / n))
        # Equal sizes imply a symmetric hypergeometric distribution.
        pf = np.minimum(1, 2 * hypergeom.cdf(np.minimum(a, b), 2 * n, a + b, n))
        for rate in [0.01, 0.02, 0.05, 0.10, 0.20, 0.50]:
            for delta in [0, 0.05]:
                prob = np.outer(
                    binom.pmf(np.arange(n + 1), n, rate),
                    binom.pmf(np.arange(n + 1), n, rate + delta),
                )
                assert abs(prob.sum() - 1) < 1e-10
                for method, p in [("Welch", pw), ("Score", ps), ("Fisher", pf)]:
                    valid = np.isfinite(p)
                    reject = p <= 0.05
                    rows.append(
                        dict(
                            n=n,
                            rate=rate,
                            delta=delta,
                            method=method,
                            defined=prob[valid].sum(),
                            reject=prob[reject].sum(),
                            eligible=prob[ok].sum(),
                            eligible_reject=prob[ok & reject].sum(),
                            conditional=prob[ok & reject].sum() / prob[ok].sum(),
                        )
                    )
        # Boundary of noninferiority: pB = pA - margin.
        for rate, margin in [(0.05, 0.02), (0.2, 0.05), (0.5, 0.1), (0.9, 0.1)]:
            prob = np.outer(
                binom.pmf(np.arange(n + 1), n, rate),
                binom.pmf(np.arange(n + 1), n, rate - margin),
            )
            p, _, _ = welch(d + margin, v, n, 1)
            for method, p in [
                ("NI-Welch", p),
                ("NI-score", constrained_score(a, b, n, margin)),
            ]:
                reject = p <= 0.05
                rows.append(
                    dict(
                        n=n,
                        rate=rate,
                        delta=-margin,
                        method=method,
                        defined=prob[np.isfinite(p)].sum(),
                        reject=prob[reject].sum(),
                        eligible=prob[ok].sum(),
                        eligible_reject=prob[ok & reject].sum(),
                        conditional=prob[ok & reject].sum() / prob[ok].sum(),
                    )
                )
    save("exact.csv", rows)


def assignments(n):
    # Columns (X,H) = 00,01,10,11. H is historical binary outcome.
    pop = np.array([4, 1, 1, 4]) * n // 5
    assert pop.sum() == 2 * n
    parts = []
    for _ in range(R // 1000):
        a = rng.binomial(pop, 0.5, (1000, 200, 4))
        g = np.stack([a, pop - a], axis=2)
        m = g.sum(-1)
        chi = (m[..., 0] - n) ** 2 * (2 / n)
        h = g[..., 1] + g[..., 3]
        eligible = (chi <= 10.827566170662733) & (
            (m >= 30) & (h >= 10) & (m - h >= 10)
        ).all(-1)

        def choose(k):
            q = k / m
            v = q * (1 - q) / (m - 1)
            p, se, _ = welch(q[..., 1] - q[..., 0], v, m)
            score = chi + ((q[..., 1] - q[..., 0]) / se) ** 2
            ok = eligible & np.isfinite(p)
            pool = ok & ((p > 0.05) | ~(ok & (p > 0.05)).any(-1, keepdims=True))
            assert pool.any(-1).all()
            i = np.argmin(np.where(pool, score, np.inf), -1)
            return g[np.arange(len(i)), i]

        parts.append(np.stack([g[:, 0], choose(h), choose(g[..., 2] + g[..., 3])]))
    return np.concatenate(parts, axis=1)


def analyze(g, y, adjust):
    m = g.sum(-1)
    x = g[..., 2:].sum(-1)
    k = y.sum(-1)
    xx = x * (1 - x / m)
    xy = y[..., 2:].sum(-1) - x * k / m
    yy = k * (1 - k / m)
    theta = (xy.sum(-1) / xx.sum(-1))[:, None] if adjust else 0.0
    mu = (k - theta * x) / m
    d = mu[:, 1] - mu[:, 0]
    v = (yy - 2 * theta * xy + theta**2 * xx) / (m * (m - 1))
    p, se, df = welch(d, v, m)
    return d, p, se, df, ((k >= 10) & (m - k >= 10)).all(-1)


def simulate():
    c = brentq(lambda z: 2 * (ndtr(-z) + ndtr(-np.sqrt(2) * z)) - 0.05, 1, 3)
    ai, af = 2 * ndtr(-np.sqrt(2) * c), 2 * ndtr(-c)
    print("alpha", ai, af)
    rows = []
    for n in [100, 500]:
        plans = assignments(n)
        for label, base, step in [
            ("strong", [0.1, 0.1, 0.9, 0.9], 0.05),
            ("weak", [0.15, 0.15, 0.25, 0.25], 0.05),
            ("rare", [0.01, 0.01, 0.03, 0.03], 0.01),
            ("history_only", [0.1, 0.9, 0.1, 0.9], 0.05),
        ]:
            for delta in [0, step]:
                for method, g, adj in [
                    ("random", plans[0], False),
                    ("SF-H", plans[1], False),
                    ("CUPED", plans[0], True),
                    ("SF-X+CUPED", plans[2], True),
                    ("SF-X", plans[2], False),
                ]:
                    prob = np.array(base) + np.array([0, delta])[:, None]
                    # Closed cohort. Half of eventual purchases happen by interim.
                    y = rng.binomial(g, prob)
                    early = rng.binomial(y, 0.5)
                    _, pi, _, _, ei = analyze(g, early, adj)
                    d, p, se, df, ef = analyze(g, y, adj)
                    srm = (g[:, 0].sum(-1) - n) ** 2 * (2 / n) > 10.827566170662733
                    eligible = ef & ~srm
                    stop = ei & (pi <= ai)
                    finish = (stop | (ei & ef)) & ~srm
                    reject = (stop | (ef & (p <= af))) & ~srm
                    cover = abs(d - delta) <= stdtrit(df, 0.975) * se
                    # Fixed 95% final CI, even for trials that would stop early.
                    rows.append(
                        dict(
                            n=n,
                            scenario=label,
                            delta=delta,
                            method=method,
                            srm=srm.mean(),
                            interim=(ei & ~srm).mean(),
                            final=eligible.mean(),
                            complete=finish.mean(),
                            two_look=reject.mean(),
                            both_required=(reject & ei).mean(),
                            fixed=(eligible & (p <= 0.05)).mean(),
                            cover_eligible=cover[eligible].mean()
                            if eligible.any()
                            else "",
                            sd=d.std(ddof=1),
                            rms_se=np.sqrt(np.mean(se**2)),
                            bias=d.mean() - delta,
                        )
                    )
    save("simulation.csv", rows)


if __name__ == "__main__":
    enumerate_counts()
    simulate()
