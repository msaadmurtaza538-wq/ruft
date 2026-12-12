#!/usr/bin/env python3
"""Statistics for the Stage 3 E2 experiment: the test of H1.

H1 (Stage 2 report §6, proposal Table 1, secondary criterion):
  At jitter sigma = 15 ms, RUFT-M1 (C1, detector "qrw") lowers the median
  spurious-retransmission ratio by at least 50% relative to RUFT-base
  (packet threshold, "pt").
  Decision rule (proposal §2.3):
    (a) one-sided Mann-Whitney U test significant at alpha = 0.05, and
    (b) the 95% bootstrap confidence interval of the relative reduction
        lies entirely above 50%.
  Guard: on the clean path, median goodput of qrw is at most 3% below pt
  (lower bound of the 95% bootstrap CI of the relative change above -3%).

Standard library only, so it runs anywhere; figures need matplotlib
(sudo apt install python3-matplotlib) and are skipped if it is missing.

Usage:  python3 analysis/stats.py [tests/results/e2.csv] [--out tests/results]
"""

import argparse
import csv
import math
import os
import random
import statistics
import sys
from collections import defaultdict
from datetime import datetime

ALPHA = 0.05
H1_THRESHOLD = 0.50     # required relative reduction of the median spurious ratio
GUARD_MARGIN = -0.03    # clean-path goodput may fall by at most 3%
BOOTSTRAP = 10_000
SEED = 20261212
PRIMARY_PROFILE = "jitter15"
LABEL = {"pt": "RUFT-base (packet threshold)", "qrw": "RUFT-M1 (C1)", "cubic": "TCP CUBIC"}


# ---------------------------------------------------------------- Mann-Whitney U

def _ranks(values):
    """Average ranks (1-based), ties share the mean rank."""
    order = sorted(range(len(values)), key=lambda i: values[i])
    ranks = [0.0] * len(values)
    i = 0
    while i < len(order):
        j = i
        while j + 1 < len(order) and values[order[j + 1]] == values[order[i]]:
            j += 1
        r = (i + j) / 2 + 1
        for k in range(i, j + 1):
            ranks[order[k]] = r
        i = j + 1
    return ranks


def _exact_cdf_u(n1, n2):
    """Exact null distribution of U (no ties): counts[u] over all orderings.

    c(m, n, u) = c(m-1, n, u-n) + c(m, n-1, u): the largest element is either
    an x (above all n y's, adding n to U) or a y (adding nothing).
    """
    maxu = n1 * n2
    # table[n] = counts for current m and n y's
    table = [[1] + [0] * maxu for _ in range(n2 + 1)]  # m = 0: U = 0 only
    for m in range(1, n1 + 1):
        new = [[0] * (maxu + 1) for _ in range(n2 + 1)]
        new[0][0] = 1  # n = 0: U = 0 only
        for n in range(1, n2 + 1):
            row, up, left = new[n], table[n], new[n - 1]
            for u in range(maxu + 1):
                v = left[u]
                if u >= n:
                    v += up[u - n]
                row[u] = v
        table = new
    return table[n2]


def mann_whitney_less(x, y):
    """One-sided test of H_a: x tends to be smaller than y.

    Returns (U_x, p). U_x counts pairs with x_i > y_j (ties count 1/2), so a
    small U_x supports the alternative. Exact p-value without ties and small
    samples; otherwise normal approximation with tie and continuity correction.
    """
    n1, n2 = len(x), len(y)
    ranks = _ranks(list(x) + list(y))
    r1 = sum(ranks[:n1])
    u = r1 - n1 * (n1 + 1) / 2
    ties = len(set(x) | set(y)) < n1 + n2
    if not ties and n1 * n2 <= 2500:
        counts = _exact_cdf_u(n1, n2)
        total = sum(counts)
        p = sum(counts[: int(u) + 1]) / total
        return u, p
    mu = n1 * n2 / 2
    allv = list(x) + list(y)
    n = n1 + n2
    tie_term = 0
    for v in set(allv):
        t = allv.count(v)
        tie_term += t ** 3 - t
    var = n1 * n2 / 12 * ((n + 1) - tie_term / (n * (n - 1)))
    if var <= 0:
        return u, 1.0
    z = (u - mu + 0.5) / math.sqrt(var)   # continuity correction toward the null
    p = 0.5 * math.erfc(-z / math.sqrt(2))
    return u, p


