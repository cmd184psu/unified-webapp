#!/usr/bin/env bash
# deploy.sh: build the server and install it on this machine and on the builder.
#
#   scripts/deploy.sh                 build, install and restart here, then on the builder
#   scripts/deploy.sh --local         this machine only
#   scripts/deploy.sh --builder       the builder only
#   scripts/deploy.sh --force         install even while a stage is running
#   scripts/deploy.sh --dry-run       print what would happen, change nothing
#   scripts/deploy.sh rollback        put the previous binaries back (add --local / --builder)
#
# Run it from the repository the binary is built from (the AF clone). Settings come from the
# environment; the defaults are this machine's.
set -euo pipefail

SRC=$(cd "$(dirname "$0")/.." && pwd)
LIVE=${LIVE_DIR:-/opt/unified-webapp}
STAGE_DIR=${STAGE_DIR:-/opt/af-work/out}
DB=${AF_DB:-$LIVE/data/agentflow/agentflow.db}
LABEL=${LAUNCHD_LABEL:-com.cmd184psu.unified-webapp}
API=${AF_API:-http://localhost:8787}
HOSTHDR=${AF_HOST_HEADER:-agentflow.applepipro.cmdhome.net}
BUILDER=${BUILDER_HOST:-}
BUILDER_DIR=${BUILDER_DIR:-/opt/unified-webapp}
BUILDER_UNIT=${BUILDER_UNIT:-unified.service}
PEER=${PEER_NAME:-}

do_local=1 do_builder=0 force=0
dry=0 mode=deploy
[ -n "$BUILDER" ] && do_builder=1
for a in "$@"; do
  case $a in
    --local) do_builder=0 ;;
    --builder) do_local=0; do_builder=1 ;;
    --force) force=1 ;;
    --dry-run) dry=1 ;;
    rollback) mode=rollback ;;
    -h | --help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "deploy: unknown argument $a" >&2; exit 2 ;;
  esac
done

[ "$do_builder" = 1 ] && [ -z "$BUILDER" ] && { echo "deploy: no builder; set BUILDER_HOST to deploy to one" >&2; exit 2; }

say() { printf 'deploy: %s\n' "$*"; }
run() { if [ "$dry" = 1 ]; then printf 'deploy (dry): %s\n' "$*"; else "$@"; fi; }
die() { printf 'deploy: %s\n' "$*" >&2; exit 1; }

api_up() {
  local i code
  for i in $(seq 1 45); do
    code=$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $HOSTHDR" "$API/api/settings" || true)
    [ "$code" = 200 ] && return 0
    sleep 2
  done
  return 1
}

open_stages() {
  sqlite3 "$DB" "select count(*) from stages where state <> 'done'" 2>/dev/null || echo 0
}

pending_cleanups() {
  sqlite3 "$DB" "select count(*) from efforts where status in ('complete','abandoned')" 2>/dev/null || echo 0
}

check_open_stages() {
  local n c
  n=$(open_stages)
  if [ "$n" != 0 ] && [ "$force" = 0 ]; then
    die "$n stage(s) are running; wait for them or pass --force"
  fi
  c=$(pending_cleanups)
  if [ "$c" != 0 ] && [ "$force" = 0 ]; then
    die "$c finished effort(s) are not cleaned up yet; a restart would interrupt the cleaner (wait, or pass --force)"
  fi
}

peer_line() {
  curl -s -H "Host: $HOSTHDR" "$API/api/peers/$PEER/status" | python3 -c '
import sys, json
d = json.load(sys.stdin)
s = d.get("status", {})
print("peer %s: ok=%s schema=%s protocol=%s accepting=%s" % (s.get("node", "?"), d.get("ok"), s.get("schema"), s.get("protocol"), s.get("accepting")))
' 2>/dev/null || echo "peer: no answer"
}

if [ "$mode" = rollback ]; then
  if [ "$do_local" = 1 ]; then
    [ -f "$STAGE_DIR/unified-webapp.prev" ] || die "no previous local binary in $STAGE_DIR"
    say "local: restoring the previous binary"
    run cp "$STAGE_DIR/unified-webapp.prev" "$LIVE/unified-webapp.new"
    run mv "$LIVE/unified-webapp.new" "$LIVE/unified-webapp"
    run launchctl kickstart -k "gui/$(id -u)/$LABEL"
    [ "$dry" = 1 ] || api_up || die "local: the API did not come back"
  fi
  if [ "$do_builder" = 1 ]; then
    say "builder: restoring the previous binary"
    # shellcheck disable=SC2029
    run ssh -o BatchMode=yes "$BUILDER" "cd $BUILDER_DIR && test -f unified-webapp.prev && cp unified-webapp.prev unified-webapp.new && chmod +x unified-webapp.new && mv unified-webapp.new unified-webapp && sudo -n systemctl restart $BUILDER_UNIT && sleep 6 && systemctl is-active $BUILDER_UNIT"
  fi
  say "rollback done"
  exit 0
