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
