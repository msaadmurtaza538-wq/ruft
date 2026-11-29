# RUFT milestone test summary

Environment:

```
date: 2026-11-29T23:45:25+05:00
git commit: cdcf4f4f0feadf2d179f65950d18d21dbc27d2d7
git dirty: 6 changed files
kernel: 6.18.58.1-microsoft-standard-WSL2
go: go version go1.26.8 linux/amd64
tc: tc utility, iproute2-6.19.0, libbpf 1.6.3
iperf3: iperf 3.20 (cJSON 1.7.15)
cpu:  Intel(R) Core(TM) i7-6600U CPU @ 2.60GHz
tcp_congestion_control: cubic
tcp_available_congestion_control: reno cubic
tcp_sack: 1  tcp_recovery: 1
ruft binary: /mnt/c/Ruft/tests/milestone/../bin/ruft ()
```

## 1. Testbed validation

| Profile | RTT avg (ms) | Jitter: ping mdev (ms) vs σ | Loss: ping % vs configured | Netem drop ratio % | Rate (Mbit/s) | Netem queue overflow | Result |
|---|---|---|---|---|---|---|---|
| clean | 50.33 (target 50±2) | 2.04 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 18.80 (≥ 18) | 0 drops | PASS |
| loss1 | 50.34 (target 50±2) | 2.08 vs 0 | 0.60 vs 1 (±1.14) | 0.59 | – | – | PASS |
| loss5 | 50.34 (target 50±2) | 2.08 vs 0 | 5.20 vs 5 (±2.27) | 5.25 | – | – | PASS |
| jitter15 | 51.21 (target 50±2) | 15.08 vs 15 | 0.00 vs 0 (±0.21) | 0.00 | – | – | PASS |

## 3. RUFT vs Linux TCP (clean default path)

| System | Runs passed | Median goodput (Mbit/s) | 95% CI | Kernel-reported CC |
|---|---|---|---|---|
| cubic | 5/5 | 18.14 | [17.75, 18.14] | cubic |
| reno | 5/5 | 18.13 | [17.74, 18.14] | reno |