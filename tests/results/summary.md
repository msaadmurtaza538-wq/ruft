# RUFT milestone test summary

Environment:

```
date: 2026-12-18T23:36:55+05:00
git commit: 5d9715b10cabd789ba013b21f028a11ca182446f
git dirty: 13 changed files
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
ruft binary: /mnt/c/Ruft/tests/../bin/ruft (6b146555610951cb)
```

## 1. Testbed validation

| Profile | RTT avg (ms) | Jitter: ping mdev (ms) vs σ | Loss: ping % vs configured | Netem drop ratio % | Rate (Mbit/s) | Netem queue overflow | Result |
|---|---|---|---|---|---|---|---|
| clean | 50.33 (target 50±2) | 2.13 vs 0 | 0.00 vs 0 (±0.21) | 0.00 | 18.80 (≥ 18) | 0 drops | PASS |
| loss1 | 50.31 (target 50±2) | 1.98 vs 0 | 1.10 vs 1 (±1.14) | 1.09 | – | – | PASS |
| loss5 | 50.30 (target 50±2) | 1.95 vs 0 | 3.90 vs 5 (±2.27) | 3.87 | – | – | PASS |
| jitter15 | 50.69 (target 50±2) | 15.53 vs 15 | 0.00 vs 0 (±0.21) | 0.00 | – | – | PASS |

## 2. Correctness (E0 subset)

| Profile | Runs | PASS | FAIL | HANG | SHA-256 match | Result |
|---|---|---|---|---|---|---|
| clean | 21 | 21 | 0 | 0 | 21/21 | PASS |
| loss5 | 21 | 21 | 0 | 0 | 21/21 | PASS |

Target (Table 10): 100% SHA-256 match, 0 hangs → PASS

## 3. RUFT vs Linux TCP (clean default path)

| System | Runs passed | Median goodput (Mbit/s) | 95% CI | Kernel-reported CC |
|---|---|---|---|---|
| cubic | 10/10 | 18.15 | [18.14, 18.16] | cubic |
| ruft | 10/10 | 17.19 | [17.13, 17.21] | aimd |

RUFT / CUBIC median goodput = **0.95** (target ≥ 0.8) → PASS

Link utilisation of RUFT: 85.9% of 20 Mbit/s
