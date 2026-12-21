#!/usr/bin/env bash
# Move the shared Freebuff logins (login-3, login-4) between the Mac and rockymac.
#
#   af-seat-shift.sh to-mac    rockymac stops using the shared logins; the Mac starts its seats for them
#   af-seat-shift.sh to-rocky  the reverse: the Mac lets them go, rockymac takes them
#   af-seat-shift.sh status    what each node has, and whether the seats are in the role lists
#
# Options: --dry-run (print, change nothing)  --force (act even while an effort or job is running)
#
# Only seats that already exist are touched. Create seats in the Seats UI (never here). A login is
# never live on both nodes: the source seats are stopped, and confirmed stopped, before the other
# side starts. Role-list membership is saved per node in $STATE_DIR/lists.json when seats leave the
# lists and restored when they come back (DEFAULT_ROLES when nothing was saved).
#
# Config: $AF_SEAT_SHIFT_CONF or ~/.config/af-seat-shift.conf (see scripts/af-seat-shift.conf.example).
# Needs: curl, jq. No hosts, addresses or accounts are kept in this file.
set -euo pipefail

CONF=${AF_SEAT_SHIFT_CONF:-$HOME/.config/af-seat-shift.conf}
[ -r "$CONF" ] || { echo "af-seat-shift: no config at $CONF (copy scripts/af-seat-shift.conf.example)" >&2; exit 2; }
# shellcheck disable=SC1090
. "$CONF"
: "${MAC_API:?}" "${MAC_HOST:?}" "${ROCKY_API:?}" "${ROCKY_HOST:?}" "${SHIFT_ACCOUNTS:?}" "${PROJECTS:?}"
DEFAULT_ROLES=${DEFAULT_ROLES:-"worker reviewer critique"}
SEAT_NAME_PATTERN=${SEAT_NAME_PATTERN:-'^fb-[1-4][a-d]$'}
STATE_DIR=${STATE_DIR:-/opt/af-work/seat-shift}
WAIT_SECONDS=${WAIT_SECONDS:-90}
STATE="$STATE_DIR/lists.json"

dry=0
force=0
cmd=""
for a in "$@"; do
  case "$a" in
    --dry-run) dry=1 ;;
    --force) force=1 ;;
    to-mac | to-rocky | status) cmd=$a ;;
    *) echo "usage: $0 {to-mac|to-rocky|status} [--dry-run] [--force]" >&2; exit 2 ;;
  esac
done
[ -n "$cmd" ] || { echo "usage: $0 {to-mac|to-rocky|status} [--dry-run] [--force]" >&2; exit 2; }

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'af-seat-shift: %s\n' "$*" >&2; exit 1; }

base() { case $1 in mac) echo "$MAC_API" ;; rocky) echo "$ROCKY_API" ;; esac; }
host() { case $1 in mac) echo "$MAC_HOST" ;; rocky) echo "$ROCKY_HOST" ;; esac; }

# api NODE METHOD PATH [JSON]: the reply body; a failing status stops the script.
api() {
  local node=$1 method=$2 path=$3 body=${4:-}
  if [ -n "$body" ]; then
    curl -sS -f -X "$method" -H "Host: $(host "$node")" -H 'Content-Type: application/json' --data "$body" "$(base "$node")$path"
  else
    curl -sS -f -X "$method" -H "Host: $(host "$node")" "$(base "$node")$path"
  fi
}

accounts_json() { printf '%s\n' $SHIFT_ACCOUNTS | jq -R . | jq -s .; }

# shift_seats NODE: "callsign<TAB>state" for each seat on NODE that holds one of the shared logins.
shift_seats() {
  api "$1" GET /api/seats/managed | jq -r --argjson acc "$(accounts_json)" \
    '.[] | select(.account_email as $e | $acc | index($e)) | [.callsign, .state, .account_email] | @tsv'
}

# busy NODE: how many efforts and jobs are running there.
busy() {
  local node=$1 n=0 p c
  for p in $PROJECTS; do
    c=$(api "$node" GET "/api/projects/$p/efforts" | jq '[.[]? | select(.run_state == "running")] | length') || c=0
    n=$((n + c))
  done
  c=$(api "$node" GET /api/jobs | jq '[.[]? | select(.state == "running" or .state == "queued")] | length') || c=0
  echo $((n + c))
}