fi

command -v sqlite3 >/dev/null || die "sqlite3 is required"
check_open_stages

if [ "$(git -C "$SRC" status --porcelain --untracked-files=no | wc -l | tr -d ' ')" != 0 ]; then
  die "the source tree has uncommitted changes; commit first so the build is what dev holds"
fi
head=$(git -C "$SRC" rev-parse --short HEAD)
if [ -d "$LIVE/.git" ]; then
  live_head=$(git -C "$LIVE" rev-parse --short dev 2>/dev/null || echo none)
  [ "$live_head" = "$head" ] || say "warning: the live repository's dev is $live_head but this build is $head; the web files come from the live repository"
fi

stamp=$(date -u +%FT%TZ)
ld="-X cmd184psu/unified-webapp/internal/taskmaster/coordinator.BuildTime=$stamp"
mkdir -p "$STAGE_DIR"
say "building $head ($stamp)"
# The server embeds generated web files (botchat dist); generate them in the tree being compiled.
(cd "$SRC" && run make web-gen)
if [ "$do_local" = 1 ]; then
  (cd "$SRC" && run go build -ldflags "$ld" -o "$STAGE_DIR/unified-webapp.next" ./cmd/server)
fi
if [ "$do_builder" = 1 ]; then
  (cd "$SRC" && GOOS=linux GOARCH=amd64 run go build -ldflags "$ld" -o "$STAGE_DIR/unified-webapp-linux" ./cmd/server)
fi

if [ "$do_local" = 1 ]; then
  say "local: installing"
  run cp "$LIVE/unified-webapp" "$STAGE_DIR/unified-webapp.prev"
  run cp "$STAGE_DIR/unified-webapp.next" "$LIVE/unified-webapp.new"
  run mv "$LIVE/unified-webapp.new" "$LIVE/unified-webapp"
  run launchctl kickstart -k "gui/$(id -u)/$LABEL"
  if [ "$dry" = 0 ]; then
    api_up || die "local: the API did not come back; run: scripts/deploy.sh rollback --local"
  fi
  say "local: up"
fi

# Generated web bundles are not committed (NOBUNDLES); build the git-ignored ones from the live
# checkout, which is what the server serves, and send them to the builder with the code.
ignored_bundles() {
  (cd "$LIVE" && node scripts/list-artifacts.mjs | git check-ignore --stdin 2>/dev/null) || true
}
if [ "$do_local" = 1 ] || [ "$do_builder" = 1 ]; then
  say "building the generated web bundles"
  run make -C "$LIVE" web-gen
fi

if [ "$do_builder" = 1 ]; then
  say "builder: installing"
  run scp -q -o BatchMode=yes "$STAGE_DIR/unified-webapp-linux" "$BUILDER:$BUILDER_DIR/unified-webapp.new"
  day=$(date +%Y%m%d-%H%M)
  # The builder side: refuse if a stage runs there, back up its database, keep the old binary, swap, restart.
  remote="set -e; cd $BUILDER_DIR; n=\$(sqlite3 data/agentflow/agentflow.db \"select count(*) from stages where state <> 'done'\"); if [ \"\$n\" != 0 ] && [ $force = 0 ]; then echo \"builder has \$n stage(s) running\" >&2; exit 3; fi; sqlite3 data/agentflow/agentflow.db \".backup data/agentflow/agentflow.db.pre-deploy-$day\"; cp unified-webapp unified-webapp.prev; chmod +x unified-webapp.new; mv unified-webapp.new unified-webapp; sudo -n systemctl restart $BUILDER_UNIT; sleep 8; systemctl is-active $BUILDER_UNIT"
  run ssh -o BatchMode=yes "$BUILDER" "$remote"
  if [ -d "$LIVE/.git" ]; then
    # Keep the builder's web files on the same commit as its binary.
    run git -C "$LIVE" push -q "ssh://$BUILDER$BUILDER_DIR" dev:dev
  fi
  files=$(ignored_bundles)
  if [ -n "$files" ]; then
    # shellcheck disable=SC2086
    (cd "$LIVE" && run rsync -aR -e "ssh -o BatchMode=yes" $files "$BUILDER:$BUILDER_DIR/")
  fi
  say "builder: restarted"
fi

if [ "$dry" = 0 ]; then
  sleep 5
  say "$(peer_line)"
  say "done: $head built $stamp"
else
  say "dry run complete: nothing changed"
fi
