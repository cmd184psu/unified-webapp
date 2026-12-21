#!/usr/bin/env bash
# Turn a Freebuff login on or off on one node. A login is a "home" (home-1 .. home-4): the directory
# its seats share. Which seats belong to a home is read from the seat profiles, so nothing here knows
# an account or a seat name.
#
#   af-home.sh status [NODE]
#   af-home.sh disable NODE HOME...   stop the home's seats and take them out of the role lists
#   af-home.sh enable  NODE HOME...   put them back in the role lists and start them
#
# NODE is mac or rocky. Options: --dry-run (print, change nothing), --force (act while an effort or job
# is running on that node). A login is never live on two nodes: enable refuses while the same home has
# a seat running on the other node.
#
# Disable remembers where each seat was in the role lists (STATE_DIR/lists.json); enable puts it back
# there, or in DEFAULT_ROLES when nothing was saved. Seats are never created or deleted here.
#
# Config: $AF_HOME_CONF or ~/.config/af-home.conf (see scripts/af-home.conf.example). Needs curl, jq.
set -euo pipefail

CONF=${AF_HOME_CONF:-$HOME/.config/af-home.conf}
[ -r "$CONF" ] || { echo "af-home: no config at $CONF (copy scripts/af-home.conf.example)" >&2; exit 2; }
# shellcheck disable=SC1090
. "$CONF"
: "${MAC_API:?}" "${MAC_HOST:?}" "${ROCKY_API:?}" "${ROCKY_HOST:?}" "${PROJECTS:?}"
DEFAULT_ROLES=${DEFAULT_ROLES:-"worker reviewer critique"}
STATE_DIR=${STATE_DIR:-/opt/af-work/seat-shift}
WAIT_SECONDS=${WAIT_SECONDS:-90}
STATE="$STATE_DIR/lists.json"

usage() { echo "usage: $0 status [NODE] | disable NODE HOME... | enable NODE HOME...   [--dry-run] [--force]" >&2; exit 2; }

dry=0
force=0
args=()
for a in "$@"; do
  case "$a" in
    --dry-run) dry=1 ;;
    --force) force=1 ;;
    -*) usage ;;
    *) args+=("$a") ;;
  esac
done
[ ${#args[@]} -ge 1 ] || usage
cmd=${args[0]}
args=("${args[@]:1}")

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'af-home: %s\n' "$*" >&2; exit 1; }

check_node() { case $1 in mac | rocky) ;; *) die "node must be mac or rocky, not '$1'" ;; esac; }
other_node() { case $1 in mac) echo rocky ;; rocky) echo mac ;; esac; }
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

# seat_homes NODE: one line per managed seat: callsign, home, state. A seat's home is its profile's
# home, or its own callsign when the profile names none.
seat_homes() {
  local prof
  prof=$(api "$1" GET /api/settings | jq -c '(.seat_profiles // "{}") | fromjson? // {}')
  api "$1" GET /api/seats/managed | jq -r --argjson p "$prof" '.[] | [.callsign, ($p[.profile].home // .callsign), .state] | @tsv'
}

# home_seats NODE HOME: "callsign<TAB>state" for each seat of that home.
home_seats() { seat_homes "$1" | awk -F'\t' -v h="$2" '$2 == h {print $1 "\t" $3}'; }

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

refuse_if_busy() {
  local n
  [ "$force" = 1 ] && return 0
  n=$(busy "$1")
  [ "$n" = 0 ] || die "$1 has $n running effort(s) or job(s); wait, or pass --force"
}

do_disable() {
  local node=$1 h cs st seats
  shift
  [ $# -ge 1 ] || usage
  refuse_if_busy "$node"
  [ "$dry" = 1 ] && say "(dry run: nothing is changed)"
  for h in "$@"; do
    say "== disable $h on $node"
    seats=$(home_seats "$node" "$h")
    [ -n "$seats" ] || { warn "$node has no seats for $h"; continue; }
    while IFS=$'\t' read -r cs st; do
      stop_seat "$node" "$cs" "$st"
      drop_from_lists "$node" "$cs"
    done <<<"$seats"
  done
  say "done"
}

do_enable() {
  local node=$1 other h cs st seats there
  shift
  [ $# -ge 1 ] || usage
  other=$(other_node "$node")
  # a login is never live on two nodes: check every home before touching any
  for h in "$@"; do
    seats=$(home_seats "$node" "$h")
    [ -n "$seats" ] || die "$node has no seats for $h; create them in the Seats UI first (nothing was changed)"
    there=$(home_seats "$other" "$h" | awk -F'\t' '$2 != "stopped" {print $1}' | tr '\n' ' ')
    [ -z "$there" ] || die "$h is on in $other (running: $there); disable it there first (nothing was changed)"
  done
  refuse_if_busy "$node"
  [ "$dry" = 1 ] && say "(dry run: nothing is changed)"
  for h in "$@"; do
    say "== enable $h on $node"
    seats=$(home_seats "$node" "$h")
    while IFS=$'\t' read -r cs st; do
      add_to_lists "$node" "$cs"
      start_seat "$node" "$cs" "$st"
    done <<<"$seats"
  done
  say "done"
}

# status: for each home on each node, its seats' states and whether they are in the role lists.
show_status() {
  local node=$1 h cs st seats inlists p states n_in n
  say "== $node"
  for h in $(seat_homes "$node" | cut -f2 | sort -u); do
    seats=$(home_seats "$node" "$h")
    states=$(printf '%s\n' "$seats" | cut -f2 | sort | uniq -c | awk '{printf "%s%s %s", sep, $1, $2; sep=", "}')
    n=0
    n_in=0
    while IFS=$'\t' read -r cs st; do
      n=$((n + 1))
      for p in $PROJECTS; do
        if api "$node" GET /api/candidates | jq -e --arg p "$p" --arg cs "$cs" 'any(.[]; .scope == "project" and .project == $p and .backend == $cs)' >/dev/null; then
          n_in=$((n_in + 1))
          break
        fi
      done
    done <<<"$seats"
    inlists="in lists: $n_in of $n"
    printf '  %-8s %s seats (%s); %s\n' "$h" "$n" "$states" "$inlists"
  done
  say "  running efforts+jobs: $(busy "$node")"
}

case "$cmd" in
  status)
    if [ ${#args[@]} -ge 1 ]; then
      check_node "${args[0]}"
      show_status "${args[0]}"
    else
      show_status mac
      show_status rocky
    fi
    ;;
  disable | enable)
    [ ${#args[@]} -ge 2 ] || usage
    check_node "${args[0]}"
    "do_$cmd" "${args[@]}"
    ;;
  *) usage ;;
esac
