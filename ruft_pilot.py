#!/usr/bin/env python3
"""
RUFT feasibility pilot
======================

Compares two loss detectors for reliable file transfer over UDP:

  PT   packet threshold: a packet is declared lost once 3 packets sent
       after it have been acknowledged (classic fast-retransmit rule).
  QRW  quantile-tracking reordering window (C1 idea): a packet is declared
       lost once it has been overtaken AND its age exceeds
       latest RTT + reo_wnd, where reo_wnd is set from the 95th percentile
       of measured reordering delays.

Setup (everything runs on this computer, over real UDP sockets on 127.0.0.1):

  sender  --->  impairment proxy  --->  receiver
          <---  (ACK path)        <---

  Forward path: 40 ms delay + normal jitter (sigma), 0.5% random loss.
  Reverse path: 10 ms delay, no loss.
  File: 500 chunks x 1,200 bytes. Fixed window of 64 packets, one ACK per
  packet, no pacing, no congestion control.

Every transmission (retransmissions included) gets a new packet number, so
a retransmission is "spurious" when an earlier transmission of the same
chunk did reach the receiver. This is measured from the receiver's own log
(ground truth), not guessed by the sender.

This is a feasibility pilot, not evidence for any hypothesis: 8 seeds per
condition support no statistical claim, and absolute numbers are inflated
by the missing pacing and congestion control.

Usage (Windows, macOS or Linux, Python 3.10+, standard library only):

  python ruft_pilot.py

Options: --seeds 8  --sigmas 0 15  --packets 500  --window 64
Outputs: pilot_results.csv (one row per run) and pilot_summary.txt
"""

import argparse
import csv
import hashlib
import heapq
import platform
import random
import select
import socket
import statistics
import struct
import sys
import threading
import time
from collections import deque
from datetime import datetime

# ---------------------------------------------------------------- constants
DATA, ACK = 1, 2
DATA_HDR = struct.Struct("!BQI")  # type, packet number, chunk index
ACK_HDR = struct.Struct("!BQ")    # type, acknowledged packet number
CHUNK_SIZE = 1200

FWD_DELAY = 0.040   # s, forward one-way delay
REV_DELAY = 0.010   # s, reverse one-way delay
LOSS_RATE = 0.005   # forward random loss
RTO_MIN = 0.200     # s, RFC 6298 floor used by RUFT
RUN_TIMEOUT = 60.0  # s, a run that takes longer is recorded as failed
DRAIN_TIME = 0.4    # s, wait for late packets before reading receiver log


def enable_fine_timers():
    """Ask Windows for 1 ms timer resolution (default is about 15.6 ms)."""
    if sys.platform == "win32":
        try:
            import ctypes
            ctypes.windll.winmm.timeBeginPeriod(1)
        except Exception:
            pass


def make_socket():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    for opt in (socket.SO_RCVBUF, socket.SO_SNDBUF):
        try:
            s.setsockopt(socket.SOL_SOCKET, opt, 4 * 1024 * 1024)
        except OSError:
            pass
    # On Windows, stop ICMP "port unreachable" from breaking recvfrom().
    if hasattr(socket, "SIO_UDP_CONNRESET"):
        try:
            s.ioctl(socket.SIO_UDP_CONNRESET, False)
        except (OSError, ValueError):
            pass
    s.bind(("127.0.0.1", 0))
    s.setblocking(False)
    return s


def drain(sock):
    """Yield every datagram currently waiting on a non-blocking socket."""
    while True:
        try:
            data, addr = sock.recvfrom(65535)
        except (BlockingIOError, InterruptedError):
            return
        except OSError:
            return
        yield data, addr