# ---------------------------------------------------------------- bootstrap

def bootstrap_ci(x, y, stat, n=BOOTSTRAP, seed=SEED):
    """Percentile 95% CI of stat(x*, y*) with x and y resampled independently."""
    rng = random.Random(seed)
    vals = []
    for _ in range(n):
        xs = [rng.choice(x) for _ in x]
        ys = [rng.choice(y) for _ in y]
        v = stat(xs, ys)
        if v is not None and math.isfinite(v):
            vals.append(v)
    vals.sort()
    if not vals:
        return float("nan"), float("nan")
    lo = vals[int(0.025 * (len(vals) - 1))]
    hi = vals[int(0.975 * (len(vals) - 1))]
    return lo, hi


def rel_reduction(qrw, pt):
    """1 - median(qrw)/median(pt): share by which C1 lowers the median."""
    m = statistics.median(pt)
    return None if m == 0 else 1 - statistics.median(qrw) / m


def rel_change(qrw, pt):
    """median(qrw)/median(pt) - 1."""
    m = statistics.median(pt)
    return None if m == 0 else statistics.median(qrw) / m - 1


def median_ci(x, n=BOOTSTRAP, seed=SEED):
    rng = random.Random(seed)
    vals = sorted(statistics.median([rng.choice(x) for _ in x]) for _ in range(n))
    return vals[int(0.025 * (n - 1))], vals[int(0.975 * (n - 1))]


# ---------------------------------------------------------------- data

def load(path):
    runs = []
    with open(path, newline="") as f:
        for row in csv.DictReader(f):
            runs.append(row)
    return runs


def column(runs, profile, system, key, only_pass=True):
    out = []
    for r in runs:
        if r["profile"] != profile or r["system"] != system:
            continue
        if only_pass and r["status"] != "PASS":
            continue
        v = r.get(key, "")
        if v not in ("", None):
            out.append(float(v))
    return out


# ---------------------------------------------------------------- report

def fmt(v, pct=False, nd=3):
    if v is None or (isinstance(v, float) and not math.isfinite(v)):
        return "n/a"
    return f"{100 * v:.1f}%" if pct else f"{v:.{nd}f}"


