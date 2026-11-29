#!/usr/bin/env python3
"""Turn results/*.csv into results/summary.md: milestone tables with pass/fail
against the targets in the RUFT proposal. Standard library only.

Usage: python3 summarize.py [results_dir]
"""
import csv
import math
import random
import statistics
import sys
from pathlib import Path

RES = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).parent / "results"

# Default path from proposal 6.1: 50 ms RTT, 20 Mbit/s bottleneck.
CFG_RTT_MS = 50.0
CFG_RATE_MBPS = 20.0
RTT_TOL_MS = 2.0        # avg RTT within +-2 ms (serialisation adds ~0.5 ms)
JITTER_TOL_MS = 3.0     # ping mdev within +-3 ms of configured sigma
RATE_MIN_FRAC = 0.90    # TCP through tbf should reach >= 90% of the rate
COMPETITIVE_MIN = 0.80  # proposal Table 10


def read(name):
    p = RES / name
    if not p.exists():
        return None
    with p.open() as f:
        return list(csv.DictReader(f))


def boot_ci(xs, n=10000, seed=1):
    """95% bootstrap CI of the median (proposal 6.4)."""
    if len(xs) < 2:
        return (float("nan"), float("nan"))
    rnd = random.Random(seed)
    meds = sorted(statistics.median(rnd.choices(xs, k=len(xs))) for _ in range(n))
    return meds[int(0.025 * n)], meds[int(0.975 * n) - 1]


def ok(b):
    return "PASS" if b else "**FAIL**"


def testbed(rows, out):
    out.append("## 1. Testbed validation\n")
    out.append("| Profile | RTT avg (ms) | Jitter: ping mdev (ms) vs σ | Loss: ping % vs configured | "
               "Netem drop ratio % | Rate (Mbit/s) | Netem queue overflow | Result |")
    out.append("|---|---|---|---|---|---|---|---|")
    for r in rows:
        L, J = float(r["cfg_loss_pct"]), float(r["cfg_jitter_ms"])
        n = int(r["ping_sent"] or 0)
        avg = float(r["rtt_avg_ms"] or "nan")
        mdev = float(r["rtt_mdev_ms"] or "nan")
        ploss = float(r["ping_loss_pct"] or "nan")
        nsent, ndrop = int(r["netem_sent_pkts"] or 0), int(r["netem_dropped"] or 0)
        ratio = 100 * ndrop / (nsent + ndrop) if nsent + ndrop else 0.0
        # Loss tolerance: 3 standard errors of a binomial proportion + 0.2 pp.
        p = L / 100
        tol = 100 * 3 * math.sqrt(max(p * (1 - p), 1e-6) / max(n, 1)) + 0.2
        checks = [abs(avg - CFG_RTT_MS) <= RTT_TOL_MS, abs(ploss - L) <= tol]
        if J > 0:
            checks.append(abs(mdev - J) <= JITTER_TOL_MS)
        rate = "–"
        overflow = "–"
        if r["iperf_mbps"]:
            mb = float(r["iperf_mbps"])
            rate = f"{mb:.2f} (≥ {RATE_MIN_FRAC * CFG_RATE_MBPS:.0f})"
            checks.append(mb >= RATE_MIN_FRAC * CFG_RATE_MBPS)
            # Clean profile under full load: any netem drop = queue overflow.
            overflow = f"{ndrop} drops"
            checks.append(ndrop == 0)
        out.append(f"| {r['profile']} | {avg:.2f} (target {CFG_RTT_MS:.0f}±{RTT_TOL_MS:.0f}) | "
                   f"{mdev:.2f} vs {J:.0f} | {ploss:.2f} vs {L:.0f} (±{tol:.2f}) | {ratio:.2f} | "
                   f"{rate} | {overflow} | {ok(all(checks))} |")
    out.append("")


CFG_FWD_MS = 40.0       # forward one-way delay (proposal 6.1: 40/10 ms split)
OWD_TOL_MS = 2.0


def binom_tol(pct_cfg, n):
    p = pct_cfg / 100
    return 100 * 3 * math.sqrt(max(p * (1 - p), 1e-6) / max(n, 1)) + 0.2


