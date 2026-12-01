#!/usr/bin/env bash
# Runs the peer-split smoke over every topology x scenario with the scripted fake model, and prints a table.
#   scripts/agentflow-mechanics-matrix.sh                 # all six
#   TOPOLOGIES="dual" SCENARIOS="exhausted" scripts/...   # a subset
set -u
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TOPOLOGIES=${TOPOLOGIES:-"single dual"}
SCENARIOS=${SCENARIOS:-"happy exhausted garbage cancel"}   # cancel is dual-node only
rows=(); bad=0; t0=$(date +%s)
for t in $TOPOLOGIES; do for s in $SCENARIOS; do
  [ "$t" = single ] && [ "$s" = cancel ] && continue
  a=$(date +%s)
  out=$(AFS_MODE=fake AFS_TOPOLOGY=$t AFS_SCENARIO=$s "$here/agentflow-peer-split-smoke.sh" 2>&1); rc=$?
  n=$(date +%s)
  [ $rc = 0 ] && r=PASS || { r=FAIL; bad=$((bad+1)); echo "$out" | grep -E "FAIL|WARN" | sed "s/^/   [$t\/$s] /"; }
  rows+=("$(printf '%-7s %-10s %-5s %4ss' "$t" "$s" "$r" "$((n-a))")")
done; done
echo; printf '%-7s %-10s %-5s %5s\n' topology scenario result time; printf '%s\n' "${rows[@]}"
echo "total $(( $(date +%s)-t0 ))s, $bad failing"; exit $((bad>0))
