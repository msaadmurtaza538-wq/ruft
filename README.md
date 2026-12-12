# RUFT: Jitter-Robust Loss Recovery for Bulk File Transfer over UDP

Computer Networks project by **Muhammad Afrasyab Asif** (540409) and
**Muhammad Saad Murtaza** (543326).

RUFT is a QUIC-style reliable file-transfer protocol over UDP. We use it to test **C1**,
a loss detector that sets its waiting time from the measured packet-reordering delays,
against the classic packet-threshold rule and RFC 8985 (RACK).

## Repository contents

| File or folder | What it is |
|---|---|
| `README.md` | Project overview (this file) |
| `SAAD_SETUP.md` | Step-by-step setup guide for Saad |
| `AFRASYAB_SETUP.md` | Step-by-step setup guide for Afrasyab |
| `ruft_pilot.py` | Feasibility pilot script (Python 3.10+, standard library only) |
| `pilot_results.csv` | Saad's run: one row per run (32 rows) |
| `pilot_summary.txt` | Saad's run: medians per condition and environment details |
| `afrasyab_run/` | Afrasyab's independent re-run of the same pilot |
| `cmd/ruft/` | **RUFT in Go** — the `ruft send` / `ruft recv` command (Stage 3) |
| `internal/` | Protocol packages: `wire` (frames, CRC32), `rtt` (RFC 6298 timer), `lossdet` (PT baseline and C1), `sender`, `receiver`, `impair`, `e2e` tests |
| `cmd/ruftproxy/` | User-space impairment relay for quick checks without root (not the evaluation testbed) |
| `tests/` | Testbed (tc netem + tbf in network namespaces), validation, E0 correctness, TCP comparison, **E2 experiment** (`e2_reordering.sh`) |

## Feasibility pilot

`ruft_pilot.py` sends a 500-packet file (1,200-byte chunks) over real UDP sockets on the
computer's loopback interface, through a user-space proxy:

- Forward path: 40 ms delay, normal jitter (sigma = 0 or 15 ms), 0.5% random loss
- Reverse path: 10 ms delay, no loss
- Fixed window of 64 packets, one ACK per packet, no pacing, no congestion control

It compares two loss detectors over 8 paired seeds per condition (32 runs in total):

- **PT (packet threshold):** a packet is declared lost once 3 later-sent packets are
  acknowledged.
- **QRW (C1, quantile-tracking reordering window):** a packet is declared lost once its
  age exceeds the latest RTT plus a reordering window set from the 95th percentile of
  measured reordering delays.

A retransmission counts as **spurious** when an earlier transmission of the same chunk
had already reached the receiver. This is taken from the receiver's own log, not
estimated by the sender.

### How to run

```
python ruft_pilot.py
```

It finishes in under a minute and writes `pilot_results.csv` and `pilot_summary.txt`
into the current folder. Optional settings: `--seeds 8`, `--sigmas 0 15`,
`--packets 500`, `--window 64`.

### Results

**Run 1: Saad's laptop** (28 November 2026, Windows 10, Python 3.12.11, commit c15a956)

| Jitter sigma | Detector | Median retransmissions | Median spurious | Median time (s) |
|---|---|---|---|---|
| 0 ms | PT | 2.5 | 0 | 0.446 |
| 0 ms | QRW (C1) | 2.5 | 0 | 0.450 |
| 15 ms | PT | 430.5 | 427.5 | 0.565 |
| 15 ms | QRW (C1) | 68 | 65.5 | 0.498 |

SHA-256 matched in 32 of 32 transfers. At sigma = 15 ms, C1 had 85% fewer spurious
retransmissions than PT.

**Run 2: Afrasyab's laptop:** see `afrasyab_run/pilot_summary.txt`.

> **Limits.** This is a feasibility pilot, not evidence for our hypotheses. Eight seeds
> support no statistical claim, and absolute counts are inflated because the pilot has no
> pacing or congestion control. H1 is tested later in the full E2 experiment.

## How we work

We both **pull before starting** and **push when finished**:

```
git pull
git add .
git commit -m "Short description of what changed"
git push
```

Commit messages say what changed (`Add RTO timer to sender`, not `update`). We never
commit passwords, tokens or files over 50 MB.


## RUFT in Go (Stage 3)

### Build and test

```bash
go build -o bin/ruft ./cmd/ruft               # the protocol
(cd tests/tcpfile && go build -o tcpfile .)   # Linux TCP baseline
go test ./...                                 # unit + end-to-end tests (about 10 s)
go test ./internal/wire -fuzz=FuzzDecode -fuzztime=60s   # fuzz the frame parser
```

### Use

```bash
ruft recv --listen 10.0.3.2:9000 --out DIR
ruft send --to 10.0.3.2:9000 --detector pt  FILE    # RUFT-base (baseline)
ruft send --to 10.0.3.2:9000 --detector qrw FILE    # RUFT-M1 (C1)
```

Each side prints one `RESULT key=value …` line. The receiver's `spurious_rx` is the
ground truth for H1: a retransmitted chunk that arrives when the receiver already holds it.
Optional: `--stats FILE.json`, `--trace FILE.csv` (sender loss events), `-v` (log).
Exit codes: 0 verified transfer, 1 error, 2 sender got no FIN-ACK.

### What is implemented

| Area | Implementation |
|---|---|
| Frames | Proposal Table 4: 24-byte header, CRC32 on every packet, DATA ≤ 1,200 B, ACK with up to 32 packet-number ranges and ACK delay, SYN / SYN-ACK / FIN / FIN-ACK |
| Handshake and teardown | Random 64-bit connection ID; 6 SYN attempts (≈ 12.6 s); SHA-256 in FIN; FIN-ACK OK or MISMATCH; receiver lingers and answers repeated FINs; file kept as `.part` until the digest matches |
| Reliability | New packet number per transmission (unambiguous RTT samples); RFC 6298 RTO (floor 200 ms, backoff, abort after 8 RTOs in a row) |
| ACK policy | Every second packet, at once on a gap or reordering, at most 25 ms delay |
| Flow control | Receiver advertises a chunk limit (default 4,096 chunks) |
| Window | Fixed 64 packets ≈ 77 kB, below the 125 kB BDP of the default path, so no congestive loss; congestion control is outside the Stage 3 scope |
| Loss detection | `pt`: lost once 3 later-sent packets are acknowledged. `qrw` (C1): lost once overtaken and older than latest RTT + reo_wnd, reo_wnd = clamp(1.1 × q95 of the last 128 reordering delays, min_RTT/8, SRTT), min_RTT/4 below 8 samples, +25 % feedback on spurious declarations, decay after 32 quiet RTTs |
| Security | File name reduced to a base name and written only in the output directory; packets from other connection IDs dropped; frame parser fuzzed |

### Stage 3 experiment (H1)

```bash
cd tests
sudo ./validate_testbed.sh                 # T1: testbed still matches its configuration
sudo PROFILES="clean loss5" REPS=3 ./e0_correctness.sh    # E0 subset: correctness
sudo ./e2_reordering.sh                    # E2: pt vs qrw vs TCP CUBIC, 3 profiles x 10 reps
```

`results/e2.csv` has one row per run (spurious retransmissions, goodput, reordering rate).
