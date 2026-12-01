#!/bin/bash
# Run the engine package tests as concurrent shards. The suite is ~12 minutes
# serial (many tests wait on timeouts); sharded it takes about two. No test
# code changes: each shard is a separate process, so there is no shared state.
#   scripts/agentflow-engine-tests.sh            # SHARDS defaults to 8
#   SHARDS=4 scripts/agentflow-engine-tests.sh
set -u
cd "$(dirname "$0")/.."
N=${SHARDS:-8}
T=${AF_TEST_TMP:-/tmp/afe}
rm -rf "$T"; mkdir -p "$T"
go test -c -o "$T/engine.test" ./internal/agentflow/engine || exit 1
cd internal/agentflow/engine
"$T/engine.test" -test.list '^Test' | grep '^Test' > "$T/all"
for i in $(seq 0 $((N-1))); do
  # round-robin by position keeps the long tests (which cluster by topic) spread out
  awk -v n="$N" -v i="$i" 'NR%n==i{printf "%s%s", s, $0; s="|"}' "$T/all" > "$T/re$i"
  "$T/engine.test" -test.timeout 30m -test.run "^($(cat "$T/re$i"))\$" > "$T/out$i" 2>&1 &
done
start=$(date +%s); wait
bad=$(grep -l -E "^(--- FAIL|FAIL|panic)" "$T"/out* 2>/dev/null)
echo "engine tests: $N shards, wall $(( $(date +%s)-start ))s"
if [ -n "$bad" ]; then grep -h -E "^(--- FAIL|FAIL|panic)" $bad; echo "FAILED (logs in $T)"; exit 1; fi
rm -rf "$T"; echo PASS
