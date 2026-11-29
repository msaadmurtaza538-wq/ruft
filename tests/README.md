# RUFT milestone tests (essential set)

Three tests that prove the RUFT baseline works on the emulated testbed:

| # | Script | Proves | Target (proposal) |
|---|---|---|---|
| 1 | `validate_testbed.sh` | The netem/tbf path really has the configured delay, jitter, loss and rate, and the netem queue never overflows | RTT 50 ± 2 ms, loss within sampling error, ≥ 18 of 20 Mbit/s, 0 netem drops under load (§6.1) |
| 1b | `validate_probe.sh` | One-way delay, jitter, reordering (netem `reorder 10%` profile) and Go timer error, measured with a UDP probe; offload state recorded | Delay 40 ± 2 ms, reordering within sampling error of 10%, timer error reported (M3) |
| 2 | `e0_correctness.sh` | RUFT delivers every file intact and always terminates | 100% SHA-256 match, 0 hangs (Table 10) |
| 3 | `compare_tcp.sh` | RUFT is in range of Linux TCP on the clean path | RUFT / CUBIC median goodput ≥ 0.8 (Table 10) |

## Setup (once)

Needs Linux with root (a VM is fine; WSL2 usually works too), plus:

```bash
sudo apt install iproute2 iperf3 ethtool iputils-ping python3
```

1. Copy this folder into your repo, e.g. `tests/milestone/`.
2. **Edit the marked block in `lib.sh`** so `ruft_recv` / `ruft_send` match your real CLI flags.
   The receiver must save the file under its original name in the given folder and exit after one transfer.
3. Build RUFT, then the TCP baseline:
   ```bash
   go build -o bin/ruft ./cmd/ruft          # your path
   cd tests/milestone/tcpfile && go build -o tcpfile . && cd -
   ```
4. Point at your binary if it isn't at `../bin/ruft` from this folder: `export RUFT_BIN=/full/path/to/ruft`.

## Run

Everything (about 10–15 minutes):

```bash
sudo -E ./run_all.sh
```

Or one at a time:

```bash
sudo ./validate_testbed.sh                                  # ~1 min
sudo ./validate_probe.sh                                    # ~1 min (build first: cd udpprobe && CGO_ENABLED=0 go build -o udpprobe .)
sudo ./e0_correctness.sh                                    # 7 sizes x 2 profiles x 3 reps
sudo SYSTEMS="ruft cubic reno bbr" ./compare_tcp.sh         # add bbr after: sudo modprobe tcp_bbr
python3 summarize.py                                        # writes results/summary.md
```

Useful options: `REPS=…`, `PROFILES="clean loss5 jitter15"`, `FILE_MB=20`, `TIMEOUT_S=…`.

To poke at the path by hand: `sudo ./testbed.sh up loss5`, then `sudo ip netns exec snd ping 10.0.3.2`, then `sudo ./testbed.sh down`.

## What to put in the milestone report

- The tables from `results/summary.md` (pass/fail is already computed).
- `results/env.txt`: commit hash, kernel, Go and tc versions.
- One raw proof per test: `results/testbed/clean_tc_stats.txt` (`dropped 0`), one ping output, one E0 send/recv log pair.
- Commit `results/` (except the large random test files, see `.gitignore`) and cite the commit hash.
- Report any FAIL or HANG rows as they are. Don't rerun until they pass.
