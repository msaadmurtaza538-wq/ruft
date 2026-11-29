# RUFT milestone test summary

Environment:

```
date: 2026-11-30T00:01:00+05:00
git commit: 9a12b940852f382a8dc6f0eca772671e1368562a
git dirty: 25 changed files
kernel: 6.18.58.1-microsoft-standard-WSL2
go: go version go1.26.8 linux/amd64
tc: tc utility, iproute2-6.19.0, libbpf 1.6.3
iperf3: iperf 3.20 (cJSON 1.7.15)
cpu:  Intel(R) Core(TM) i7-6600U CPU @ 2.60GHz
tcp_congestion_control: cubic
tcp_available_congestion_control: reno cubic
tcp_sack: 1  tcp_recovery: 1
cpus visible: 4
cpu pinning: none (processes not pinned; WSL2 vCPUs are not physical cores)
offloads: GSO/TSO/GRO disabled on every testbed veth by testbed.sh; verified state in results/testbed/offloads.txt
ruft binary: /mnt/c/Ruft/tests/milestone/../bin/ruft ()
```

## 1. Testbed validation

| Profile | RTT avg (ms) | Jitter: ping mdev (ms) vs σ | Loss: ping % vs configured | Netem drop ratio % | Rate (Mbit/s) | Netem queue overflow | Result |
|---|---|---|---|---|---|---|---|
| clean | 50.33 (target 50±2) | 2.04 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 18.80 (≥ 18) | 0 drops | PASS |
| loss1 | 50.34 (target 50±2) | 2.08 vs 0 | 0.60 vs 1 (±1.14) | 0.59 | – | – | PASS |
| loss5 | 50.34 (target 50±2) | 2.08 vs 0 | 5.20 vs 5 (±2.27) | 5.25 | – | – | PASS |
| jitter15 | 51.21 (target 50±2) | 15.08 vs 15 | 0.00 vs 0 (±0.21) | 0.00 | – | – | PASS |

## 1b. Path probe: one-way delay, reordering, timer error

| Profile | Loss % vs configured | One-way delay median (ms) | Delay std (ms) vs σ | Reordering: overtaking % vs configured | Overtaken % | Timer error p50 / p99 / max (µs) | Result |
|---|---|---|---|---|---|---|---|
| clean | 0.00 vs 0 (±0.21) | 40.22 (target 40±2) | 2.33 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 566 / 1175 / 1409 | PASS |
| loss1 | 0.90 vs 1 (±1.14) | 40.22 (target 40±2) | 2.36 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 539 / 1151 / 1189 | PASS |
| loss5 | 5.20 vs 5 (±2.27) | 40.22 (target 40±2) | 2.41 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 567 / 1137 / 1298 | PASS |
| jitter15 | 0.00 vs 0 (±0.21) | 40.58 (target 40±2) | 14.60 vs 15 | 40.30 (from jitter; none configured) | 39.90 | 591 / 1150 / 1413 | PASS |
| reorder10 | 0.00 vs 0 (±0.21) | 40.21 (target 40±2) | 12.29 vs 0 | 10.00 vs 10 (±3.05) | 26.60 | 561 / 1136 / 1567 | PASS |

Overtaking = share of packets that arrived before an earlier-sent packet (what netem `reorder` sets). Overtaken = share of packets that arrived after a later-sent one (the proposal's reordering rate). Timer error = how late Go's sleep-based send schedule fired; reported, no pass/fail.

## 3. RUFT vs Linux TCP (clean default path)

| System | Runs passed | Median goodput (Mbit/s) | 95% CI | Kernel-reported CC |
|---|---|---|---|---|
| cubic | 5/5 | 18.14 | [17.75, 18.14] | cubic |
| reno | 5/5 | 18.13 | [17.74, 18.14] | reno |