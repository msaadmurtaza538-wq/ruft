#!/usr/bin/env bash
# Runs the three essential milestone tests and writes results/summary.md.
# Usage: sudo ./run_all.sh
set -euo pipefail
cd "$(dirname "$0")"
source ./lib.sh
need_root

[ -x "$RUFT_BIN" ] || { echo "RUFT binary not found at $RUFT_BIN (set RUFT_BIN=/path/to/ruft)" >&2; exit 1; }
[ -x "$TCPFILE_BIN" ] || (cd tcpfile && go build -o tcpfile .)

./validate_testbed.sh
./e0_correctness.sh
./compare_tcp.sh
python3 summarize.py "$RESULTS"