def analyse(runs):
    profiles = list(dict.fromkeys(r["profile"] for r in runs))
    systems = list(dict.fromkeys(r["system"] for r in runs))
    lines = []
    add = lines.append
    add("# E2 results: spurious retransmissions under jitter and reordering\n")
    add(f"Generated {datetime.now():%Y-%m-%d %H:%M} by `analysis/stats.py`; "
        f"{len(runs)} runs; bootstrap {BOOTSTRAP:,} resamples (seed {SEED}).\n")

    # Run outcomes (failed or hung runs are counted, never dropped).
    add("## Run outcomes\n")
    add("| Profile | System | Runs | PASS | FAIL | HANG |")
    add("|---|---|---|---|---|---|")
    for p in profiles:
        for s in systems:
            rs = [r for r in runs if r["profile"] == p and r["system"] == s]
            if rs:
                c = defaultdict(int)
                for r in rs:
                    c[r["status"]] += 1
                add(f"| {p} | {s} | {len(rs)} | {c['PASS']} | {c['FAIL']} | {c['HANG']} |")
    add("")

    # Medians per cell.
    add("## Medians per cell (95% bootstrap CI)\n")
    add("| Profile | System | Spurious ratio | Spurious retx | Goodput, Mbit/s | Completion, s | Reordering rate |")
    add("|---|---|---|---|---|---|---|")
    summary = []
    for p in profiles:
        for s in systems:
            sp = column(runs, p, s, "spurious_ratio")
            sn = column(runs, p, s, "spurious_rx")
            gp = column(runs, p, s, "goodput_mbps")
            tm = column(runs, p, s, "seconds")
            ro = column(runs, p, s, "reorder_rate")
            if not gp:
                continue
            def cell(x, nd=3):
                if not x:
                    return "–"
                lo, hi = median_ci(x)
                return f"{statistics.median(x):.{nd}f} [{lo:.{nd}f}, {hi:.{nd}f}]"
            add(f"| {p} | {LABEL.get(s, s)} | {cell(sp, 4)} | {cell(sn, 0)} | {cell(gp, 2)} | {cell(tm, 3)} | {cell(ro, 3)} |")
            summary.append({
                "profile": p, "system": s, "n": len(gp),
                "median_spurious_ratio": statistics.median(sp) if sp else "",
                "median_spurious_rx": statistics.median(sn) if sn else "",
                "median_goodput_mbps": statistics.median(gp),
                "median_seconds": statistics.median(tm),
                "median_reorder_rate": statistics.median(ro) if ro else "",
            })
    add("")

    # Hypothesis tests: qrw vs pt in every profile; primary = jitter15.
    add("## C1 against the baseline, per profile\n")
    add("One-sided Mann–Whitney U (H_a: C1 has fewer spurious retransmissions), "
        "relative reduction of the median spurious ratio with its 95% bootstrap CI, "
        "and relative change of median goodput.\n")
    add("| Profile | n (pt / qrw) | Median spurious ratio pt → qrw | Reduction [95% CI] | U | p (one-sided) | Goodput change [95% CI] |")
    add("|---|---|---|---|---|---|---|")
    verdict = {}
    for p in profiles:
        pt_sp, q_sp = column(runs, p, "pt", "spurious_ratio"), column(runs, p, "qrw", "spurious_ratio")
        pt_gp, q_gp = column(runs, p, "pt", "goodput_mbps"), column(runs, p, "qrw", "goodput_mbps")
        if not pt_sp or not q_sp:
            continue
        red = rel_reduction(q_sp, pt_sp)
        rlo, rhi = bootstrap_ci(q_sp, pt_sp, rel_reduction)
        u, pval = mann_whitney_less(q_sp, pt_sp)
        gch = rel_change(q_gp, pt_gp)
        glo, ghi = bootstrap_ci(q_gp, pt_gp, rel_change)
        add(f"| {p} | {len(pt_sp)} / {len(q_sp)} | {fmt(statistics.median(pt_sp), nd=4)} → {fmt(statistics.median(q_sp), nd=4)} "
            f"| {fmt(red, True)} [{fmt(rlo, True)}, {fmt(rhi, True)}] | {u:.1f} | {pval:.2g} | {fmt(gch, True)} [{fmt(glo, True)}, {fmt(ghi, True)}] |")
        verdict[p] = dict(red=red, rlo=rlo, rhi=rhi, u=u, p=pval, gch=gch, glo=glo, ghi=ghi, n=(len(pt_sp), len(q_sp)))
    add("")

    # H1 decision.
    add("## H1 decision\n")
    v = verdict.get(PRIMARY_PROFILE)
    g = verdict.get("clean")
    if v is None:
        add(f"Profile `{PRIMARY_PROFILE}` with both pt and qrw is missing: H1 cannot be judged.\n")
        h1 = None
    else:
        a = v["p"] < ALPHA
        b = v["rlo"] > H1_THRESHOLD
        guard = g is not None and g["glo"] > GUARD_MARGIN
        h1 = a and b and guard
        add(f"- (a) Mann–Whitney U, one-sided: U = {v['u']:.1f}, p = {v['p']:.2g} "
            f"→ **{'significant' if a else 'not significant'}** at α = {ALPHA}")
        add(f"- (b) Reduction of median spurious ratio = {fmt(v['red'], True)}, 95% CI "
            f"[{fmt(v['rlo'], True)}, {fmt(v['rhi'], True)}] → **{'entirely above' if b else 'not entirely above'} 50%**")
        if g is None:
            add("- Guard: clean profile missing → **not evaluated**")
        else:
            add(f"- Guard (clean path): goodput change {fmt(g['gch'], True)}, 95% CI "
                f"[{fmt(g['glo'], True)}, {fmt(g['ghi'], True)}] → lower bound **{'above' if guard else 'not above'} −3%**")
        add(f"\n**H1 {'PASSES' if h1 else 'FAILS'}** "
            f"(primary profile {PRIMARY_PROFILE}, n = {v['n'][0]} / {v['n'][1]} runs).\n")
        if not h1:
            add("A failed hypothesis is a valid result and is reported with analysis (proposal §2.3).\n")
    return lines, summary, verdict, h1


# ---------------------------------------------------------------- figures

