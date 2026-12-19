#!/usr/bin/env python3
"""Stage 3 H1 statistical analysis for RUFT (PT baseline vs C1/QRW).

Computes:
  - Median spurious retransmissions, spurious ratio, goodput, completion time per cell
  - One-sided Mann-Whitney U test (alpha = 0.05) on spurious-retransmission ratio at jitter15
  - 95% bootstrap CI (10,000 resamples) for percentage reduction in median spurious ratio
  - Clean-path goodput comparison (target: C1 at most 3% lower than PT)
  - Optional PNG figures if matplotlib is installed

Usage: python3 h1_stats.py [results_dir]
"""
import csv
import math
import random
import statistics
import sys
from pathlib import Path

RES = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "results"


def load_rows(path: Path):
    with path.open() as f:
        return list(csv.DictReader(f))


def mann_whitney_u_one_sided_less(x, y):
    """Test H1: values in x (QRW) are stochastically smaller than y (PT)."""
    try:
        from scipy.stats import mannwhitneyu
        res = mannwhitneyu(x, y, alternative="less")
        return float(res.statistic), float(res.pvalue)
    except ImportError:
        pass

    nx, ny = len(x), len(y)
    combined = [(v, 0) for v in x] + [(v, 1) for v in y]
    combined.sort(key=lambda t: t[0])

    ranks = [0.0] * len(combined)
    i = 0
    tie_sum = 0.0
    while i < len(combined):
        j = i + 1
        while j < len(combined) and combined[j][0] == combined[i][0]:
            j += 1
        avg_rank = 0.5 * (i + 1 + j)
        for k in range(i, j):
            ranks[k] = avg_rank
        t = j - i
        if t > 1:
            tie_sum += t ** 3 - t
        i = j

    rx = sum(r for r, (_, grp) in zip(ranks, combined) if grp == 0)
    u_x = rx - nx * (nx + 1) / 2.0
    mu = nx * ny / 2.0
    n = nx + ny
    sigma2 = (nx * ny / 12.0) * ((n + 1.0) - tie_sum / (n * (n - 1))) if n > 1 else 1.0
    sigma = math.sqrt(max(sigma2, 1e-12))
    z = (u_x - mu + 0.5) / sigma  # continuity correction for P(U <= u_x)
    p = 0.5 * (1.0 + math.erf(z / math.sqrt(2.0)))
    return u_x, p


def bootstrap_reduction_ci(pt_vals, qrw_vals, n_boot=10000, seed=42):
    rnd = random.Random(seed)
    diffs = []
    for _ in range(n_boot):
        s_pt = statistics.median(rnd.choices(pt_vals, k=len(pt_vals)))
        s_qrw = statistics.median(rnd.choices(qrw_vals, k=len(qrw_vals)))
        if s_pt > 0:
            diffs.append(100.0 * (s_pt - s_qrw) / s_pt)
    diffs.sort()
    if not diffs:
        return float("nan"), float("nan")
    return diffs[int(0.025 * len(diffs))], diffs[int(0.975 * len(diffs)) - 1]


def bootstrap_median_ci(vals, n_boot=10000, seed=42):
    if len(vals) < 2:
        return float("nan"), float("nan")
    rnd = random.Random(seed)
    meds = sorted(statistics.median(rnd.choices(vals, k=len(vals))) for _ in range(n_boot))
    return meds[int(0.025 * n_boot)], meds[int(0.975 * n_boot) - 1]


def make_plots(rows, out_dir: Path):
    try:
        import matplotlib
        matplotlib.use("Agg")
        import matplotlib.pyplot as plt
    except ImportError:
        return []

    created = []
    profiles = sorted({r["profile"] for r in rows}, key=lambda p: (p != "clean", p))
    # Plot 1: Spurious retransmissions under jitter15 / reorder10
    j_profiles = [p for p in profiles if p != "clean"]
    if j_profiles:
        fig, ax = plt.subplots(figsize=(7, 4))
        x_pos = range(len(j_profiles))
        w = 0.35
        pt_meds = [
            statistics.median([int(r["spurious_retransmissions"]) for r in rows if r["profile"] == p and r["detector"] == "pt"])
            for p in j_profiles
        ]
        qrw_meds = [
            statistics.median([int(r["spurious_retransmissions"]) for r in rows if r["profile"] == p and r["detector"] == "qrw"])
            for p in j_profiles
        ]
        ax.bar([x - w / 2 for x in x_pos], pt_meds, width=w, label="PT (baseline)", color="#d95f5f")
        ax.bar([x + w / 2 for x in x_pos], qrw_meds, width=w, label="C1 / QRW (proposed)", color="#2b7bba")
        ax.set_xticks(list(x_pos))
        ax.set_xticklabels(j_profiles)
        ax.set_ylabel("Median spurious retransmissions")
        ax.set_title("Spurious Retransmissions: PT vs C1 (QRW)")
        ax.legend()
        ax.grid(axis="y", alpha=0.3)
        p1 = out_dir / "h1_spurious.png"
        fig.tight_layout()
        fig.savefig(p1, dpi=150)
        plt.close(fig)
        created.append(p1.name)

    # Plot 2: Goodput comparison
    fig, ax = plt.subplots(figsize=(7, 4))
    x_pos = range(len(profiles))
    w = 0.35
    pt_gp = [
        statistics.median([float(r["goodput_mbps"]) for r in rows if r["profile"] == p and r["detector"] == "pt"])
        for p in profiles
    ]
    qrw_gp = [
        statistics.median([float(r["goodput_mbps"]) for r in rows if r["profile"] == p and r["detector"] == "qrw"])
        for p in profiles
    ]
    ax.bar([x - w / 2 for x in x_pos], pt_gp, width=w, label="PT (baseline)", color="#d95f5f")
    ax.bar([x + w / 2 for x in x_pos], qrw_gp, width=w, label="C1 / QRW (proposed)", color="#2b7bba")
    ax.set_xticks(list(x_pos))
    ax.set_xticklabels(profiles)
    ax.set_ylabel("Median goodput (Mbit/s)")
    ax.set_title("Goodput across Testbed Profiles: PT vs C1 (QRW)")
    ax.legend()
    ax.grid(axis="y", alpha=0.3)
    p2 = out_dir / "h1_goodput.png"
    fig.tight_layout()
    fig.savefig(p2, dpi=150)
    plt.close(fig)
    created.append(p2.name)
    return created