# ------------------------------------------------------- impairment proxy
class Proxy(threading.Thread):
    """User-space stand-in for tc netem: delay, normal jitter, random loss.

    A delayed packet may be overtaken by a later one, so jitter also causes
    reordering, exactly as with netem.
    """

    def __init__(self, seed, sigma):
        super().__init__(daemon=True)
        self.sock = make_socket()
        self.addr = self.sock.getsockname()
        self.rng = random.Random(seed)
        self.sigma = sigma
        self.sender_addr = None
        self.receiver_addr = None
        self.heap = []
        self.seq = 0
        self.drops = 0
        self.forwarded = 0
        self.stop_event = threading.Event()

    def _schedule(self, when, data, dest):
        heapq.heappush(self.heap, (when, self.seq, data, dest))
        self.seq += 1

    def run(self):
        while not self.stop_event.is_set():
            now = time.perf_counter()
            while self.heap and self.heap[0][0] <= now:
                _, _, data, dest = heapq.heappop(self.heap)
                try:
                    self.sock.sendto(data, dest)
                except OSError:
                    pass
            wait = 0.001
            if self.heap:
                wait = max(0.0, min(wait, self.heap[0][0] - now))
            readable, _, _ = select.select([self.sock], [], [], wait)
            if not readable:
                continue
            now = time.perf_counter()
            for data, addr in drain(self.sock):
                if addr == self.sender_addr:
                    if self.rng.random() < LOSS_RATE:
                        self.drops += 1
                        continue
                    delay = max(0.0, self.rng.gauss(FWD_DELAY, self.sigma))
                    self.forwarded += 1
                    self._schedule(now + delay, data, self.receiver_addr)
                elif addr == self.receiver_addr:
                    self._schedule(now + REV_DELAY, data, self.sender_addr)

    def stop(self):
        self.stop_event.set()
        self.join(timeout=2)
        self.sock.close()


# --------------------------------------------------------------- receiver
class Receiver(threading.Thread):
    """Stores chunks, ACKs every packet at once, logs every packet number."""

    def __init__(self, n_chunks, proxy_addr):
        super().__init__(daemon=True)
        self.sock = make_socket()
        self.addr = self.sock.getsockname()
        self.proxy_addr = proxy_addr
        self.chunks = [None] * n_chunks
        self.received_pns = set()
        self.arrivals = 0
        self.reordered = 0
        self.max_pn = -1
        self.stop_event = threading.Event()

    def run(self):
        while not self.stop_event.is_set():
            readable, _, _ = select.select([self.sock], [], [], 0.005)
            if not readable:
                continue
            for data, _ in drain(self.sock):
                if len(data) < DATA_HDR.size or data[0] != DATA:
                    continue
                _, pn, idx = DATA_HDR.unpack_from(data)
                self.arrivals += 1
                if pn < self.max_pn:
                    self.reordered += 1
                self.max_pn = max(self.max_pn, pn)
                self.received_pns.add(pn)
                if 0 <= idx < len(self.chunks) and self.chunks[idx] is None:
                    self.chunks[idx] = data[DATA_HDR.size:]
                try:
                    self.sock.sendto(ACK_HDR.pack(ACK, pn), self.proxy_addr)
                except OSError:
                    pass

    def stop(self):
        self.stop_event.set()
        self.join(timeout=2)
        self.sock.close()


# ----------------------------------------------------------------- sender
class Sent:
    __slots__ = ("chunk", "sent", "retx", "acked", "lost", "later_acked",
                 "overtaken_at")

    def __init__(self, chunk, sent, retx):
        self.chunk = chunk
        self.sent = sent
        self.retx = retx
        self.acked = False
        self.lost = False
        self.later_acked = 0
        self.overtaken_at = None


def q95(values):
    ordered = sorted(values)
    return ordered[int(0.95 * (len(ordered) - 1))]


