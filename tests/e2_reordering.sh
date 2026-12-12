#!/usr/bin/env bash
# STAGE 3, EXPERIMENT E2 (reduced): spurious retransmissions under jitter and
# reordering — the test of H1 (proposal Table 1, Stage 2 report §6).
#
#   Systems:  pt    = RUFT-base (packet threshold, the baseline)
#             qrw   = RUFT-M1   (C1 quantile-tracking reordering window)
#             cubic = Linux TCP CUBIC (real-world reference; Linux TCP has SACK,
#                     DSACK and RACK-TLP built in)
#             qrwl  = RUFT-M1 with --late-rtt (post-hoc variant, NOT part of H1;
#                     run separately, e.g. SYSTEMS="qrw qrwl" CSV_NAME=e2_posthoc)
#   Profiles: clean (R0), jitter15 (R2, sigma = 15 ms), reorder10 (R3)
#   Order:    systems shuffled inside every repetition (proposal 6.4)
#
# Usage: sudo ./e2_reordering.sh
#        sudo REPS=10 FILE_MB=10 PROFILES="clean jitter15 reorder10" SYSTEMS="pt qrw cubic" ./e2_reordering.sh
# Output: results/e2.csv (one row per run) and results/e2/logs/
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

PROFILES=(${PROFILES:-clean jitter15 reorder10})
SYSTEMS=(${SYSTEMS:-pt qrw cubic})
REPS="${REPS:-10}"
FILE_MB="${FILE_MB:-10}"

[ -x "$RUFT_BIN" ] || { echo "RUFT binary not found at $RUFT_BIN — build it: go build -o bin/ruft ./cmd/ruft" >&2; exit 1; }
[ -x "$TCPFILE_BIN" ] || { echo "tcpfile not found — build it: (cd tests/tcpfile && go build -o tcpfile .)" >&2; exit 1; }

OUT="$RESULTS/${CSV_NAME:-e2}"; mkdir -p "$OUT/logs"
CSV="$RESULTS/${CSV_NAME:-e2}.csv"
echo "profile,system,rep,status,bytes,seconds,goodput_mbps,pkts_sent,retx,spurious_rx,spurious_ratio,loss_fast,loss_rto,spurious_detected,reorder_rate,srtt_ms,min_rtt_ms,reo_wnd_ms" > "$CSV"
trap '"$HERE/testbed.sh" down' EXIT

f="$OUT/file_${FILE_MB}MiB.bin"
[ -f "$f" ] || head -c $((FILE_MB * 1048576)) /dev/urandom > "$f"
bytes=$(stat -c %s "$f")
kv() { grep -o " $2=[^ ]*" "$1" 2>/dev/null | head -1 | cut -d= -f2; }

total=$(( ${#PROFILES[@]} * ${#SYSTEMS[@]} * REPS )); n=0
for p in "${PROFILES[@]}"; do
  "$HERE/testbed.sh" up "$p"
  for rep in $(seq 1 "$REPS"); do
    for sys in $(printf '%s\n' "${SYSTEMS[@]}" | shuf); do
      n=$((n + 1))
      dst="$(mktemp -d)"; tag="${p}_${sys}_r${rep}"
      slog="$OUT/logs/${tag}_send.log"; rlog="$OUT/logs/${tag}_recv.log"
      got="$dst/$(basename "$f")"
      set +e
      if [ "$sys" = cubic ]; then
        tcp_recv "$got" > "$rlog" 2>&1 & rpid=$!
        sleep 0.5; t0=$(now)
        tcp_send cubic "$f" > "$slog" 2>&1; src=$?
      else
        ruft_recv "$dst" > "$rlog" 2>&1 & rpid=$!
        sleep 0.5; t0=$(now)
        case "$sys" in
          qrwl) args="--detector qrw --late-rtt" ;;
          *)    args="--detector $sys" ;;
        esac
        RUFT_ARGS="$args" ruft_send "$f" > "$slog" 2>&1; src=$?
      fi
      t1=$(now)
      wait "$rpid"; rrc=$?
      set -e

      if [ "$src" -eq 124 ] || [ "$rrc" -eq 124 ]; then status=HANG
      elif [ -f "$got" ] && [ "$(sha256sum < "$f")" = "$(sha256sum < "$got")" ] && [ "$src" -eq 0 ]; then status=PASS
      else status=FAIL; fi
      read -r secs gp < <(python3 -c "t=$t1-$t0; print(round(t,4), round($bytes*8/t/1e6,3))")

      if [ "$sys" = cubic ]; then
        row="$p,$sys,$rep,$status,$bytes,$secs,$gp,,,,,,,,,,,"
      else
        row="$p,$sys,$rep,$status,$bytes,$secs,$gp,$(kv "$slog" pkts_sent),$(kv "$slog" retx),$(kv "$rlog" spurious_rx),$(kv "$rlog" spurious_ratio),$(kv "$slog" loss_fast),$(kv "$slog" loss_rto),$(kv "$slog" spurious_detected),$(kv "$rlog" reorder_rate),$(kv "$slog" srtt_ms),$(kv "$slog" min_rtt_ms),$(kv "$slog" reo_wnd_ms)"
      fi
      echo "$row" >> "$CSV"
      echo "[$n/$total] $row"
      rm -rf "$dst"
    done
  done
  "$HERE/testbed.sh" stats > "$OUT/${p}_tc_stats.txt"
  "$HERE/testbed.sh" down
done
echo "Done. Results: $CSV  (logs in $OUT/logs/)"
