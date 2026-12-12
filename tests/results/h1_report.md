# E2 results: spurious retransmissions under jitter and reordering

Generated 2026-12-12 14:13 by `analysis/stats.py`; 90 runs; bootstrap 10,000 resamples (seed 20261212).

## Run outcomes

| Profile | System | Runs | PASS | FAIL | HANG |
|---|---|---|---|---|---|
| clean | cubic | 10 | 10 | 0 | 0 |
| clean | pt | 10 | 10 | 0 | 0 |
| clean | qrw | 10 | 10 | 0 | 0 |
| jitter15 | cubic | 10 | 10 | 0 | 0 |
| jitter15 | pt | 10 | 10 | 0 | 0 |
| jitter15 | qrw | 10 | 10 | 0 | 0 |
| reorder10 | cubic | 10 | 10 | 0 | 0 |
| reorder10 | pt | 10 | 10 | 0 | 0 |
| reorder10 | qrw | 10 | 10 | 0 | 0 |

## Medians per cell (95% bootstrap CI)

| Profile | System | Spurious ratio | Spurious retx | Goodput, Mbit/s | Completion, s | Reordering rate |
|---|---|---|---|---|---|---|
| clean | TCP CUBIC | – | – | 18.19 [18.18, 18.20] | 4.612 [4.609, 4.614] | – |
| clean | RUFT-base (packet threshold) | 0.0000 [0.0000, 0.0000] | 0 [0, 0] | 11.73 [11.69, 11.74] | 7.153 [7.145, 7.177] | 0.000 [0.000, 0.000] |
| clean | RUFT-M1 (C1) | 0.0000 [0.0000, 0.0000] | 0 [0, 0] | 11.71 [11.67, 11.74] | 7.162 [7.145, 7.187] | 0.000 [0.000, 0.000] |
| jitter15 | TCP CUBIC | – | – | 7.28 [6.28, 8.20] | 11.526 [10.340, 13.624] | – |
| jitter15 | RUFT-base (packet threshold) | 0.8375 [0.8301, 0.8466] | 7318 [7254, 7398] | 9.19 [9.17, 9.23] | 9.127 [9.085, 9.148] | 0.926 [0.924, 0.927] |
| jitter15 | RUFT-M1 (C1) | 0.0953 [0.0923, 0.0994] | 832 [807, 869] | 10.93 [10.90, 11.01] | 7.676 [7.620, 7.694] | 0.896 [0.894, 0.898] |
| reorder10 | TCP CUBIC | – | – | 9.28 [8.86, 11.68] | 9.047 [7.181, 9.470] | – |
| reorder10 | RUFT-base (packet threshold) | 1.0655 [1.0324, 1.0879] | 9312 [9022, 9508] | 8.09 [8.03, 8.19] | 10.365 [10.239, 10.449] | 0.858 [0.856, 0.862] |
| reorder10 | RUFT-M1 (C1) | 0.9405 [0.9290, 0.9645] | 8220 [8118, 8428] | 8.70 [8.62, 8.76] | 9.640 [9.580, 9.730] | 0.891 [0.887, 0.892] |

## C1 against the baseline, per profile

One-sided Mann–Whitney U (H_a: C1 has fewer spurious retransmissions), relative reduction of the median spurious ratio with its 95% bootstrap CI, and relative change of median goodput.

| Profile | n (pt / qrw) | Median spurious ratio pt → qrw | Reduction [95% CI] | U | p (one-sided) | Goodput change [95% CI] |
|---|---|---|---|---|---|---|
| clean | 10 / 10 | 0.0000 → 0.0000 | n/a [n/a, n/a] | 50.0 | 1 | -0.1% [-0.5%, 0.2%] |
| jitter15 | 10 / 10 | 0.8375 → 0.0953 | 88.6% [88.1%, 89.0%] | 0.0 | 5.4e-06 | 18.9% [18.3%, 19.8%] |
| reorder10 | 10 / 10 | 1.0655 → 0.9405 | 11.7% [8.3%, 14.0%] | 0.0 | 5.4e-06 | 7.5% [5.7%, 8.7%] |

## H1 decision

- (a) Mann–Whitney U, one-sided: U = 0.0, p = 5.4e-06 → **significant** at α = 0.05
- (b) Reduction of median spurious ratio = 88.6%, 95% CI [88.1%, 89.0%] → **entirely above 50%**
- Guard (clean path): goodput change -0.1%, 95% CI [-0.5%, 0.2%] → lower bound **above −3%**

**H1 PASSES** (primary profile jitter15, n = 10 / 10 runs).

