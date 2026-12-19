# RUFT: Jitter-Robust Loss Recovery for Bulk File Transfer over UDP

**National University of Sciences and Technology (NUST) — School of Electrical Engineering and Computer Science (SEECS)**  
**Course:** EE-353: Computer Networks | **Class:** BESE-16AB | **Instructor:** Ali Hassan | **Lab Engineer:** Rafia Ahmad  
**Submission:** Stage 3 Final Research Report | **Date:** December 18, 2026 | **Repository:** https://github.com/msaadmurtaza538-wq/ruft

| Student Name | CMS ID | Section | Primary Contributions |
|---|---|---|---|
| Muhammad Afrasyab Asif | 540409 | BESE-16A | Pilot replication, protocol testing, testbed verification, statistical analysis & documentation |
| Muhammad Saad Murtaza | 543326 | BESE-16A | RUFT protocol design, Go implementation, C1 detector, `tc netem` harness & evaluation |

---

## 1. Abstract

Standard transport loss detectors such as the three-packet reordering threshold (RFC 5681 / RFC 9002) misclassify delayed, out-of-order packets on high-jitter links as packet losses, triggering spurious retransmissions and unnecessary congestion-window reductions. We present **RUFT**, a QUIC-inspired reliable bulk file-transfer protocol over UDP implemented in Go, featuring **C1 (QRW — Quantile-Tracking Reordering Window)**: an adaptive sender-side loss detector that sets its waiting window to $1.1\times$ the 95th percentile of the last 128 observed reordering delays, bounded by $[\mathrm{RTT}_{\min}/8, \mathrm{SRTT}]$, with a +25% delay penalty when a premature loss declaration is refuted by a returning acknowledgment. Evaluated on a validated four-namespace Linux `tc netem`/`tbf` testbed (50 ms RTT, 20 Mbit/s bottleneck, 125 kB queue, offloads disabled), RUFT achieves **42/42 (100%) SHA-256 integrity** with zero hangs across `0 B`–`20 MiB` edge files and reaches **17.19 Mbit/s** clean-path median goodput (**0.95×** Linux TCP CUBIC's 18.15 Mbit/s). In an 80-run paired H1 evaluation (10 repeats/cell), C1 reduces the median spurious-retransmission ratio from **11.82% to 1.49%** under 15 ms normal jitter (**87.4% reduction**, 95% bootstrap CI `[86.1%, 88.8%]`, one-sided Mann–Whitney $U = 0.0$, $p = 8.98\times 10^{-5}$) and from **6.06% to 0.40%** under 10% packet reordering (**93.4% reduction**, $p = 9.03\times 10^{-5}$), while improving jittered goodput by 52.4% and keeping clean-path goodput within `-0.10%` of baseline.

---

## 2. Introduction

Modern wireless, cellular, and virtualized links introduce variable queueing and timing variance, causing packet jitter and out-of-order delivery. Count-based loss triggers—declaring a packet lost once three subsequent packets are acknowledged—misinterpret out-of-order arrivals as drops whenever reordering depth exceeds three packets. Each false loss declaration causes a dual penalty: wasted bandwidth from spurious retransmissions and unnecessary congestion-window (`cwnd`) reductions.

This report completes Stage 3 of our three-stage research pipeline: Stage 1 established the problem and literature gap; Stage 2 validated a 64-run Python feasibility pilot (`ruft_pilot.py`) and the Linux `tc netem`/`tbf` testbed; Stage 3 delivers the full Go RUFT implementation with Slow Start/AIMD congestion control and pacing, executes E0 correctness, TCP competitiveness, and 80-run H1 experiments, and establishes statistical proof.

## 3. Problem Statement and Motivation

On paths with delay variance ($\sigma = 15\text{ ms}$ normal jitter around 40 ms forward delay) or explicit reordering (10% packet overtaking), our `udpprobe` measurements show **39.9%** of packets are overtaken by later packets even with zero wire drops. The problem solved is: *How can a sender-side UDP bulk transfer protocol distinguish true packet loss from delay-induced packet reordering in real time, suppressing spurious retransmissions and preserving throughput while maintaining fast true-loss recovery and TCP-competitive clean-path goodput?*

## 4. Related Work

Transport loss detection evolved from fixed 3-DupACK counting in RFC 5681 [1] and RFC 6298 retransmission timers [2] toward spurious-RTO detection in F-RTO (RFC 5682) [3] and timestamp-based recovery in TCP RACK-TLP (RFC 8985) [4]. QUIC (RFC 9000, RFC 9002) [5], [6] removes retransmission ambiguity via monotonic packet numbers but retains a three-packet threshold (`kPacketThreshold = 3`) paired with a $9/8 \cdot \mathrm{RTT}$ timer. De Coninck [7] analyzed how heavy reordering in Multipath QUIC triggers ACK bloat and spurious retransmissions unless packet-number spaces or reordering heuristics adapt, while Linux TCP CUBIC (RFC 9438) [8] relies on kernel RACK-TLP. Rather than fixed thresholds or coarse step inflation, RUFT's C1 tracks the empirical 95th percentile of recent reordering delays online in $O(1)$ space.

| Approach / Standard | Year | Loss Trigger | Reordering Adaptation | Target / Context | Key Limitation Addressed by RUFT-C1 |
|---|---|---|---|---|---|
| TCP NewReno (RFC 5681) [1] | 2009 | 3 DupACKs + RTO (RFC 6298 [2]) | None (static threshold = 3) | General wired Internet | False fast retransmits & `cwnd` cuts under jitter > 3 pkts |
| F-RTO (RFC 5682) [3] | 2009 | Post-RTO ACK pattern | Detects spurious RTOs post-hoc | Wireless handoffs / spikes | Reactive to RTO only; does not prevent 3-DupACK triggers |
| TCP RACK-TLP (RFC 8985) [4] | 2021 | Time elapsed since later ACK | `min_rtt/4` step inflation | Linux TCP (with CUBIC [8]) | Coarse step growth rather than path delay-distribution quantile |
| QUIC Recovery (RFC 9002) [6] | 2021 | `kPacketThreshold=3` or 9/8 RTT | Fixed 9/8 RTT or step bump | QUIC over UDP | Packet threshold still fires when jitter > 3-pkt spacing |
| MP-QUIC Analysis (De Coninck) [7] | 2022 | Per-path vs global PN spaces | Path-separated ACK ranges | Multipath heterogeneous links | Requires multipath framing; single-path jitter remains exposed |
| **RUFT-C1 / QRW (Proposed)** | **2026** | **Overtaken & age > RTT + $W_{q95}$** | **$1.1 \times Q_{0.95}(128)$ + 25% feedback** | **Bulk UDP transfer over jittery links** | **Eliminates packet-count trigger; tunes wait time to path tail** |

## 5. Existing Approach

1. **Packet Threshold (PT, RFC 5681 / RFC 9002 baseline):** Implemented inside the identical Go RUFT engine (`--detector pt`). Declares packet `q` lost once `q.laterAcked >= 3`. At 20 Mbit/s (~0.49 ms/packet), 15 ms jitter easily shifts a packet behind 10–30 later packets, causing severe spurious retransmissions.
2. **Linux Kernel TCP CUBIC & Reno (RFC 9438):** Measured via `tests/tcpfile` with `TCP_CONGESTION` verified via `getsockopt`, achieving 18.15 Mbit/s (CUBIC) and 18.13 Mbit/s (Reno) median clean-path goodput.

## 6. Proposed Methodology (RUFT + C1/QRW)

RUFT assigns every transmission a monotonic 64-bit packet number `pn` and 32-bit `chunkIdx`. When packet `q` is first overtaken by a later ACK (`q.laterAcked` transitions from 0 to 1), `t_overtaken(q)` is recorded. When `q`'s own ACK arrives at `t_ack`, delay `d = t_ack - t_overtaken(q)` (inflated by `1.25 * d` if `q` had already been wrongly declared lost) is pushed into a 128-entry FIFO window $S$. Once $|S| \ge 8$ (defaulting to $\mathrm{RTT}_{\min}/4$ during warmup):

$$W = \min\!\left(\max\!\left(1.1 \cdot Q_{0.95}(S),\ \frac{\mathrm{RTT}_{\min}}{8}\right),\ \mathrm{SRTT}\right)$$

Packet `q` is declared lost iff `q.laterAcked > 0` and `t_now - t_sent(q) > latestRTT + W`. Un-overtaken tail losses are caught by RFC 6298 RTO (`max(200 ms, SRTT + 4*RTTVAR)`). Slow Start + AIMD ($\beta = 0.7$, floor `minCwnd = 8`, single cut per recovery epoch) and burst-capped pacing (`2 ms` burst allowance) maintain near-line-rate utilization on the 125 kB `tc tbf` bottleneck.

## 7. Implementation and Experimental Setup

- **Go Implementation:** `cmd/ruft/main.go` and `internal/ruft/{protocol,detector,sender,receiver}.go` (~900 LOC), compiled with `go1.26.8 linux/amd64`.
- **Testbed Architecture:** Four Linux network namespaces (`snd` $\to$ `imp` $\to$ `btl` $\to$ `rcv`) on WSL2 (`6.18.58.1-microsoft-standard-WSL2`, Intel Core i7-6600U @ 2.60 GHz) with GSO/TSO/GRO disabled via `ethtool`, `tc netem` on `rf-i1` (40 ms forward delay + profile impairment), `tc tbf` on `rf-b1` (20 Mbit/s, 125 kB queue), and 10 ms reverse delay.

![RUFT System and Testbed Architecture](figures/fig1_architecture.png)

## 8. Results and Analysis

- **Testbed Validation:** `clean` (50.33 ms RTT, 18.80 Mbit/s, 0 netem drops), `loss1` (1.10%), `loss5` (3.90%), and `jitter15` (15.53 ms mdev) all passed.
- **E0 Correctness (`e0_correctness.sh`):** **42/42 PASS** (`clean` 21/21, `loss5` 21/21) across sizes `0 B` to `20 MiB` (`20,971,520 B` in `9.459s` clean and `99.077s` at 5% loss), 100% SHA-256 match, 0 hangs, 0 `.part` leftovers.
- **H1 Evaluation (`h1_experiment.sh` & `h1_stats.py`):**

| Profile | Detector | Med. TX | Med. Retx | Med. Spurious | Spurious Ratio | Med. Time (s) | Med. Goodput [95% CI] | H1 Test Result |
|---|---|---:|---:|---:|---:|---:|---|---|
| `clean` | PT | 4,609.0 | 239.0 | 0.0 | 0.00% | 2.508 | 16.72 [16.60, 16.73] | Goodput diff `-0.10%` (`>= -3%`) **PASS** |
| `clean` | C1 / QRW | 4,639.5 | 269.5 | 0.0 | 0.00% | 2.511 | 16.71 [16.36, 16.74] | |
| `loss1` | PT | 4,421.5 | 51.5 | 0.0 | 0.00% | 10.734 | 3.91 [3.54, 4.37] | 0 spurious on true loss; parity |
| `loss1` | C1 / QRW | 4,413.0 | 43.0 | 0.0 | 0.00% | 10.736 | 3.91 [3.44, 4.35] | |
| `jitter15` | PT | 4,956.0 | 586.0 | 586.0 | 11.82% | 31.598 | 1.33 [1.32, 1.33] | `-87.4%` `[86.1, 88.8%]`, $p=8.98\times 10^{-5}$ **PASS** |
| `jitter15` | C1 / QRW | 4,436.0 | 66.0 | 66.0 | 1.49% | 20.724 | 2.02 [1.99, 2.07] | |
| `reorder10` | PT | 4,652.0 | 282.0 | 282.0 | 6.06% | 17.281 | 2.43 [2.34, 2.50] | `-93.4%` `[92.0, 94.6%]`, $p=9.03\times 10^{-5}$ **PASS** |
| `reorder10` | C1 / QRW | 4,387.5 | 17.5 | 17.5 | 0.40% | 9.898 | 4.24 [3.93, 4.35] | |

`tc` qdisc counters verified **0 physical packet drops** on `jitter15` and `reorder10`, confirming 100% of retransmissions under both profiles were spurious.

![Spurious Retransmissions PT vs C1/QRW](figures/fig2_h1_spurious.png)

## 9. Comparison with Existing Approaches

On 10 MiB clean-path transfers (`compare_tcp.sh`, 10 randomized pairs), RUFT C1/QRW reached **17.19 Mbit/s** (`[17.13, 17.21]`, 85.9% utilization) versus Linux TCP CUBIC's **18.15 Mbit/s** (`[18.14, 18.16]`), achieving a **0.95× ratio** (target $\ge 0.80$).

![Goodput Comparison RUFT vs TCP CUBIC and Impairments](figures/fig3_goodput_tcp.png)

## 10. Conclusion

RUFT with C1/QRW achieved 100% E0 correctness (42/42), 95% of Linux TCP CUBIC clean-path goodput, and statistically significant spurious-retransmission reductions of **87.4%** under 15 ms jitter ($p = 8.98\times 10^{-5}$) and **93.4%** under 10% reordering ($p = 9.03\times 10^{-5}$) with only `-0.10%` clean-path difference. Future work will benchmark C1 directly against RFC 8985 RACK-TLP and `quic-go` under multi-flow cross-traffic on bare-metal Linux.

## 11. References

1. M. Allman, V. Paxson, and E. Blanton, "TCP Congestion Control," IETF RFC 5681, Sept. 2009.
2. V. Paxson, M. Allman, J. Chu, and M. Sargent, "Computing TCP's Retransmission Timer," IETF RFC 6298, June 2011.
3. P. Sarolahti, M. Kojo, K. Yamamoto, and M. Hata, "Forward RTO-Recovery (F-RTO): An Algorithm for Detecting Spurious Retransmission Timeouts with TCP," IETF RFC 5682, Sept. 2009.
4. Y. Cheng, N. Cardwell, N. Dukkipati, and P. Jha, "The RACK-TLP Loss Detection Algorithm for TCP," IETF RFC 8985, Feb. 2021.
5. J. Iyengar and M. Thomson, "QUIC: A UDP-Based Multiplexed and Secure Transport," IETF RFC 9000, May 2021.
6. J. Iyengar and I. Swett, "QUIC Loss Detection and Congestion Control," IETF RFC 9002, May 2021.
7. Q. De Coninck, "The Packet Number Space Debate in Multipath QUIC," *ACM SIGCOMM Comput. Commun. Rev.*, 2022.
8. L. Xu, S. Ha, I. Rhee, V. Goel, and L. Eggert, "CUBIC for Fast and Long-Distance Networks," IETF RFC 9438, Aug. 2023.
