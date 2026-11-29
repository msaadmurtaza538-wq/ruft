#!/usr/bin/env bash
# TEST 1b: path probe for milestone M3. Completes the testbed validation with
# the items ping cannot measure: one-way delay, reordering against the
# configured netem value, and Go timer error. Also records the offload state.
#
# Usage: sudo ./validate_probe.sh
#        sudo N=2000 INTERVAL=5ms ./validate_probe.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

N="${N:-1000}"
INTERVAL="${INTERVAL:-10ms}"
OUT="$RESULTS/testbed"; mkdir -p "$OUT"
CSV="$RESULTS/probe.csv"
trap '"$HERE/testbed.sh" down' EXIT

if [ ! -x "$UDPPROBE_BIN" ]; then
  (cd "$HERE/udpprobe" && CGO_ENABLED=0 go build -o udpprobe .)
fi

echo "profile,cfg_loss_pct,cfg_jitter_ms,cfg_reorder_pct,sent,received,loss_pct,owd_median_ms,owd_std_ms,owd_p5_ms,owd_p95_ms,overtaking_pct,overtaken_pct,timer_p50_us,timer_p99_us,timer_max_us" > "$CSV"

for p in clean loss1 loss5 jitter15 reorder10; do
  case $p in
    clean) L=0; J=0; R=0;; loss1) L=1; J=0; R=0;; loss5) L=5; J=0; R=0;;
    jitter15) L=0; J=15; R=0;; reorder10) L=0; J=0; R=10;;
  esac
  "$HERE/testbed.sh" up "$p"
  [ "$p" = clean ] && "$HERE/testbed.sh" offloads > "$OUT/offloads.txt"
  sleep 1

  ip netns exec rcv "$UDPPROBE_BIN" recv -listen "$RCV_IP:9100" -n "$N" > "$OUT/${p}_probe_recv.json" &
  rpid=$!
  sleep 0.5
  ip netns exec snd "$UDPPROBE_BIN" send -to "$RCV_IP:9100" -n "$N" -interval "$INTERVAL" > "$OUT/${p}_probe_send.json"
  wait "$rpid"

  row=$(python3 - "$OUT/${p}_probe_send.json" "$OUT/${p}_probe_recv.json" <<'PY'
import json, sys
s = json.load(open(sys.argv[1])); r = json.load(open(sys.argv[2]))
print(",".join(str(x) for x in [s["sent"], r["received"], r["loss_pct"], r["owd_median_ms"], r["owd_std_ms"],
      r["owd_p5_ms"], r["owd_p95_ms"], r["overtaking_pct"], r["overtaken_pct"],
      s["timer_err_p50_us"], s["timer_err_p99_us"], s["timer_err_max_us"]]))
PY
)
  echo "$p,$L,$J,$R,$row" | tee -a "$CSV"
  "$HERE/testbed.sh" down
done

echo "Done. Results: $CSV  (raw JSON and offloads.txt in $OUT/)"
