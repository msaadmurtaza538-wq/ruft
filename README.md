# RUFT: Jitter-Robust Loss Recovery for Bulk File Transfer over UDP

**Course:** EE-353 Computer Networks (BESE-16A), NUST SEECS  
**Instructor:** Ali Hassan | **Lab Engineer:** Rafia Ahmad  
**Team Members:**
- **Muhammad Afrasyab Asif** (CMS ID: `540409`, Section: `BESE-16A`)
- **Muhammad Saad Murtaza** (CMS ID: `543326`, Section: `BESE-16A`)

RUFT is a QUIC-inspired reliable bulk file-transfer protocol over UDP written in Go. It implements and evaluates **C1 (QRW — Quantile-Tracking Reordering Window)**, an adaptive sender-side loss detector that learns path reordering delays from the 95th percentile of recent overtaken packets, against the standard **Packet Threshold (PT, 3-packet rule)** baseline and **Linux TCP CUBIC/Reno** on a validated `tc netem`/`tbf` testbed.

---

## Repository Structure

| Path | Description |
|---|---|
| `cmd/ruft/main.go` | CLI entry point (`ruft send` and `ruft recv`) and metrics CSV writer |
| `internal/ruft/protocol.go` | Wire encoding/decoding (`SYN`, `SYN_ACK`, `DATA`, `ACK`, `FIN`, `FIN_ACK`) |
| `internal/ruft/detector.go` | Pluggable loss detectors: `pt` (Packet Threshold) and `qrw` (C1 adaptive window) |
| `internal/ruft/sender.go` | Sender state machine: RFC 6298 RTO, AIMD congestion control, pacing, ground-truth spurious accounting |
| `internal/ruft/receiver.go` | Receiver state machine: `.part` atomic write, SHA-256 verification, `FIN_ACK` linger |
| `internal/ruft/ruft_test.go` | Unit tests for C1 window/feedback, edge file sizes (`0 B`–`250 KB`), and reordering proxy |
| `bin/ruft` | Compiled static Linux `amd64` RUFT binary |
| `tests/` | Linux `ip netns` + `tc netem`/`tbf` testbed (`testbed.sh`, `e0_correctness.sh`, `compare_tcp.sh`, `h1_experiment.sh`, `h1_stats.py`, `summarize.py`, `tcpfile/`, `udpprobe/`) |
| `tests/results/` | Saved Stage 3 experiment CSVs, qdisc stats, statistical summaries, and plots |
| `ruft_pilot.py` | Stage 2 Python feasibility pilot (`pilot_results.csv`, `afrasyab_run/`) |
| `docs/` | Milestone, testbed validation, and Stage 3 final research reports |

---

## User Manual

### 1. Required Software and Dependencies

- **OS / Kernel:** Linux (or Windows with **WSL2 Ubuntu**, kernel `6.x+` supporting `ip netns`, `veth`, `tc netem`, and `tc tbf`)
- **Go:** `go 1.26+` (for building from source and running unit tests)
- **Linux Networking Utilities** (required for testbed experiments):
  ```bash
  sudo apt update
  sudo apt install -y iproute2 iperf3 ethtool iputils-ping python3
  ```
- **Python 3.10+** (standard library only for `ruft_pilot.py`, `summarize.py`, and core `h1_stats.py`; optional `scipy` and `matplotlib` for exact SciPy Mann–Whitney U and PNG plot generation):
  ```bash
  sudo apt install -y python3-scipy python3-matplotlib   # optional for plots
  ```

---

### 2. Installation and Setup Procedure

1. Clone the repository and enter it (inside WSL2/Linux):
   ```bash
   git clone https://github.com/msaadmurtaza538-wq/ruft.git
   cd ruft
   ```
2. Run Go unit/integration tests and build the static `ruft` binary:
   ```bash
   go test -v ./...
   CGO_ENABLED=0 go build -o bin/ruft ./cmd/ruft
   ```
3. Build the testbed helper binaries (`tcpfile` and `udpprobe`) and ensure script permissions:
   ```bash
   (cd tests/tcpfile && CGO_ENABLED=0 go build -o tcpfile .)
   (cd tests/udpprobe && CGO_ENABLED=0 go build -o udpprobe .)
   chmod +x tests/*.sh tests/*.py bin/ruft
   ```

---

### 3. Dataset / Input Requirements

- **General transfer (`ruft send`):** Accepts **any binary or text file** of any size (`0` bytes up to tens of MiB). No external dataset download is needed.
- **Automated experiment suites:** `e0_correctness.sh`, `compare_tcp.sh`, and `h1_experiment.sh` automatically generate deterministic-size random binary payloads from `/dev/urandom` inside `tests/results/` (`0 B`, `1 B`, `1199 B`, `1200 B`, `1201 B`, `1 MiB + 17 B`, `5 MiB`, `10 MiB`, and `20 MiB`).