def run_sender(sock, proxy_addr, chunks, detector, window):
    """Send all chunks reliably. Returns (packets dict, completion time)."""
    n = len(chunks)
    acked = [False] * n
    n_acked = 0
    pending = deque(range(n))
    retx_queue = deque()
    pkts = {}
    outstanding = set()
    next_pn = 0

    srtt = rttvar = latest_rtt = None
    min_rtt = float("inf")
    rto = 1.0
    samples = deque(maxlen=128)  # reordering delays for QRW

    def declare_lost(pn):
        p = pkts[pn]
        outstanding.discard(pn)
        p.lost = True
        if not acked[p.chunk]:
            retx_queue.append(p.chunk)

    start = time.perf_counter()
    while n_acked < n:
        now = time.perf_counter()
        if now - start > RUN_TIMEOUT:
            return pkts, None

        # 1. Process ACKs.
        for data, _ in drain(sock):
            if len(data) < ACK_HDR.size or data[0] != ACK:
                continue
            _, pn = ACK_HDR.unpack_from(data)
            p = pkts.get(pn)
            if p is None or p.acked:
                continue
            p.acked = True
            rtt = now - p.sent
            latest_rtt = rtt
            min_rtt = min(min_rtt, rtt)
            if srtt is None:
                srtt, rttvar = rtt, rtt / 2
            else:
                rttvar = 0.75 * rttvar + 0.25 * abs(srtt - rtt)
                srtt = 0.875 * srtt + 0.125 * rtt
            rto = max(RTO_MIN, srtt + 4 * rttvar)

            # C1 sampling: how long this overtaken packet trailed the first
            # ACK of a later-sent packet; inflated by 25% if we had already
            # (wrongly) declared it lost.
            if p.overtaken_at is not None:
                delay = now - p.overtaken_at
                samples.append(1.25 * delay if p.lost else delay)

            outstanding.discard(pn)
            if not acked[p.chunk]:
                acked[p.chunk] = True
                n_acked += 1
            for q in outstanding:
                if q < pn:
                    pq = pkts[q]
                    pq.later_acked += 1
                    if pq.overtaken_at is None:
                        pq.overtaken_at = now

        # 2. Loss detection.
        if latest_rtt is not None:
            if detector == "QRW":
                if len(samples) < 8:
                    reo_wnd = min_rtt / 4
                else:
                    reo_wnd = min(max(1.1 * q95(samples), min_rtt / 8), srtt)
            for q in sorted(outstanding):
                pq = pkts[q]
                if pq.later_acked == 0:
                    continue
                if detector == "PT":
                    if pq.later_acked >= 3:
                        declare_lost(q)
                elif now - pq.sent > latest_rtt + reo_wnd:
                    declare_lost(q)

        # 3. Retransmission timeout on the oldest packet in flight.
        if outstanding:
            oldest = min(outstanding)
            if now - pkts[oldest].sent > rto:
                declare_lost(oldest)
                rto = min(rto * 2, 60.0)

        # 4. Fill the window, retransmissions first.
        while len(outstanding) < window and (retx_queue or pending):
            if retx_queue:
                c = retx_queue.popleft()
                if acked[c]:
                    continue
                is_retx = True
            else:
                c = pending.popleft()
                is_retx = False
            pn = next_pn
            next_pn += 1
            try:
                sock.sendto(DATA_HDR.pack(DATA, pn, c) + chunks[c], proxy_addr)
            except OSError:
                pass
            pkts[pn] = Sent(c, time.perf_counter(), is_retx)
            outstanding.add(pn)

        select.select([sock], [], [], 0.001)

    return pkts, time.perf_counter() - start


# ---------------------------------------------------------------- one run
def one_run(seed, sigma_ms, detector, n_chunks, window):
    data_rng = random.Random(1000 + seed)
    chunks = [data_rng.randbytes(CHUNK_SIZE) for _ in range(n_chunks)]
    original_digest = hashlib.sha256(b"".join(chunks)).hexdigest()

    proxy = Proxy(seed, sigma_ms / 1000.0)
    receiver = Receiver(n_chunks, proxy.addr)
    sender_sock = make_socket()
    proxy.sender_addr = sender_sock.getsockname()
    proxy.receiver_addr = receiver.addr
    proxy.start()
    receiver.start()

    try:
        pkts, elapsed = run_sender(sender_sock, proxy.addr, chunks,
                                   detector, window)
        time.sleep(DRAIN_TIME)
    finally:
        receiver.stop()
        proxy.stop()
        sender_sock.close()

    if any(c is None for c in receiver.chunks):
        digest_ok = False
    else:
        digest = hashlib.sha256(b"".join(receiver.chunks)).hexdigest()
        digest_ok = digest == original_digest

    # Ground truth for spurious retransmissions, from the receiver's log.
    delivered_chunks_before = {}
    retransmissions = spurious = 0
    for pn in sorted(pkts):
        p = pkts[pn]
        if p.retx:
            retransmissions += 1
            if delivered_chunks_before.get(p.chunk):
                spurious += 1
        if pn in receiver.received_pns:
            delivered_chunks_before[p.chunk] = True

    reorder_rate = receiver.reordered / receiver.arrivals if receiver.arrivals else 0.0
    return {
        "sigma_ms": sigma_ms,
        "detector": detector,
        "seed": seed,
        "completed": elapsed is not None,
        "sha256_match": digest_ok,
        "time_s": round(elapsed, 3) if elapsed is not None else "",
        "transmissions": len(pkts),
        "retransmissions": retransmissions,
        "spurious_retransmissions": spurious,
        "true_drops": proxy.drops,
        "reordering_rate": round(reorder_rate, 4),
    }


