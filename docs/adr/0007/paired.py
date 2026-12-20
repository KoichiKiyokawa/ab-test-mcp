# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Paired comparison. Each independent block reuses its own randomization draws."""

import sys

sys.dont_write_bytecode = True
import numpy as np
from scipy.special import stdtr
from scipy.stats import ttest_ind
import audit

rng = np.random.default_rng(76007)
B = 500
BLOCKS = 40
cases = {
    "noise": ([0.5, 0.5, 0.5], [0.5, 0.5, 0.5], 0.15),
    "linear": ([0.1, 0.5, 0.9], [0.1, 0.5, 0.9], 0.05),
    "curve": ([0.1, 0.9, 0.1], [0.1, 0.9, 0.1], 0.05),
    "interaction": ([0.1, 0.5, 0.9], [0.8, 0.5, 0.2], 0.05),
    "rare": ([0.01, 0.02, 0.03], [0.01, 0.02, 0.03], 0.01),
    "half": ([0.1, 0.5, 0.9], [0.1, 0.5, 0.9], 0.05),
}


def designs(n, fixed):
    # Six fixed cells in order (X,H)=(-1,0),(-1,1),...,(1,1).
    pop = np.array([3, 1, 4, 4, 1, 3]) * n // 8
    assert pop.sum() == 2 * n
    x = np.repeat([-1.0, -1.0, 0.0, 0.0, 1.0, 1.0], pop)
    if fixed:
        k = rng.multivariate_hypergeometric(pop, n, size=(B, 200), method="marginals")
    else:
        k = rng.binomial(pop, 0.5, size=(B, 200, 6))
    m = k.sum(2)
    l = 2 * n - m
    h = k[:, :, 1::2].sum(2)
    pos = k[:, :, 4:].sum(2)
    neg = k[:, :, :2].sum(2)
    sx = pos - neg
    ss = pos + neg
    va = (ss - sx * sx / m) / (m * (m - 1))
    vb = (n - ss - sx * sx / l) / (l * (l - 1))
    chi = 2 * (m - n) ** 2 / n
    with np.errstate(invalid="ignore", divide="ignore"):
        t2 = (sx / m + sx / l) ** 2 / (va + vb)
        df = (va + vb) ** 2 / (va**2 / (m - 1) + vb**2 / (l - 1))
    eligible = (
        (m >= 30)
        & (l >= 30)
        & (chi <= 10.827566170662733)
        & (h >= 10)
        & (m - h >= 10)
        & (n - h >= 10)
        & (l - n + h >= 10)
        & np.isfinite(t2)
    )
    # p>.05 always holds for |t| < 1.95996. Evaluate the remaining cases.
    ok = t2 < 3.84145
    ix = eligible & ~ok
    ok[ix] = 2 * stdtr(df[ix], -np.sqrt(t2[ix])) > 0.05
    keep = eligible & (ok | ~(eligible & ok).any(1, keepdims=True))
    assert keep.any(1).all()
    win = np.argmin(np.where(keep, chi + t2, np.inf), axis=1)

    if not hasattr(designs, "checked"):
        designs.checked = set()
    if (n, fixed) not in designs.checked:
        designs.checked.add((n, fixed))
        for i in range(2):
            ranks = []
            for idx, cells in enumerate(k[i]):
                left, right = cells.sum(), 2 * n - cells.sum()
                if min(left, right) < 30:
                    continue
                from scipy.stats import chi2

                chi_ref = (left - right) ** 2 / (2 * n)
                if chi2.sf(chi_ref, 1) < 0.001:
                    continue
                if (
                    min(v[j::2].sum() for v in (cells, pop - cells) for j in (0, 1))
                    < 10
                ):
                    continue
                xs = [
                    np.repeat([-1.0, -1.0, 0.0, 0.0, 1.0, 1.0], v)
                    for v in (cells, pop - cells)
                ]
                ref = ttest_ind(*xs, equal_var=False)
                ranks.append(
                    (ref.pvalue <= 0.05, round(chi_ref + ref.statistic**2, 10), idx)
                )
            assert min(ranks)[2] == win[i]

    def expand(c):
        return np.column_stack(
            [
                rng.permuted(np.arange(size) < c[:, j, None], axis=1)
                for j, size in enumerate(pop)
            ]
        ).astype(float)

    sf = expand(k[np.arange(B), win])
    raw = expand(k[:, 0])
    if fixed:
        assert np.all(raw.sum(1) == sf.sum(1))
    assert np.all(sf.sum(1) == m[np.arange(B), win])
    return x, raw, sf


