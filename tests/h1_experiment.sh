#!/usr/bin/env bash
# Stage 3 H1 experiment: paired PT (baseline) vs QRW (C1) across testbed profiles.
# Runs detectors in random order within each repetition (10 reps/cell default).
#
# Usage: sudo ./h1_experiment.sh
#        sudo PROFILES="clean jitter15" REPS=10 FILE_MB=5 ./h1_experiment.sh
set -euo pipefail
source "$(dirname "$0")/lib.sh"
need_root
log_env

PROFILES=(${PROFILES:-clean jitter15 loss1 reorder10})
DETECTORS=(${DETECTORS:-pt qrw})
REPS="${REPS:-10}"
FILE_MB="${FILE_MB:-5}"

OUT="$RESULTS/h1"; mkdir -p "$OUT/logs"
CSV="$RESULTS/h1.csv"
rm -f "$CSV"
trap '"$HERE/testbed.sh" down' EXIT

f="$OUT/file_${FILE_MB}MiB.bin"
[ -f "$f" ] || head -c $((FILE_MB * 1048576)) /dev/urandom > "$f"

for p in "${PROFILES[@]}"; do
  "$HERE/testbed.sh" up "$p"
  for rep in $(seq 1 "$REPS"); do
    for det in $(printf '%s\n' "${DETECTORS[@]}" | shuf); do
      dst="$(mktemp -d)"
      tag="${p}_${det}_r${rep}"
      set +e
      ip netns exec rcv timeout "$TIMEOUT_S" "$RUFT_BIN" recv --listen "$RCV_IP:9000" --out "$dst" > "$OUT/logs/${tag}_recv.log" 2>&1 &
      rpid=$!
      sleep 0.2
      ip netns exec snd timeout "$TIMEOUT_S" "$RUFT_BIN" send --to "$RCV_IP:9000" --detector "$det" --profile "$p" --rep "$rep" --metrics-csv "$CSV" "$f" > "$OUT/logs/${tag}_send.log" 2>&1
      src=$?
      wait "$rpid"; rrc=$?
      set -e

      got="$dst/$(basename "$f")"
      if [ "$src" -ne 0 ] || [ "$rrc" -ne 0 ] || [ ! -f "$got" ] || [ "$(sha256sum < "$f")" != "$(sha256sum < "$got")" ]; then
        echo "WARN: $tag failed (src=$src rrc=$rrc)" >&2
      else
        echo "OK $tag"
      fi
      rm -rf "$dst"
    done
  done
  "$HERE/testbed.sh" stats > "$OUT/${p}_tc_stats.txt"
  "$HERE/testbed.sh" down
done

echo "Done. Results: $CSV"
