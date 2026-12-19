# Stage 3 H1 Statistical Analysis (PT vs C1/QRW)

| Profile | Detector | N | Median retx | Median spurious | Median spurious ratio | Median time (s) | Median goodput (Mbit/s) [95% CI] |
|---|---|---|---|---|---|---|---|
| clean | pt | 10 | 239.0 | 0.0 | 0.00% | 2.508 | 16.72 [16.60, 16.73] |
| clean | qrw | 10 | 269.5 | 0.0 | 0.00% | 2.511 | 16.71 [16.36, 16.74] |
| jitter15 | pt | 10 | 586.0 | 586.0 | 11.82% | 31.598 | 1.33 [1.32, 1.33] |
| jitter15 | qrw | 10 | 66.0 | 66.0 | 1.49% | 20.724 | 2.02 [1.99, 2.07] |
| loss1 | pt | 10 | 51.5 | 0.0 | 0.00% | 10.734 | 3.91 [3.54, 4.37] |
| loss1 | qrw | 10 | 43.0 | 0.0 | 0.00% | 10.736 | 3.91 [3.44, 4.35] |
| reorder10 | pt | 10 | 282.0 | 282.0 | 6.06% | 17.281 | 2.43 [2.34, 2.50] |
| reorder10 | qrw | 10 | 17.5 | 17.5 | 0.40% | 9.898 | 4.24 [3.93, 4.35] |

## H1 Hypothesis Tests (Stage 2 Report §6 criteria)

- **jitter15**: spurious ratio median reduced from **11.82%** (PT) to **1.49%** (QRW) → **87.4% reduction** (95% bootstrap CI `[86.1%, 88.8%]`), one-sided Mann–Whitney `U = 0.0`, `p = 8.981e-05` → **PASS**
- **reorder10**: spurious ratio median reduced from **6.06%** (PT) to **0.40%** (QRW) → **93.4% reduction** (95% bootstrap CI `[92.0%, 94.6%]`), one-sided Mann–Whitney `U = 0.0`, `p = 9.032e-05` → **PASS**
- **clean path goodput**: PT median `16.72` Mbit/s vs QRW median `16.71` Mbit/s (`-0.10%`; target ≥ `-3.0%`) → **PASS**

Generated plots in `results`: h1_spurious.png, h1_goodput.png