def main():
    csv_path = RES / "h1.csv"
    if not csv_path.exists():
        sys.exit(f"Missing {csv_path}")
    rows = load_rows(csv_path)
    if not rows:
        sys.exit("Empty h1.csv")

    profiles = sorted({r["profile"] for r in rows}, key=lambda p: (p != "clean", p))
    out = ["# Stage 3 H1 Statistical Analysis (PT vs C1/QRW)\n"]
    out.append("| Profile | Detector | N | Median retx | Median spurious | Median spurious ratio | Median time (s) | Median goodput (Mbit/s) [95% CI] |")
    out.append("|---|---|---|---|---|---|---|---|")

    for p in profiles:
        for det in ("pt", "qrw"):
            sub = [r for r in rows if r["profile"] == p and r["detector"] == det]
            if not sub:
                continue
            retx = [int(r["retransmissions"]) for r in sub]
            spur = [int(r["spurious_retransmissions"]) for r in sub]
            ratios = [int(r["spurious_retransmissions"]) / max(1, int(r["transmissions"])) for r in sub]
            secs = [float(r["seconds"]) for r in sub]
            gps = [float(r["goodput_mbps"]) for r in sub]
            lo, hi = bootstrap_median_ci(gps)
            out.append(
                f"| {p} | {det} | {len(sub)} | {statistics.median(retx):.1f} | "
                f"{statistics.median(spur):.1f} | {100*statistics.median(ratios):.2f}% | "
                f"{statistics.median(secs):.3f} | {statistics.median(gps):.2f} [{lo:.2f}, {hi:.2f}] |"
            )

    out.append("\n## H1 Hypothesis Tests (Stage 2 Report §6 criteria)\n")
    for p in ("jitter15", "reorder10"):
        pt_r = [int(r["spurious_retransmissions"]) / max(1, int(r["transmissions"])) for r in rows if r["profile"] == p and r["detector"] == "pt"]
        qrw_r = [int(r["spurious_retransmissions"]) / max(1, int(r["transmissions"])) for r in rows if r["profile"] == p and r["detector"] == "qrw"]
        if pt_r and qrw_r:
            m_pt = statistics.median(pt_r)
            m_qrw = statistics.median(qrw_r)
            red = 100.0 * (m_pt - m_qrw) / m_pt if m_pt > 0 else 0.0
            ci_lo, ci_hi = bootstrap_reduction_ci(pt_r, qrw_r)
            u, pval = mann_whitney_u_one_sided_less(qrw_r, pt_r)
            passed = (pval < 0.05) and (ci_lo > 50.0)
            out.append(
                f"- **{p}**: spurious ratio median reduced from **{100*m_pt:.2f}%** (PT) to **{100*m_qrw:.2f}%** (QRW) "
                f"→ **{red:.1f}% reduction** (95% bootstrap CI `[{ci_lo:.1f}%, {ci_hi:.1f}%]`), "
                f"one-sided Mann–Whitney `U = {u:.1f}`, `p = {pval:.3e}` → **{'PASS' if passed else 'FAIL'}**"
            )

    pt_c = [float(r["goodput_mbps"]) for r in rows if r["profile"] == "clean" and r["detector"] == "pt"]
    qrw_c = [float(r["goodput_mbps"]) for r in rows if r["profile"] == "clean" and r["detector"] == "qrw"]
    if pt_c and qrw_c:
        gp_pt = statistics.median(pt_c)
        gp_qrw = statistics.median(qrw_c)
        diff_pct = 100.0 * (gp_qrw - gp_pt) / gp_pt
        passed_c = diff_pct >= -3.0
        out.append(
            f"- **clean path goodput**: PT median `{gp_pt:.2f}` Mbit/s vs QRW median `{gp_qrw:.2f}` Mbit/s "
            f"(`{diff_pct:+.2f}%`; target ≥ `-3.0%`) → **{'PASS' if passed_c else 'FAIL'}**"
        )

    plots = make_plots(rows, RES)
    if plots:
        out.append(f"\nGenerated plots in `{RES}`: " + ", ".join(plots))

    text = "\n".join(out) + "\n"
    (RES / "h1_summary.md").write_text(text)
    print(text)


if __name__ == "__main__":
    main()
