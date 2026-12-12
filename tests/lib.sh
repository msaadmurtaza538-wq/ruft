#!/usr/bin/env bash
# Shared settings for the RUFT milestone tests. Sourced by the other scripts.

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
RESULTS="${RESULTS:-$HERE/results}"
mkdir -p "$RESULTS"

SND_IP="${SND_IP:-10.0.1.1}"
RCV_IP="${RCV_IP:-10.0.3.2}"
TIMEOUT_S="${TIMEOUT_S:-300}"   # proposal: hard timeout of at least 300 s per run

# ============ EDIT THIS BLOCK to match your RUFT binary and flags ============
# The receiver must save the file under its original name inside the output
# directory ($1), then exit 0 after one complete transfer (non-zero on error).
RUFT_BIN="${RUFT_BIN:-$HERE/../bin/ruft}"
ruft_recv() {   # $1 = output directory
  ip netns exec rcv timeout "$TIMEOUT_S" "$RUFT_BIN" recv --listen "$RCV_IP:9000" --out "$1"
}
ruft_send() {   # $1 = file to send; extra flags from RUFT_ARGS, e.g. RUFT_ARGS="--detector qrw"
  # shellcheck disable=SC2086
  ip netns exec snd timeout "$TIMEOUT_S" "$RUFT_BIN" send --to "$RCV_IP:9000" ${RUFT_ARGS:-} "$1"
}
# ============================================================================

TCPFILE_BIN="${TCPFILE_BIN:-$HERE/tcpfile/tcpfile}"
UDPPROBE_BIN="${UDPPROBE_BIN:-$HERE/udpprobe/udpprobe}"
tcp_recv() {    # $1 = output file path
  ip netns exec rcv timeout "$TIMEOUT_S" "$TCPFILE_BIN" recv -listen "$RCV_IP:9001" -out "$1"
}
tcp_send() {    # $1 = congestion control, $2 = file
  ip netns exec snd timeout "$TIMEOUT_S" "$TCPFILE_BIN" send -to "$RCV_IP:9001" -cc "$1" "$2"
}

now() { date +%s.%N; }

need_root() {
  if [ "$(id -u)" -ne 0 ]; then echo "Run with sudo (network namespaces need root)." >&2; exit 1; fi
}

# Environment log: required by the proposal for every run (section 6.1).
log_env() {
  {
    echo "date: $(date -Is)"
    echo "git commit: $(git -C "$HERE" rev-parse HEAD 2>/dev/null || echo 'not a git repo')"
    echo "git dirty: $(git -C "$HERE" status --porcelain 2>/dev/null | wc -l) changed files"
    echo "kernel: $(uname -r)"
    echo "go: $(go version 2>/dev/null || echo n/a)"
    echo "tc: $(tc -V 2>&1 | head -1)"
    echo "iperf3: $(iperf3 --version 2>/dev/null | head -1)"
    echo "cpu: $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2)"
    echo "tcp_congestion_control: $(sysctl -n net.ipv4.tcp_congestion_control)"
    echo "tcp_available_congestion_control: $(sysctl -n net.ipv4.tcp_available_congestion_control)"
    echo "tcp_sack: $(sysctl -n net.ipv4.tcp_sack)  tcp_recovery: $(sysctl -n net.ipv4.tcp_recovery)"
    echo "cpus visible: $(nproc)"
    echo "cpu pinning: none (processes not pinned; WSL2 vCPUs are not physical cores)"
    echo "offloads: GSO/TSO/GRO disabled on every testbed veth by testbed.sh; verified state in results/testbed/offloads.txt"
    echo "ruft binary: $RUFT_BIN ($(sha256sum "$RUFT_BIN" 2>/dev/null | cut -c1-16))"
  } > "$RESULTS/env.txt"
}