---

### 4. How to Run the Project

#### Quick Two-Terminal File Transfer (Localhost or LAN)

1. **Start the receiver** (specify listen address and output directory; saves under the original filename):
   ```bash
   ./bin/ruft recv --listen 127.0.0.1:9000 --out ./received_files
   ```
2. **Send a file** (uses C1/QRW loss detector and AIMD congestion control with pacing by default):
   ```bash
   ./bin/ruft send --to 127.0.0.1:9000 path/to/myfile.bin
   ```

#### Verify Integrity
```bash
sha256sum path/to/myfile.bin ./received_files/myfile.bin
```

---

### 5. Important Commands and Options

#### `ruft send` Flags
| Flag | Default | Description |
|---|---|---|
| `--to` | *(required)* | Receiver UDP `HOST:PORT` |
| `--detector` | `qrw` | Loss detector: `qrw` (or `c1`) for Quantile-Tracking Reordering Window, or `pt` for Packet Threshold (3-packet rule) |
| `--cc` | `aimd` | Congestion control: `aimd` (Slow Start + AIMD $\beta=0.7$) or `fixed` (constant `init-cwnd`) |
| `--chunk` | `1200` | Payload bytes per UDP packet |
| `--init-cwnd` | `10` | Initial congestion window (packets) |
| `--max-cwnd` | `512` | Maximum congestion window (packets) |
| `--pacing` | `true` | Enable smooth burst-capped inter-packet pacing |
| `--metrics-csv` | `""` | Optional CSV file path to append per-transfer metrics |
| `--profile` | `""` | Profile label written to `--metrics-csv` |
| `--rep` | `0` | Repetition index written to `--metrics-csv` |

#### `ruft recv` Flags
| Flag | Default | Description |
|---|---|---|
| `--listen` | *(required)* | Local UDP `HOST:PORT` to bind |
| `--out` | *(required)* | Directory where the verified file is saved under its original filename |

#### Testbed Scripts (`tests/`)
| Script | Purpose |
|---|---|
| `sudo ./testbed.sh up <profile>` | Creates 4 network namespaces (`snd`, `imp`, `btl`, `rcv`) with `tc netem` + `tc tbf` (`20 Mbit/s`, `125 kB`) and disables GSO/TSO/GRO |
| `sudo ./validate_testbed.sh` | Validates RTT (`50±2 ms`), jitter, loss, `18+ Mbit/s` bottleneck rate, and `0` netem queue drops |
| `sudo ./validate_probe.sh` | Probes one-way delay (`40±2 ms`), reordering (`10%` netem), and Go timer error |
| `sudo ./e0_correctness.sh` | Runs 42 edge-size transfers across `clean` and `loss5` checking 100% SHA-256 match and 0 hangs |
| `sudo ./compare_tcp.sh` | Compares RUFT vs Linux TCP CUBIC on 10 MiB clean-path transfers (10 reps, randomized order) |
| `sudo ./h1_experiment.sh` | Runs 80 paired `pt` vs `qrw` 5 MiB transfers across `clean`, `jitter15`, `loss1`, `reorder10` |
| `python3 ./h1_stats.py ./results` | Computes medians, 95% bootstrap CIs, Mann–Whitney U tests, and PNG charts |

---

### 6. Expected Output

- **Sender console output:**
  ```text
  detector=qrw cc=aimd bytes=10485760 seconds=4.8789 goodput_mbps=17.194 tx=8972 retx=233 spurious=0 reorder_rate=0.0000
  ```
- **Receiver console output:**
  ```text
  out=/tmp/out/file.bin bytes=10485760 arrivals=8972 reordered=0 sha256_ok=true
  ```
- **Testbed outputs in `tests/results/`:**
  - `summary.md`: Pass/fail tables for testbed validation, E0 correctness (`42/42 PASS`), and RUFT vs TCP CUBIC (`0.95× CUBIC`, `PASS`).
  - `h1.csv` and `h1_summary.md`: H1 evaluation showing `87.4%` spurious-retransmission reduction under `jitter15` ($p = 8.981\times 10^{-5}$) and `93.4%` reduction under `reorder10` ($p = 9.032\times 10^{-5}$).
  - `h1_spurious.png` and `h1_goodput.png`: Bar charts comparing `PT` vs `QRW`.

---

### 7. Reproducing All Experiments and Results

To reproduce the complete Stage 3 evaluation from scratch inside WSL2/Linux:

```bash
cd /mnt/c/Ruft/tests
sudo -E ./run_all.sh
sudo -E ./h1_experiment.sh
python3 ./h1_stats.py ./results
```

To reproduce the Stage 2 Python feasibility pilot:
```bash
python3 ruft_pilot.py
```
