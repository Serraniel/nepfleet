#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-or-later
# Soak test on a real host: does the fleet still run as the repository says,
# hours later? Runs nepfleet verify every INTERVAL for DURATION and keeps
# each report. It changes nothing itself: apply the fleet first, and restart,
# reboot, update or roll back during the run as the test plan says.
#
# Usage: soak.sh <report-dir> [DURATION [INTERVAL]]      (defaults: 24h 15m)
#   Stack flags (--fleet, --state, --host) come from NEPFLEET_FLEET,
#   NEPFLEET_STATE and NEPFLEET_HOST, as for nepfleet itself.
# Each report is one of:
#   clean       every stack runs as the repository says
#   DIFFERS     a stack runs otherwise: drift
#   UNCHECKED   no difference found, but some stacks couldn't be compared
#               (a template fetch timed out, Docker didn't answer, …)
#   FAILED      verify gave no report at all
# Telling them apart needs jq; without it, every unclean report is DIFFERS.
# Exits 1 if any report found a difference, 2 if none did but some weren't
# complete (UNCHECKED or FAILED). summary.txt lists them.
set -euo pipefail
OUT=$1; DURATION=${2:-24h}; INTERVAL=${3:-15m}
NF=${NEPFLEET:-nepfleet}
seconds() { # 24h, 15m, 90s, 2d → seconds
  local n=${1%[smhd]}
  case $1 in
    *d) echo $((n * 86400)) ;; *h) echo $((n * 3600)) ;; *m) echo $((n * 60)) ;; *s) echo "$n" ;; *) echo "$1" ;;
  esac
}
mkdir -p "$OUT"
end=$(( $(date +%s) + $(seconds "$DURATION") ))
runs=0; drift=0; partial=0
: > "$OUT/summary.txt"
# kind REPORT: DIFFERS, UNCHECKED or FAILED for a report verify rejected.
kind() {
  command -v jq >/dev/null || { echo DIFFERS; return; }
  jq -e '.stacks' "$1" >/dev/null 2>&1 || { echo FAILED; return; }
  if jq -e '[.stacks[] | (.findings // []) | length] | add // 0 | . > 0' "$1" >/dev/null; then
    echo DIFFERS
  else
    echo UNCHECKED
  fi
}
while :; do
  at=$(date -u +%Y%m%dT%H%M%SZ)
  runs=$((runs + 1))
  if "$NF" verify --json > "$OUT/$at.json" 2> "$OUT/$at.err"; then
    echo "$at clean" | tee -a "$OUT/summary.txt"
    rm -f "$OUT/$at.err"
  else
    k=$(kind "$OUT/$at.json")
    if [ "$k" = DIFFERS ]; then drift=$((drift + 1)); else partial=$((partial + 1)); fi
    echo "$at $k (see $at.json, $at.err)" | tee -a "$OUT/summary.txt"
    "$NF" verify >> "$OUT/summary.txt" 2>&1 || true
  fi
  [ "$(date +%s)" -lt "$end" ] || break
  sleep "$(seconds "$INTERVAL")"
done
echo "$runs runs, $drift with differences, $partial incomplete" | tee -a "$OUT/summary.txt"
[ "$drift" -eq 0 ] || exit 1
[ "$partial" -eq 0 ] || exit 2
