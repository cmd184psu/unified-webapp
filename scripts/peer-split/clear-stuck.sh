#!/usr/bin/env bash
# Recovery for the test project only: clears smoke-peersplit rows from this Mac's agentflow DB when a failed
# dual-node run left an effort stuck as "assigned to peer" (it cannot be abandoned through the API yet).
# Stops the service, backs the DB up, deletes the rows, restarts. Never touches other projects.
set -u
. "${AFS_SPEC:-$(dirname "$0")/spec.env}"
DB=${AFS_MAC_DB:-/opt/unified-webapp/data/agentflow/agentflow.db}
BK=${AFS_MAC_BACKUP:-/Users/cdelezenski/work/af-backup-1130/main}
LA=${AFS_MAC_LAUNCHD:-com.cmd184psu.unified-webapp}
PL=${AFS_MAC_PLIST:-$HOME/Library/LaunchAgents/$LA.plist}
launchctl bootout "gui/$UID/$LA" 2>/dev/null; sleep 2
cp "$DB" "$BK/agentflow-pre-clear-$(date +%m%d%H%M).db"
sqlite3 "$DB" "PRAGMA foreign_keys=ON; delete from peer_results where delegation in (select id from delegations where project='$AFS_SLUG');
 delete from delegations where project='$AFS_SLUG'; delete from peer_moves where project='$AFS_SLUG';
 delete from efforts where project='$AFS_SLUG'; delete from projects where slug='$AFS_SLUG';"
for i in 1 2 3 4 5 6; do launchctl bootstrap "gui/$UID" "$PL" 2>/dev/null && break; sleep 2; done
echo "cleared $AFS_SLUG from the Mac DB"