# ------------------------------------------------------------------- main
def main():
    ap = argparse.ArgumentParser(description="RUFT feasibility pilot")
    ap.add_argument("--seeds", type=int, default=8,
                    help="paired seeds per condition (default 8)")
    ap.add_argument("--sigmas", type=float, nargs="+", default=[0, 15],
                    help="forward jitter standard deviations in ms (default 0 15)")
    ap.add_argument("--packets", type=int, default=500,
                    help="file size in 1,200-byte chunks (default 500)")
    ap.add_argument("--window", type=int, default=64,
                    help="fixed send window in packets (default 64)")
    ap.add_argument("--out", default="pilot_results.csv")
    args = ap.parse_args()

    enable_fine_timers()
    started = datetime.now()
    total = len(args.sigmas) * args.seeds * 2
    print("RUFT feasibility pilot")
    print(f"Started {started:%Y-%m-%d %H:%M:%S} | Python {platform.python_version()}"
          f" | {platform.system()} {platform.release()}")
    print(f"{total} runs: sigma {args.sigmas} ms x {args.seeds} seeds x PT/QRW,"
          f" {args.packets} packets, window {args.window}\n")
    print(f"{'#':>3} {'sigma':>5} {'det':>4} {'seed':>4} {'sha256':>7} {'time s':>7}"
          f" {'retx':>5} {'spur':>5} {'drops':>5} {'reord':>6}")

    rows = []
    k = 0
    for sigma in args.sigmas:
        for seed in range(1, args.seeds + 1):
            for det in ("PT", "QRW"):
                k += 1
                r = one_run(seed, sigma, det, args.packets, args.window)
                rows.append(r)
                print(f"{k:>3} {sigma:>5g} {det:>4} {seed:>4}"
                      f" {'OK' if r['sha256_match'] else 'FAIL':>7}"
                      f" {str(r['time_s']):>7} {r['retransmissions']:>5}"
                      f" {r['spurious_retransmissions']:>5} {r['true_drops']:>5}"
                      f" {r['reordering_rate']:>6.1%}")

    with open(args.out, "w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=list(rows[0].keys()))
        w.writeheader()
        w.writerows(rows)

    lines = []
    lines.append("RUFT feasibility pilot - summary")
    lines.append(f"Run on {started:%Y-%m-%d %H:%M:%S}, Python {platform.python_version()},"
                 f" {platform.system()} {platform.release()} ({platform.machine()})")
    lines.append(f"Forward path: {FWD_DELAY*1000:.0f} ms delay + normal jitter,"
                 f" {LOSS_RATE:.1%} random loss. Reverse path: {REV_DELAY*1000:.0f} ms.")
    lines.append(f"File: {args.packets} x {CHUNK_SIZE} bytes. Window {args.window} packets,"
                 f" per-packet ACKs, no pacing, no congestion control.")
    lines.append(f"Seeds per condition: {args.seeds} (paired across detectors).")
    lines.append("")
    ok = sum(1 for r in rows if r["sha256_match"])
    lines.append(f"SHA-256 match: {ok} of {len(rows)} transfers")
    lines.append("")
    lines.append(f"{'sigma ms':>8} {'detector':>8} {'median retx':>12}"
                 f" {'median spurious':>16} {'median time s':>14} {'median reorder':>15}")
    for sigma in args.sigmas:
        for det in ("PT", "QRW"):
            sel = [r for r in rows if r["sigma_ms"] == sigma and r["detector"] == det]
            done = [r for r in sel if r["completed"]]
            med = lambda key, s=done: statistics.median(r[key] for r in s) if s else float("nan")
            lines.append(f"{sigma:>8g} {det:>8} {med('retransmissions'):>12g}"
                         f" {med('spurious_retransmissions'):>16g}"
                         f" {med('time_s'):>14.3f} {med('reordering_rate'):>15.1%}")
    lines.append("")
    lines.append("Pilot only: shows that the harness and the mechanism work. Eight seeds")
    lines.append("support no statistical claim; absolute values are inflated by the missing")
    lines.append("pacing and congestion control.")
    summary = "\n".join(lines)
    with open("pilot_summary.txt", "w") as f:
        f.write(summary + "\n")

    print("\n" + summary)
    print(f"\nSaved: {args.out} and pilot_summary.txt"
          f" | finished in {(datetime.now() - started).total_seconds():.0f} s")


if __name__ == "__main__":
    main()
