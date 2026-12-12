#!/usr/bin/env bash
# TEST 1: testbed validation (proposal week 2 / section 6.1).
# For each profile, measures delay, jitter and loss with ping and the
# bottleneck rate with iperf3 (clean profile only), and records netem and tbf
# counters. Raw outputs go to results/testbed/ as proof.
#
# Usage: sudo ./validate_testbed.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

OUT="$RESULTS/testbed"; mkdir -p "$OUT"
CSV="$RESULTS/testbed.csv"
echo "profile,cfg_loss_pct,cfg_jitter_ms,ping_sent,ping_recv,ping_loss_pct,rtt_avg_ms,rtt_mdev_ms,iperf_mbps,netem_sent_pkts,netem_dropped,tbf_dropped" > "$CSV"
trap '"$HERE/testbed.sh" down' EXIT

# "Sent 123 bytes 45 pkt (dropped 6, ..." -> "45 6"
qdisc_counts() { grep -m1 -o 'Sent [0-9]* bytes [0-9]* pkt (dropped [0-9]*' | awk '{print $4, $7}'; }

for p in clean loss1 loss5 jitter15; do
  case $p in clean) L=0; J=0;; loss1) L=1; J=0;; loss5) L=5; J=0;; jitter15) L=0; J=15;; esac
  "$HERE/testbed.sh" up "$p" | tee "$OUT/${p}_config.txt"
  sleep 1

  # 1000 probes of 1200-byte IP packets (RUFT's packet size), 10 ms apart.
  ip netns exec snd ping -q -c 1000 -i 0.01 -s 1172 "$RCV_IP" > "$OUT/${p}_ping.txt" || true
  read -r tx rx < <(awk '/packets transmitted/{print $1, $4}' "$OUT/${p}_ping.txt")
  ploss=$(grep -o '[0-9.]*% packet loss' "$OUT/${p}_ping.txt" | tr -d '% packetlos')
  read -r avg mdev < <(awk -F'[/ ]+' '/^rtt|^round-trip/{print $8, $10}' "$OUT/${p}_ping.txt")

  mbps=""
  if [ "$p" = clean ]; then
    # Full-load run: also proves the netem queue never overflows (dropped must stay 0).
    ip netns exec rcv iperf3 -s -1 -D
    sleep 0.5
    ip netns exec snd iperf3 -c "$RCV_IP" -t 10 -J > "$OUT/${p}_iperf.json"
    mbps=$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(round(d["end"]["sum_received"]["bits_per_second"]/1e6,3))' "$OUT/${p}_iperf.json")
  fi

  "$HERE/testbed.sh" stats > "$OUT/${p}_tc_stats.txt"
  read -r nsent ndrop < <(ip netns exec imp tc -s qdisc show dev rf-i1 | qdisc_counts)
  read -r _ tdrop < <(ip netns exec btl tc -s qdisc show dev rf-b1 | qdisc_counts)

  echo "$p,$L,$J,$tx,$rx,$ploss,$avg,$mdev,$mbps,$nsent,$ndrop,$tdrop" | tee -a "$CSV"
  "$HERE/testbed.sh" down
done

echo "Done. Results: $CSV  (raw proof in $OUT/)"
