#!/usr/bin/env bash
# Emulated path from proposal section 6.1:
#
#   snd ---- imp (tc netem) ---- btl (tc tbf) ---- rcv
#   10.0.1.1                                       10.0.3.2
#
# Forward delay 40 ms (+ jitter/loss) on imp->btl, reverse delay 10 ms on
# imp->snd, so RTT = 50 ms. Bottleneck 20 Mbit/s with a 1 BDP (125 kB)
# drop-tail queue on btl->rcv.
#
# Usage: sudo ./testbed.sh up <profile>     profiles: clean loss1 loss5 jitter15 reorder10
#        sudo ./testbed.sh down
#        sudo ./testbed.sh stats             (prints qdisc counters)
set -euo pipefail

RATE="${RATE:-20mbit}"
BUF_BYTES="${BUF_BYTES:-125000}"
FWD_DELAY="${FWD_DELAY:-40ms}"
REV_DELAY="${REV_DELAY:-10ms}"
NS=(snd imp btl rcv)

down() { for ns in "${NS[@]}"; do ip netns del "$ns" 2>/dev/null || true; done; }

netem_fwd() {
  case "$1" in
    clean)    echo "delay $FWD_DELAY" ;;
    loss1)    echo "delay $FWD_DELAY loss 1%" ;;
    loss5)    echo "delay $FWD_DELAY loss 5%" ;;
    jitter15) echo "delay $FWD_DELAY 15ms distribution normal" ;;
    reorder10) echo "delay $FWD_DELAY reorder 10%" ;;   # 10% of packets skip the delay line (E2 profile R3)
    *) echo "unknown profile: $1" >&2; exit 1 ;;
  esac
}

up() {
  local profile="$1" fwd
  fwd="$(netem_fwd "$profile")"
  down
  for ns in "${NS[@]}"; do ip netns add "$ns"; ip -n "$ns" link set lo up; done

  ip link add rf-s0 type veth peer name rf-i0
  ip link add rf-i1 type veth peer name rf-b0
  ip link add rf-b1 type veth peer name rf-r0
  ip link set rf-s0 netns snd; ip link set rf-i0 netns imp
  ip link set rf-i1 netns imp; ip link set rf-b0 netns btl
  ip link set rf-b1 netns btl; ip link set rf-r0 netns rcv

  ip -n snd addr add 10.0.1.1/24 dev rf-s0
  ip -n imp addr add 10.0.1.2/24 dev rf-i0
  ip -n imp addr add 10.0.2.1/24 dev rf-i1
  ip -n btl addr add 10.0.2.2/24 dev rf-b0
  ip -n btl addr add 10.0.3.1/24 dev rf-b1
  ip -n rcv addr add 10.0.3.2/24 dev rf-r0

  for pair in snd:rf-s0 imp:rf-i0 imp:rf-i1 btl:rf-b0 btl:rf-b1 rcv:rf-r0; do
    ns=${pair%%:*}; dev=${pair#*:}
    ip -n "$ns" link set "$dev" up
    # Proposal 6.1: GSO, TSO and GRO disabled so tc sees real packet sizes.
    if command -v ethtool >/dev/null; then
      ip netns exec "$ns" ethtool -K "$dev" gso off tso off gro off >/dev/null 2>&1 || true
    fi
  done

  ip -n snd route add default via 10.0.1.2
  ip -n rcv route add default via 10.0.3.1
  ip -n imp route add 10.0.3.0/24 via 10.0.2.2
  ip -n btl route add 10.0.1.0/24 via 10.0.2.1
  ip netns exec imp sysctl -qw net.ipv4.ip_forward=1
  ip netns exec btl sysctl -qw net.ipv4.ip_forward=1

  # shellcheck disable=SC2086
  ip netns exec imp tc qdisc add dev rf-i1 root netem $fwd limit 10000
  ip netns exec imp tc qdisc add dev rf-i0 root netem delay "$REV_DELAY" limit 10000
  ip netns exec btl tc qdisc add dev rf-b1 root tbf rate "$RATE" burst 15000 limit "$BUF_BYTES"

  echo "testbed up: profile=$profile forward='$fwd' reverse=$REV_DELAY rate=$RATE buffer=${BUF_BYTES}B"
}

offloads() {
  for pair in snd:rf-s0 imp:rf-i0 imp:rf-i1 btl:rf-b0 btl:rf-b1 rcv:rf-r0; do
    ns=${pair%%:*}; dev=${pair#*:}
    echo "== $ns $dev =="
    ip netns exec "$ns" ethtool -k "$dev" 2>/dev/null | grep -E '^(tcp-segmentation-offload|generic-segmentation-offload|generic-receive-offload):' || echo "ethtool not available"
  done
}

stats() {
  echo "== netem forward (imp rf-i1) =="; ip netns exec imp tc -s qdisc show dev rf-i1
  echo "== netem reverse (imp rf-i0) =="; ip netns exec imp tc -s qdisc show dev rf-i0
  echo "== tbf bottleneck (btl rf-b1) =="; ip netns exec btl tc -s qdisc show dev rf-b1
}

if [ "$(id -u)" -ne 0 ]; then echo "Run with sudo." >&2; exit 1; fi
case "${1:-}" in
  up)    up "${2:-clean}" ;;
  down)  down ;;
  stats) stats ;;
  offloads) offloads ;;
  *) echo "usage: sudo $0 up <clean|loss1|loss5|jitter15|reorder10> | down | stats | offloads" >&2; exit 1 ;;
esac