def probe(rows, out):
    out.append("## 1b. Path probe: one-way delay, reordering, timer error\n")
    out.append("| Profile | Loss % vs configured | One-way delay median (ms) | Delay std (ms) vs σ | "
               "Reordering: overtaking % vs configured | Overtaken % | Timer error p50 / p99 / max (µs) | Result |")
    out.append("|---|---|---|---|---|---|---|---|")
    for r in rows:
        L, J, R = float(r["cfg_loss_pct"]), float(r["cfg_jitter_ms"]), float(r["cfg_reorder_pct"])
        n = int(r["sent"])
        loss, med, sd = float(r["loss_pct"]), float(r["owd_median_ms"]), float(r["owd_std_ms"])
        ovt, ovn = float(r["overtaking_pct"]), float(r["overtaken_pct"])
        lt = binom_tol(L, n)
        checks = [abs(loss - L) <= lt, abs(med - CFG_FWD_MS) <= OWD_TOL_MS]
        if J > 0:
            checks.append(abs(sd - J) <= JITTER_TOL_MS)
            reo = f"{ovt:.2f} (from jitter; none configured)"
        else:
            rt = binom_tol(R, n)
            checks.append(abs(ovt - R) <= rt)
            reo = f"{ovt:.2f} vs {R:.0f} (±{rt:.2f})"
        out.append(f"| {r['profile']} | {loss:.2f} vs {L:.0f} (±{lt:.2f}) | {med:.2f} (target {CFG_FWD_MS:.0f}±{OWD_TOL_MS:.0f}) | "
                   f"{sd:.2f} vs {J:.0f} | {reo} | {ovn:.2f} | "
                   f"{float(r['timer_p50_us']):.0f} / {float(r['timer_p99_us']):.0f} / {float(r['timer_max_us']):.0f} | {ok(all(checks))} |")
    out.append("\nOvertaking = share of packets that arrived before an earlier-sent packet (what netem `reorder` sets). "
               "Overtaken = share of packets that arrived after a later-sent one (the proposal's reordering rate). "
               "Timer error = how late Go's sleep-based send schedule fired; reported, no pass/fail.\n")


def e0(rows, out):
    out.append("## 2. Correctness (E0 subset)\n")
    by = {}
    for r in rows:
        by.setdefault(r["profile"], []).append(r)
    out.append("| Profile | Runs | PASS | FAIL | HANG | SHA-256 match | Result |")
    out.append("|---|---|---|---|---|---|---|")
    allpass = True
    for p, rs in by.items():
        c = {s: sum(x["status"] == s for x in rs) for s in ("PASS", "FAIL", "HANG")}
        m = sum(x["sha_match"] == "yes" for x in rs)
        good = c["PASS"] == len(rs)
        allpass &= good
        out.append(f"| {p} | {len(rs)} | {c['PASS']} | {c['FAIL']} | {c['HANG']} | {m}/{len(rs)} | {ok(good)} |")
    bad = [r for r in rows if r["status"] != "PASS"]
    if bad:
        out.append("\nFailed or hung runs (reported, not dropped):\n")
        out.append("| Profile | Size (B) | Rep | Status | send rc | recv rc | SHA match | .part left |")
        out.append("|---|---|---|---|---|---|---|---|")
        for r in bad:
            out.append(f"| {r['profile']} | {r['size_bytes']} | {r['rep']} | {r['status']} | {r['send_rc']} | "
                       f"{r['recv_rc']} | {r['sha_match']} | {r['leftover_part']} |")
    out.append(f"\nTarget (Table 10): 100% SHA-256 match, 0 hangs → {ok(allpass)}\n")


def compare(rows, out):
    out.append("## 3. RUFT vs Linux TCP (clean default path)\n")
    by = {}
    for r in rows:
        by.setdefault(r["system"], []).append(r)
    out.append("| System | Runs passed | Median goodput (Mbit/s) | 95% CI | Kernel-reported CC |")
    out.append("|---|---|---|---|---|")
    med = {}
    for s, rs in by.items():
        gp = [float(r["goodput_mbps"]) for r in rs if r["status"] == "PASS"]
        if gp:
            med[s] = statistics.median(gp)
            lo, hi = boot_ci(gp)
            ccs = ", ".join(sorted({r["cc_reported"] for r in rs if r["cc_reported"]})) or "–"
            out.append(f"| {s} | {len(gp)}/{len(rs)} | {med[s]:.2f} | [{lo:.2f}, {hi:.2f}] | {ccs} |")
        else:
            out.append(f"| {s} | 0/{len(rs)} | – | – | – |")
    if "ruft" in med and "cubic" in med:
        ratio = med["ruft"] / med["cubic"]
        out.append(f"\nRUFT / CUBIC median goodput = **{ratio:.2f}** (target ≥ {COMPETITIVE_MIN}) → "
                   f"{ok(ratio >= COMPETITIVE_MIN)}")
        out.append(f"\nLink utilisation of RUFT: {100 * med['ruft'] / CFG_RATE_MBPS:.1f}% of {CFG_RATE_MBPS:.0f} Mbit/s\n")


def main():
    out = ["# RUFT milestone test summary\n"]
    env = RES / "env.txt"
    if env.exists():
        out.append("Environment:\n\n```\n" + env.read_text().strip() + "\n```\n")
    found = False
    for name, fn in (("testbed.csv", testbed), ("probe.csv", probe), ("e0.csv", e0), ("compare.csv", compare)):
        rows = read(name)
        if rows:
            fn(rows, out)
            found = True
    if not found:
        sys.exit(f"No result CSVs in {RES}")
    text = "\n".join(out)
    (RES / "summary.md").write_text(text)
    print(text)


if __name__ == "__main__":
    main()
