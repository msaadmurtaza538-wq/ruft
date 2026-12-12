#!/usr/bin/env bash
# TEST 3: RUFT vs Linux TCP on the clean default path (E1 0% cell pilot;
# proposal Table 10 "Competitiveness": RUFT median goodput / CUBIC >= 0.8).
# Systems run in random order within each repetition, as the proposal requires.
#
# Usage: sudo ./compare_tcp.sh
#        sudo SYSTEMS="ruft cubic reno bbr" REPS=10 FILE_MB=10 ./compare_tcp.sh
# (bbr needs: sudo modprobe tcp_bbr)
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

SYSTEMS=(${SYSTEMS:-ruft cubic})
REPS="${REPS:-10}"
FILE_MB="${FILE_MB:-10}"
PROFILE="${PROFILE:-clean}"

OUT="$RESULTS/compare"; mkdir -p "$OUT/logs"
CSV="$RESULTS/compare.csv"
echo "profile,system,rep,status,bytes,seconds,goodput_mbps,cc_reported" > "$CSV"
trap '"$HERE/testbed.sh" down' EXIT

f="$OUT/file_${FILE_MB}MiB.bin"
[ -f "$f" ] || head -c $((FILE_MB * 1048576)) /dev/urandom > "$f"
bytes=$(stat -c %s "$f")

"$HERE/testbed.sh" up "$PROFILE"
for rep in $(seq 1 "$REPS"); do
  for sys in $(printf '%s\n' "${SYSTEMS[@]}" | shuf); do
    dst="$(mktemp -d)"; tag="${sys}_r${rep}"
    set +e
    if [ "$sys" = ruft ]; then
      ruft_recv "$dst" > "$OUT/logs/${tag}_recv.log" 2>&1 & rpid=$!
      sleep 0.5; t0=$(now)
      ruft_send "$f" > "$OUT/logs/${tag}_send.log" 2>&1; src=$?
      t1=$(now)
      got="$dst/$(basename "$f")"
    else
      got="$dst/$(basename "$f")"
      tcp_recv "$got" > "$OUT/logs/${tag}_recv.log" 2>&1 & rpid=$!
      sleep 0.5; t0=$(now)
      tcp_send "$sys" "$f" > "$OUT/logs/${tag}_send.log" 2>&1; src=$?
      t1=$(now)
    fi
    wait "$rpid"; rrc=$?
    set -e

    cc=$(grep -o 'cc=[a-z0-9]*' "$OUT/logs/${tag}_send.log" | cut -d= -f2 || true)
    if [ "$src" -eq 124 ] || [ "$rrc" -eq 124 ]; then status=HANG
    elif [ -f "$got" ] && [ "$(sha256sum < "$f")" = "$(sha256sum < "$got")" ] && [ "$src" -eq 0 ]; then status=PASS
    else status=FAIL; fi

    read -r secs gp < <(python3 -c "t=$t1-$t0; print(round(t,4), round($bytes*8/t/1e6,3))")
    echo "$PROFILE,$sys,$rep,$status,$bytes,$secs,$gp,${cc:-}" | tee -a "$CSV"
    rm -rf "$dst"
  done
done
"$HERE/testbed.sh" stats > "$OUT/${PROFILE}_tc_stats.txt"

echo "Done. Results: $CSV  (per-run logs in $OUT/logs/)"