def figures(runs, outdir):
    try:
        import matplotlib
        matplotlib.use("Agg")
        import matplotlib.pyplot as plt
    except ImportError:
        print("matplotlib not installed: figures skipped (sudo apt install -y python3-matplotlib)")
        return []
    profiles = [p for p in dict.fromkeys(r["profile"] for r in runs)]
    colors = {"pt": "#C8553D", "qrw": "#2E6F95", "cubic": "#8C8C8C"}
    made = []

    # Figure A: spurious retransmissions per transfer, pt vs qrw, per profile.
    fig, ax = plt.subplots(figsize=(6.4, 3.4), dpi=200)
    rng = random.Random(1)
    ticks, labels = [], []
    for i, p in enumerate(profiles):
        for k, s in enumerate(["pt", "qrw"]):
            ys = column(runs, p, s, "spurious_rx")
            if not ys:
                continue
            x0 = i * 3 + k
            xs = [x0 + rng.uniform(-0.15, 0.15) for _ in ys]
            ax.scatter(xs, ys, s=14, color=colors[s], alpha=0.75, linewidths=0,
                       label=LABEL[s] if i == 0 else None)
            m = statistics.median(ys)
            ax.plot([x0 - 0.3, x0 + 0.3], [m, m], color="black", lw=1.4)
        ticks.append(i * 3 + 0.5)
        labels.append(p)
    ax.set_xticks(ticks, labels)
    ax.set_ylabel("Spurious retransmissions per transfer")
    ax.set_title("Spurious retransmissions (dots: transfers, bars: medians)", fontsize=9)
    ax.spines[["top", "right"]].set_visible(False)
    ax.legend(frameon=False, fontsize=8)
    fig.tight_layout()
    path = os.path.join(outdir, "fig_e2_spurious.png")
    fig.savefig(path)
    plt.close(fig)
    made.append(path)

    # Figure B: median goodput with 95% CI, all systems, per profile.
    fig, ax = plt.subplots(figsize=(6.4, 3.4), dpi=200)
    systems = [s for s in ["pt", "qrw", "cubic"] if any(r["system"] == s for r in runs)]
    w = 0.8 / len(systems)
    for k, s in enumerate(systems):
        xs, ms, errs = [], [], [[], []]
        for i, p in enumerate(profiles):
            ys = column(runs, p, s, "goodput_mbps")
            if not ys:
                continue
            m = statistics.median(ys)
            lo, hi = median_ci(ys)
            xs.append(i + (k - (len(systems) - 1) / 2) * w)
            ms.append(m)
            errs[0].append(m - lo)
            errs[1].append(hi - m)
        ax.bar(xs, ms, width=w * 0.92, color=colors[s], label=LABEL[s], yerr=errs, capsize=2, error_kw={"lw": 0.8})
    ax.set_xticks(range(len(profiles)), profiles)
    ax.set_ylabel("Median goodput, Mbit/s")
    ax.set_title("Goodput (error bars: 95% bootstrap CI of the median)", fontsize=9)
    ax.spines[["top", "right"]].set_visible(False)
    ax.legend(frameon=False, fontsize=8)
    fig.tight_layout()
    path = os.path.join(outdir, "fig_e2_goodput.png")
    fig.savefig(path)
    plt.close(fig)
    made.append(path)
    return made


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("csv", nargs="?", default="tests/results/e2.csv")
    ap.add_argument("--out", default=None, help="output folder (default: next to the CSV)")
    args = ap.parse_args()
    if not os.path.exists(args.csv):
        sys.exit(f"{args.csv} not found. Run: cd tests && sudo ./e2_reordering.sh")
    outdir = args.out or os.path.dirname(os.path.abspath(args.csv))
    os.makedirs(outdir, exist_ok=True)

    runs = load(args.csv)
    lines, summary, verdict, h1 = analyse(runs)
    report = os.path.join(outdir, "h1_report.md")
    with open(report, "w") as f:
        f.write("\n".join(lines) + "\n")
    with open(os.path.join(outdir, "e2_summary.csv"), "w", newline="") as f:
        if summary:
            w = csv.DictWriter(f, fieldnames=list(summary[0].keys()))
            w.writeheader()
            w.writerows(summary)
    made = figures(runs, outdir)

    print("\n".join(lines))
    print(f"Wrote {report}, {os.path.join(outdir, 'e2_summary.csv')}" + "".join(f", {m}" for m in made))


if __name__ == "__main__":
    main()