def stats(z, x, y, check):
    m = z.sum(1)[:, None]
    l = len(x) - m
    a = (z @ x)[:, None]
    b = -a
    xx = (z @ (x * x))[:, None]
    u = xx - a * a / m
    v = x @ x - xx - b * b / l
    k = z @ y.T
    j = y.sum(1) - k
    xy = y @ x - k * (a / m) - j * (b / l)
    slope = xy / (u + v)
    diff = k / m - j / l - slope * (a / m - b / l)
    d = diff.diagonal()
    p = (abs(diff) >= abs(d)[None, :] - 1e-12).mean(0)
    # Fractional rejection at the cutoff integrates over a uniform tie break.
    # Diagnostic only, never the decision rule proposed for abflow.
    greater = (abs(diff) > abs(d)[None, :] + 1e-12).sum(0)
    equal = np.rint(p * B) - greater
    assert np.all(equal >= 1)
    randomized = np.clip((0.05 * B - greater) / equal, 0, 1)
    th = slope.diagonal()[:, None]
    res = y - th * x
    parts = []
    for arm in [z, 1 - z]:
        size = arm.sum(1)
        mean = (arm * res).sum(1) / size
        ss = (arm * (res - mean[:, None]) ** 2).sum(1)
        ss[ss < 1e-20] = 0
        parts.append(ss / (size * (size - 1)))
    pw, se, _ = audit.welch(d, np.column_stack(parts), np.column_stack([m, l]))
    if check:
        for i in [0, 5, 17]:
            # Independent individual-level regression and Welch reference.
            fit = np.linalg.lstsq(
                np.column_stack([np.ones(len(x)), z[i], x]), y[i], rcond=None
            )[0]
            np.testing.assert_allclose([d[i], th[i, 0]], fit[1:], atol=1e-11)
            if se[i] > 0:
                np.testing.assert_allclose(
                    pw[i],
                    ttest_ind(
                        res[i, z[i] == 1], res[i, z[i] == 0], equal_var=False
                    ).pvalue,
                    atol=1e-10,
                )
            for r in [1, 4, 8]:
                other = np.linalg.lstsq(
                    np.column_stack([np.ones(len(x)), z[r], x]), y[i], rcond=None
                )[0]
                assert abs(other[1] - diff[r, i]) < 1e-10
    return dict(
        frt=(p <= 0.05).mean(),
        randomized=randomized.mean(),
        tie_share=equal.mean() / B,
        welch=(pw <= 0.05).mean(),
        undefined=(se == 0).mean(),
        dx2=((a / m - b / l) ** 2).mean(),
        size_gap=abs(m - l).mean(),
        mean=d.mean(),
        sd=d.std(),
        slope_sd=th.std(),
    )


def run(n, fixed):
    out = {}
    for block in range(BLOCKS):
        x, raw, sf = designs(n, fixed)
        for name, (base, alt, step) in cases.items():
            z0, z1 = raw, sf
            if name == "half":
                if fixed:
                    continue
                z0, z1 = raw.copy(), sf.copy()
                z0[:, ::2] = rng.integers(2, size=(B, n))
                z1[:, ::2] = rng.integers(2, size=(B, n))
            uniforms = rng.random((B, len(x)))
            y0 = uniforms < np.array(base)[x.astype(int) + 1]
            for effect in [0, step]:
                y1 = uniforms < np.array(alt)[x.astype(int) + 1] + effect
                pair = []
                for z in [z0, z1]:
                    y = np.where(z == 1, y1, y0) * 1.0
                    pair.append(stats(z, x, y, block == 0))
                for key in pair[0]:
                    out.setdefault((name, effect, key), []).append(
                        [r[key] for r in pair]
                    )
    for (case, effect, key), pairs in out.items():
        a, b = np.array(pairs).T
        yield dict(
            n=n,
            fixed=int(fixed),
            case=case,
            effect=effect,
            metric=key,
            random=a.mean(),
            sf=b.mean(),
            diff=(b - a).mean(),
            paired_se=(b - a).std(ddof=1) / np.sqrt(BLOCKS),
        )


rows = []
for n in [40, 96]:
    for fixed in [True, False]:
        rows.extend(run(n, fixed))
        audit.save("paired.csv", rows)
        print(n, fixed, flush=True)
