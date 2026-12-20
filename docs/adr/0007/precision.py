# /// script
# requires-python = "==3.15.*"
# dependencies = ["numpy==2.5.5", "scipy==1.18.1"]
# ///
"""Planning audit only. No switching after observing an experiment."""

import sys

sys.dont_write_bytecode = True
import csv
import numpy as np
from scipy.stats import beta, binom, chi2, fisher_exact, hypergeom, ttest_ind
import audit

ALPHA = 0.05


def bounds(k, n, tail):
    if n == 0:
        return 0.0, 1.0
    return (
        0.0 if k == 0 else beta.ppf(tail, k, n - k + 1),
        1.0 if k == n else beta.isf(tail, k + 1, n - k),
    )


def status(lo, hi):
    if lo > ALPHA:
        return "exceeds"
    if hi <= ALPHA:
        return "within"
    return "unresolved"


def screen():
    with (audit.OUT / "small.csv").open() as f:
        data = [
            r
            for r in csv.DictReader(f)
            if float(r["delta"]) == 0
            and r["cuped"] == "1"
            and r["design"] in ["random", "SF-X"]
        ]
    rows = []
    for r in data:
        total = int(r["R"])
        valid = round(total * (1 - float(r["undefined"])))
        k = round(total * float(r["reject"]))
        assert 0 <= k <= valid <= total
        # Two simultaneous two-sided intervals per scenario.
        tail = 0.05 / (4 * len(data))
        lo, hi = bounds(k, total, tail)
        vlo, vhi = bounds(k, valid, tail)
        rows.append(
            dict(
                n=r["n"],
                design=r["design"],
                low=r["low"],
                high=r["high"],
                trials=total,
                failed=total - valid,
                rejected=k,
                lower=lo,
                upper=hi,
                valid_lower=vlo,
                valid_upper=vhi,
                result=status(max(lo, vlo), max(hi, vhi)),
            )
        )
    audit.save("screen.csv", rows)
    return rows


def exact(n):
    a, b = np.indices((n + 1, n + 1))
    v = np.stack([a * (n - a), b * (n - b)], -1) / (n * n * (n - 1))
    pw = audit.welch((b - a) / n, v, n)[0]
    # Pearson without continuity correction; zero margins yield no rejection.
    expected = (a + b) / 2
    with np.errstate(invalid="ignore", divide="ignore"):
        stat = (a - b) ** 2 / 2 * (1 / expected + 1 / (n - expected))
    pc = chi2.sf(stat, 1)
    pf = np.minimum(1, 2 * hypergeom.cdf(np.minimum(a, b), 2 * n, a + b, n))
    for u, w in [(0, 1), (n // 3, n // 2), (n // 2, n // 2 + 1)]:
        from scipy.stats import chi2_contingency

        table = [[u, n - u], [w, n - w]]
        assert abs(chi2_contingency(table, correction=False).pvalue - pc[u, w]) < 1e-11
        assert abs(fisher_exact(table).pvalue - pf[u, w]) < 1e-11
        assert (
            abs(
                ttest_ind(
                    (np.arange(n) < u) * 1.0, (np.arange(n) < w) * 1.0, equal_var=False
                ).pvalue
                - pw[u, w]
            )
            < 1e-11
        )
    for rate in [0.01, 0.02, 0.05, 0.10, 0.20, 0.50]:
        mass = binom.pmf(np.arange(n + 1), n, rate)
        pr = np.outer(mass, mass)
        assert abs(pr.sum() - 1) < 1e-11
        for method, p in [("Welch", pw), ("Pearson", pc), ("Fisher", pf)]:
            valid = np.isfinite(p)
            size = pr[p <= ALPHA].sum()
            yield dict(
                n=n,
                rate=rate,
                method=method,
                undefined=pr[~valid].sum(),
                reject=size,
                reject_valid=size / pr[valid].sum(),
            )


if __name__ == "__main__":
    assert (
        status(0.04, 0.051) == "unresolved"
        and status(0.031, 0.05) == "within"
        and status(0.051, 0.06) == "exceeds"
    )
    assert bounds(0, 0, 0.01) == (0.0, 1.0)
    simulated = screen()
    rows = [r for n in [10, 20, 30, 40, 50, 100, 200, 500] for r in exact(n)]
    audit.save("pearson.csv", rows)
    assert all(r["reject"] <= ALPHA for r in rows if r["method"] == "Fisher")
    assert all(
        r["reject"] > 0.056
        for r in rows
        if r["n"] == 50 and r["rate"] == 0.5 and r["method"] != "Fisher"
    )

    # A single counterexample disproves uniform size control. Passing this
    # finite grid cannot certify an untested rate or model.
    summary = []
    for design in ("random", "SF-X"):
        for n in sorted({int(r["n"]) for r in simulated if r["design"] == design}):
            scenarios = [
                r for r in simulated if int(r["n"]) == n and r["design"] == design
            ]
            assert len(scenarios) == 5
            results = {r["result"] for r in scenarios}
            decision = (
                "exceeds"
                if "exceeds" in results
                else ("unresolved" if "unresolved" in results else "within_grid")
            )
            summary.append(
                dict(
                    design=design,
                    n=n,
                    welch_cuped=decision,
                    max_failed_rate=max(r["failed"] / r["trials"] for r in scenarios),
                    pearson_unadjusted_max_grid=max(
                        r["reject"]
                        for r in rows
                        if r["method"] == "Pearson" and r["n"] == n
                    )
                    if design == "random"
                    else "not_applicable",
                )
            )
    audit.save("decision.csv", summary)
    assert len(summary) == 10
