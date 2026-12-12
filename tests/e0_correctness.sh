#!/usr/bin/env bash
# TEST 2: E0 correctness subset (proposal Table 6, Table 10 "Correctness" and
# "Termination"). Every transfer must finish with a SHA-256 match and exit 0;
# a run that hits the timeout is recorded as HANG, never dropped.
#
# Usage: sudo ./e0_correctness.sh
#        sudo PROFILES="clean loss5 jitter15" REPS=3 ./e0_correctness.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

SIZES=(${SIZES:-0 1 1199 1200 1201 1048593 20971520})   # edge sizes around 1200-byte packets
PROFILES=(${PROFILES:-clean loss5})
REPS="${REPS:-3}"

OUT="$RESULTS/e0"; mkdir -p "$OUT/files" "$OUT/logs"
CSV="$RESULTS/e0.csv"
echo "profile,size_bytes,rep,status,send_rc,recv_rc,sha_match,leftover_part,seconds" > "$CSV"
trap '"$HERE/testbed.sh" down' EXIT

for s in "${SIZES[@]}"; do
  f="$OUT/files/size_$s.bin"
  [ -f "$f" ] || head -c "$s" /dev/urandom > "$f"
done

for p in "${PROFILES[@]}"; do
  "$HERE/testbed.sh" up "$p"
  for s in "${SIZES[@]}"; do
    for rep in $(seq 1 "$REPS"); do
      f="$OUT/files/size_$s.bin"
      dst="$(mktemp -d)"
      tag="${p}_${s}_r${rep}"

      set +e
      ruft_recv "$dst" > "$OUT/logs/${tag}_recv.log" 2>&1 &
      rpid=$!
      sleep 0.5
      t0=$(now)
      ruft_send "$f" > "$OUT/logs/${tag}_send.log" 2>&1
      src=$?
      t1=$(now)
      wait "$rpid"; rrc=$?
      set -e

      got="$dst/$(basename "$f")"
      match=no
      if [ -f "$got" ] && [ "$(sha256sum < "$f")" = "$(sha256sum < "$got")" ]; then match=yes; fi
      part=$(find "$dst" -name '*.part' | wc -l)

      if [ "$src" -eq 124 ] || [ "$rrc" -eq 124 ]; then status=HANG
      elif [ "$match" = yes ] && [ "$src" -eq 0 ] && [ "$rrc" -eq 0 ] && [ "$part" -eq 0 ]; then status=PASS
      else status=FAIL; fi

      secs=$(python3 -c "print(round($t1-$t0,3))")
      echo "$p,$s,$rep,$status,$src,$rrc,$match,$part,$secs" | tee -a "$CSV"
      rm -rf "$dst"
    done
  done
  "$HERE/testbed.sh" stats > "$OUT/${p}_tc_stats.txt"
  "$HERE/testbed.sh" down
done

echo "Done. Results: $CSV  (per-run logs in $OUT/logs/)"