state_init() { mkdir -p "$STATE_DIR"; [ -s "$STATE" ] || echo '{}' >"$STATE"; }

# save_membership NODE CALLSIGN: remember which roles of which projects list the seat.
save_membership() {
  local node=$1 cs=$2 p roles
  state_init
  for p in $PROJECTS; do
    roles=$(api "$node" GET /api/candidates | jq -c --arg p "$p" --arg cs "$cs" \
      '[.[] | select(.scope == "project" and .project == $p and .backend == $cs) | .role] | unique')
    [ "$roles" = "[]" ] && continue
    if [ "$dry" = 0 ]; then
      jq --arg n "$node" --arg cs "$cs" --arg p "$p" --argjson r "$roles" '.[$n][$cs][$p] = $r' "$STATE" >"$STATE.new" && mv "$STATE.new" "$STATE"
    fi
  done
}

# drop_from_lists NODE CALLSIGN: take the seat out of every role list it is in (a list is never emptied).
drop_from_lists() {
  local node=$1 cs=$2 p role entries
  save_membership "$node" "$cs"
  for p in $PROJECTS; do
    for role in $(api "$node" GET /api/candidates | jq -r --arg p "$p" --arg cs "$cs" \
      '.[] | select(.scope == "project" and .project == $p and .backend == $cs) | .role' | sort -u); do
      entries=$(api "$node" GET /api/candidates | jq -c --arg p "$p" --arg r "$role" --arg cs "$cs" \
        '{candidates: ([.[] | select(.scope == "project" and .project == $p and .role == $r and .backend != $cs)] | sort_by(.position) | map({backend, model}))}')
      if [ "$(printf '%s' "$entries" | jq '.candidates | length')" = 0 ]; then
        warn "$node: $p/$role would be empty without $cs; left as it is"
        continue
      fi
      say "  $node: $p/$role: remove $cs"
      [ "$dry" = 1 ] || api "$node" PUT "/api/projects/$p/candidates/$role" "$entries" >/dev/null
    done
  done
}

# add_to_lists NODE CALLSIGN: put the seat back in the roles it had (or DEFAULT_ROLES).
add_to_lists() {
  local node=$1 cs=$2 p roles
  state_init
  for p in $PROJECTS; do
    roles=$(jq -c --arg n "$node" --arg cs "$cs" --arg p "$p" '.[$n][$cs][$p] // empty' "$STATE")
    [ -n "$roles" ] || roles=$(printf '%s\n' $DEFAULT_ROLES | jq -R . | jq -sc .)
    # roles the seat is not already in
    roles=$(api "$node" GET /api/candidates | jq -c --arg p "$p" --arg cs "$cs" --argjson want "$roles" \
      '($want - [.[] | select(.scope == "project" and .project == $p and .backend == $cs) | .role])')
    [ "$roles" = "[]" ] && continue
    say "  $node: $p: add $cs to $(printf '%s' "$roles" | jq -r 'join(", ")')"
    [ "$dry" = 1 ] || api "$node" POST "/api/projects/$p/candidates/append" \
      "$(jq -nc --arg cs "$cs" --argjson r "$roles" '{backend: $cs, model: $cs, roles: $r}')" >/dev/null
  done
}

# wait_state NODE CALLSIGN STATE: poll until the seat reaches STATE.
wait_state() {
  local node=$1 cs=$2 want=$3 i s=""
  for i in $(seq 1 "$WAIT_SECONDS"); do
    s=$(api "$node" GET /api/seats/managed | jq -r --arg cs "$cs" '.[] | select(.callsign == $cs) | .state')
    [ "$s" = "$want" ] && return 0
    sleep 1
  done
  die "$node: seat $cs is '$s', wanted '$want' after ${WAIT_SECONDS}s"
}

stop_seat() {
  local node=$1 cs=$2 st=$3
  if [ "$st" = stopped ]; then say "  $node: $cs already stopped"; return 0; fi
  say "  $node: stop $cs"
  [ "$dry" = 1 ] && return 0
  api "$node" POST "/api/seats/managed/$cs/stop?node=local" >/dev/null
  wait_state "$node" "$cs" stopped
}

start_seat() {
  local node=$1 cs=$2 st=$3
  if [ "$st" = running ]; then say "  $node: $cs already running"; return 0; fi
  say "  $node: start $cs"
  [ "$dry" = 1 ] && return 0
  api "$node" POST "/api/seats/managed/$cs/start?node=local" >/dev/null
  wait_state "$node" "$cs" running
}

show_status() {
  local node p
  for node in mac rocky; do
    say "== $node"
    shift_seats "$node" | while IFS=$'\t' read -r cs st _; do
      printf '  %-12s %-9s in lists:' "$cs" "$st"
      for p in $PROJECTS; do
        printf ' %s[%s]' "$p" "$(api "$node" GET /api/candidates | jq -r --arg p "$p" --arg cs "$cs" \
          '[.[] | select(.scope == "project" and .project == $p and .backend == $cs) | .role] | unique | join(",")')"
      done
      printf '\n'
    done
    say "  running efforts+jobs: $(busy "$node")"
  done
  check_names
}

# check_names: the shared logins' seats are named fb-<login><a..d> (SEAT_NAME_PATTERN) and carry the same
# names on both nodes, so a login moves by name. Prints what is off; never changes anything.
check_names() {
  local node cs st _a mac_names rocky_names bad=0
  for node in mac rocky; do
    while IFS=$'\t' read -r cs st _a; do
      [ -n "$cs" ] || continue
      if ! printf '%s\n' "$cs" | grep -Eq "$SEAT_NAME_PATTERN"; then
        warn "$node: seat $cs does not match $SEAT_NAME_PATTERN (rename it with the Rename button or POST /api/seats/managed/$cs/rename)"
        bad=1
      fi
    done <<<"$(shift_seats "$node")"
  done
  mac_names=$(shift_seats mac | cut -f1 | sort)
  rocky_names=$(shift_seats rocky | cut -f1 | sort)
  if [ -n "$rocky_names" ] && [ "$mac_names" != "$rocky_names" ]; then
    warn "the two nodes name the shared logins' seats differently:"
    diff <(printf '%s\n' "$mac_names") <(printf '%s\n' "$rocky_names") | sed 's/^/  /' >&2 || true
    bad=1
  fi
  [ "$bad" = 0 ] && say "names: ok"
  return 0
}

# shift_logins FROM TO: stop FROM's seats for the shared logins, then start TO's seats for them.
shift_logins() {
  local from=$1 to=$2 n cs st
  n=$(busy "$from")
  if [ "$n" != 0 ] && [ "$force" = 0 ]; then
    die "$from has $n running effort(s) or job(s); wait, or pass --force"
  fi
  # every shared login needs a seat on the receiving node, or nothing is released
  local acc missing=""
  for acc in $SHIFT_ACCOUNTS; do
    shift_seats "$to" | awk -F'\t' -v a="$acc" '$3 == a {f = 1} END {exit !f}' || missing="$missing $acc"
  done
  [ -z "$missing" ] || die "$to has no seat for:$missing; create it in the Seats UI first (nothing was changed)"
  [ "$dry" = 1 ] && say "(dry run: nothing is changed)"
  say "== $from lets go of the shared logins"
  from_seats=$(shift_seats "$from")
  [ -n "$from_seats" ] || say "  $from: no seats for the shared logins"
  while IFS=$'\t' read -r cs st _; do
    [ -n "$cs" ] || continue
    stop_seat "$from" "$cs" "$st"
    drop_from_lists "$from" "$cs"
  done <<<"$from_seats"
  say "== $to takes the shared logins"
  to_seats=$(shift_seats "$to")
  [ -n "$to_seats" ] || warn "$to has no seats for the shared logins; create them in the Seats UI, then run this again"
  while IFS=$'\t' read -r cs st _; do
    [ -n "$cs" ] || continue
    add_to_lists "$to" "$cs"
    start_seat "$to" "$cs" "$st"
  done <<<"$to_seats"
  say "done"
}

case "$cmd" in
  status) show_status ;;
  to-mac) shift_logins rocky mac ;;
  to-rocky) shift_logins mac rocky ;;
esac
