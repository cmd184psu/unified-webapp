#!/usr/bin/env bash
# Peer-split smoke: a throwaway hello-world project, two efforts, one moved to the builder and
# back, both merged into one feature branch. Local model only, no tmux, no git server.
# Everything it needs comes from scripts/peer-split/spec.env and frd.json.
#
#   scripts/agentflow-peer-split-smoke.sh [--keep]     # --keep: leave repos and projects
#   AFS_MODE=live scripts/...                          # real model instead of the scripted fake
#   --wipe removes a kept project and stops the fake;  --add-b adds effort B after A is moved
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=peer-split/spec.env
. "${AFS_SPEC:-$here/peer-split/spec.env}"
AFS_BACKEND="$AFS_BACKEND-$(date +%H%M%S)"   # a retired backend name cannot be registered again
FRD="${AFS_FRD:-$here/peer-split/frd.json}"
KEEP=0; [ "${1:-}" = "--keep" ] && KEEP=1
WIPE_ONLY=0; [ "${1:-}" = "--wipe" ] && WIPE_ONLY=1
ADD_B=0; [ "${1:-}" = "--add-b" ] && ADD_B=1
MKEY="${AFS_MAC_KEY:-$(cat "$AFS_MAC_KEYFILE" 2>/dev/null)}"
BKEY="${AFS_BLD_KEY:-$(cat "$AFS_BLD_KEYFILE" 2>/dev/null)}"
T0=$(date +%s); fails=0

mac() { local m=$1 p=$2; shift 2; curl -sS -m 60 -X "$m" -H "Host: $AFS_MAC_HOST" ${MKEY:+-H "Authorization: Bearer $MKEY"} -H 'Content-Type: application/json' "$AFS_MAC_URL$p" "$@"; }
bld() { local m=$1 p=$2; shift 2; curl -sS -m 60 -X "$m" -H "Authorization: Bearer $BKEY" -H 'Content-Type: application/json' "$AFS_BLD_URL$p" "$@"; }
say() { printf '[%3ds] %s\n' $(( $(date +%s) - T0 )) "$*"; }
ok()  { say "PASS $*"; }
bad() { say "FAIL $*"; fails=$((fails+1)); }
code() { # code <fn> <method> <path> [curl args]: print the HTTP status only
  local f=$1; shift; "$f" "$@" -o /dev/null -w '%{http_code}'; }
over() { [ $(( $(date +%s) - T0 )) -gt "$AFS_BUDGET" ]; }

retire_backend() { "$1" POST /api/backends/$AFS_BACKEND/retire -d '{}' -o /dev/null 2>&1; }
wipe_node() { # wipe_node mac|bld : stop, abandon open efforts, delete the project
  local f=$1 s=$AFS_SLUG ids id repo
  # abandoning an effort needs its repository: recreate a stub if a previous run lost it
  repo=$("$f" GET /api/projects/$s 2>/dev/null | jq -r '.repo_path // empty' 2>/dev/null)
  if [ -n "$repo" ]; then
    if [ "$f" = mac ]; then [ -d "$repo" ] || { mkdir -p "$repo" && git init -q -b main "$repo" && git -C "$repo" -c user.name=afs -c user.email=afs@localhost commit -q --allow-empty -m stub; }
    else ssh "$AFS_BLD_SSH" "[ -d '$repo' ] || { mkdir -p '$repo' && git init -q -b main '$repo' && git -C '$repo' -c user.name=afs -c user.email=afs@localhost commit -q --allow-empty -m stub; }"; fi
  fi
  "$f" POST /api/projects/$s/run/stop -d '{}' >/dev/null 2>&1
  ids=$("$f" GET /api/projects/$s/efforts 2>/dev/null | jq -r '(if type=="array" then . else .efforts end)[]? | select(.status!="complete" and .status!="abandoned") | .id' 2>/dev/null)
  # an effort moved to a peer is taken back first (the owner decides); that also tells the peer to drop its copy
  for id in $ids; do "$f" POST /api/projects/$s/efforts/$id/cancel-move -d '{}' >/dev/null 2>&1; "$f" POST /api/projects/$s/efforts/$id/abandon -d '{}' >/dev/null 2>&1; done
  "$f" DELETE /api/projects/$s >/dev/null 2>&1
}
wipe() {
  wipe_node mac; wipe_node bld; retire_backend mac; retire_backend bld
  mac PUT /api/peers/$AFS_PEER_BLD/projects/$AFS_SLUG -d '{"allowed":false}' >/dev/null 2>&1
  rm -rf "$AFS_MAC_DIR"
  ssh "$AFS_BLD_SSH" "rm -rf '$AFS_BLD_DIR'" 2>/dev/null
}
setpoll() { for f in mac bld; do "$f" PUT /api/settings -d "{\"peer_poll_seconds\":\"$1\"}" -o /dev/null; done; }
finish() {
  [ "$AFS_POLL" != "$AFS_POLL_DEFAULT" ] && [ $WIPE_ONLY = 0 ] && setpoll "$AFS_POLL_DEFAULT"
  [ $KEEP = 1 ] || stop_fake
  if [ $KEEP = 1 ]; then say "kept (--keep): $AFS_MAC_DIR here, $AFS_BLD_DIR on the builder, project $AFS_SLUG on both"; else wipe
    if [ "$(code mac GET /api/projects/$AFS_SLUG)" = 200 ]; then
      say "WARN the Mac still has project $AFS_SLUG after cleanup (cancel-move and abandon both failed); scripts/peer-split/clear-stuck.sh clears it"
      fails=$((fails+1))
    else say "cleaned both sides"; fi
  fi
  say "done: $fails failure(s)"; exit $((fails>0))
}
trap 'say interrupted; finish' INT TERM

[ $WIPE_ONLY = 1 ] && { say "wiping the test project from both nodes"; wipe; [ -f /tmp/afs-fake.pid ] && kill "$(cat /tmp/afs-fake.pid)" 2>/dev/null; rm -f /tmp/afs-fake.pid; exit 0; }
mkeffort() { # mkeffort <key> : create on the Mac, seed its approved queue, print the id
  local k=$1 title tasks id
  title=$(jq -r --arg k "$k" '.efforts[]|select(.key==$k)|.title' "$FRD")
  id=$(mac POST /api/projects/$AFS_SLUG/efforts -d "$(jq -n --arg t "$title" '{title:$t}')" | jq -r .id)
  tasks=$(jq -c --arg k "$k" '[.efforts[]|select(.key==$k)|.tasks[]|{key,phase,title,prompt,acceptance,files_touched}]' "$FRD")
  mac POST /api/projects/$AFS_SLUG/efforts/$id/queue/seed -d "{\"tasks\":$tasks}" -o /dev/null
  echo "$id"
}
[ $ADD_B = 1 ] && { EB=$(mkeffort B); say "effort B=$EB created on the Mac (A must already be moved)"; exit 0; }
if [ "$AFS_MODE" = fake ]; then
  WORKER_MODELS=$(jq -c --arg m "$AFS_MODEL" '.worker_models // [$m]' "$AFS_FAKE_SCRIPT")
  REVIEWER_MODELS=$(jq -c --arg m "$AFS_MODEL" '.reviewer_models // [$m]' "$AFS_FAKE_SCRIPT")
  ALL_MODELS=$(jq -c --arg m "$AFS_MODEL" '.models // [$m]' "$AFS_FAKE_SCRIPT")
else
  [ "$AFS_SCENARIO" = happy ] || { echo "scenario $AFS_SCENARIO needs the fake model (AFS_MODE=fake)"; exit 1; }
  WORKER_MODELS=$(jq -nc --arg m "$AFS_MODEL" '[$m]'); REVIEWER_MODELS=$WORKER_MODELS; ALL_MODELS=$WORKER_MODELS
fi
FAKE_PID=/tmp/afs-fake.pid
stop_fake() { [ -f $FAKE_PID ] && kill "$(cat $FAKE_PID)" 2>/dev/null; rm -f $FAKE_PID; }
if [ "$AFS_MODE" = fake ]; then
  stop_fake
  ( cd "$here/.." && go build -o "$AFS_FAKE_BIN" ./cmd/afmodel ) || { echo "cannot build the fake model"; exit 1; }
  "$AFS_FAKE_BIN" replay -listen ":$AFS_FAKE_PORT" -dir /tmp -script "$AFS_FAKE_SCRIPT" >/tmp/afs-fake.log 2>&1 &
  echo $! > $FAKE_PID; sleep 1
  AFS_OLLAMA_URL="http://$AFS_FAKE_HOST:$AFS_FAKE_PORT"
fi
[ "$AFS_POLL" != "$AFS_POLL_DEFAULT" ] && setpoll "$AFS_POLL"
say "start; mode $AFS_MODE, model $AFS_MODEL on $AFS_BACKEND ($AFS_OLLAMA_URL); budget ${AFS_BUDGET}s"
wipe

# --- repos: local git on the Mac, bare origin and a clone on the builder -----------------------
git init -q -b main "$AFS_MAC_REPO" || { bad "git init"; finish; }
( cd "$AFS_MAC_REPO" && printf '# hello\n' > README.md && git add . \
  && git -c user.name=afs -c user.email=afs@localhost commit -q -m 'smoke: start' ) || { bad "seed commit"; finish; }
ssh "$AFS_BLD_SSH" "mkdir -p '$AFS_BLD_DIR' && git init -q --bare -b main '$AFS_BLD_ORIGIN'" || { bad "builder origin"; finish; }
git -C "$AFS_MAC_REPO" remote add origin "ssh://$AFS_BLD_SSH$AFS_BLD_ORIGIN" \
  && git -C "$AFS_MAC_REPO" push -q origin main || { bad "push to the temporary origin"; finish; }
ssh "$AFS_BLD_SSH" "git clone -q '$AFS_BLD_ORIGIN' '$AFS_BLD_REPO' && git -C '$AFS_BLD_REPO' config user.name afs && git -C '$AFS_BLD_REPO' config user.email afs@localhost" \
  || { bad "builder clone"; finish; }
ok "repos: Mac working repo, builder bare origin and clone"

# --- the local model backend, on both nodes ------------------------------------------------------
for f in mac bld; do
  c=$(code $f POST /api/backends -d "$(jq -n --arg n "$AFS_BACKEND" --arg h "$AFS_OLLAMA_URL" --argjson ms "$ALL_MODELS" \
    '{name:$n,host:$h,api_type:"ollama",slots:1,hosted:false,paid:false,models:[$ms[]|{model:.,paid:false,context_tokens:32768}]}')")
  [ "$c" = 201 ] || [ "$c" = 200 ] || { bad "register backend $AFS_BACKEND on $f: $c"; finish; }
done
ok "backend $AFS_BACKEND ($AFS_OLLAMA_URL) on both nodes"

# --- projects, candidates, same-family override, grants ----------------------------------------
mkproj() { # mkproj <fn> <repo>
  local f=$1 repo=$2 c
  c=$(code "$f" POST /api/projects -d "$(jq -n --arg s "$AFS_SLUG" --arg r "$repo" '{slug:$s,repo_path:$r,model_scope:"any",allow_same_family_review:true}')")
  [ "$c" = 201 ] || [ "$c" = 200 ] || { bad "create project on $f: $c"; return 1; }
  for role in worker reviewer; do
    local list=$WORKER_MODELS; [ $role = reviewer ] && list=$REVIEWER_MODELS
    "$f" PUT /api/projects/$AFS_SLUG/candidates/$role \
      -d "$(jq -n --arg b "$AFS_BACKEND" --argjson ms "$list" '{candidates:[$ms[]|{backend:$b,model:.}]}')" -f -o /dev/null || { bad "candidates $role on $f"; return 1; }
  done
}
mkproj mac "$AFS_MAC_REPO" && mkproj bld "$AFS_BLD_REPO" || finish
for g in visibility transfer; do
  [ $g = visibility ] && sfx="" || sfx="/transfer"
  mac PUT "/api/peers/$AFS_PEER_BLD/projects/$AFS_SLUG$sfx" -d '{"allowed":true}' -o /dev/null
  bld PUT "/api/peers/$AFS_PEER_MAC/projects/$AFS_SLUG$sfx" -d '{"allowed":true}' -o /dev/null
done
ok "projects on both nodes, same-family override on, grants set"

# --- precanned FRD -> effort A, moved to the builder; effort B stays on the Mac -----------------
EA=$(mkeffort A); say "effort A=$EA created on the Mac"
if [ "${AFS_STOP_AFTER:-}" = setup ]; then
  KEEP=1
  say "SETUP READY for a hand test. On the Mac ($AFS_MAC_HOST) project $AFS_SLUG has effort A=$EA (hello.sh). Effort B (USAGE.md) is added after A is moved: only one effort per project can be active."
  say "  1. Move A to the builder: in the UI, effort A -> move to peer '$AFS_PEER_BLD'  (API: POST /api/peers/$AFS_PEER_BLD/delegate)."
  say "  2. Add B on the Mac:  scripts/agentflow-peer-split-smoke.sh --add-b"
  say "  3. Start the project run on both nodes. B runs here, A runs on the builder."
  say "  4. When A is complete on the builder its result returns; start the Mac run once more to integrate it."
  say "  5. Clean up with: scripts/agentflow-peer-split-smoke.sh --wipe"
  finish
fi
estat() { "$1" GET /api/projects/$AFS_SLUG/efforts/$2 | jq -r '.status+"|"+.integration_branch'; }
# waitdone <node> <effort> : poll until the effort is complete (or failed / over budget); prints its status
waitdone() {
  local st
  while ! over; do
    st=$(estat "$1" "$2"); case "$st" in complete*|*failed*|abandoned*) break;; esac; sleep 3
  done
  echo "${st%%|*}"
}

if [ "$AFS_TOPOLOGY" = single ]; then
  # the Mac alone: A, then B (a project has one active effort at a time)
  mac POST /api/projects/$AFS_SLUG/run/start -d '{}' -o /dev/null
  sa=$(waitdone mac "$EA"); [ "$sa" = complete ] && ok "effort A completed on the Mac" || bad "effort A did not complete ($sa)"
  EB=$(mkeffort B); say "effort B=$EB created on the Mac"
  mac POST /api/projects/$AFS_SLUG/run/start -d '{}' -o /dev/null
  sb=$(waitdone mac "$EB"); [ "$sb" = complete ] && ok "effort B completed on the Mac" || bad "effort B did not complete ($sb)"
else
REQ=$(printf '%032x' "$(date +%s)")
out=$(mac POST /api/peers/$AFS_PEER_BLD/delegate -d "$(jq -n --arg r "$REQ" --arg p "$AFS_SLUG" --argjson e "$EA" '{request_id:$r,project:$p,effort:$e}')" -w ' [%{http_code}]')
say "move A -> builder: $out"
[ -n "${AFS_STOP_AFTER:-}" ] && [ "$AFS_STOP_AFTER" = move ] && { KEEP=1; finish; }

# effort B stays on the Mac; A runs on the builder
EB=$(mkeffort B); say "effort B=$EB created on the Mac"
mac POST /api/projects/$AFS_SLUG/run/start -d '{}' -o /dev/null
bld POST /api/projects/$AFS_SLUG/run/start -d '{}' -o /dev/null
ok "both nodes started"

BA=$(bld GET /api/projects/$AFS_SLUG/efforts | jq -r '.[0].id')
if [ "$AFS_SCENARIO" = cancel ]; then
  # the owner changes its mind: take A back from the builder and drop it; the builder's copy must go too
  sleep 3
  c=$(code mac POST /api/projects/$AFS_SLUG/efforts/$EA/cancel-move -d '{"abandon":true}')
  [ "$c" = 200 ] && ok "cancel-move on effort A accepted" || bad "cancel-move returned $c"
  [ "$(estat mac $EA | cut -d'|' -f1)" = abandoned ] && ok "A is abandoned on the Mac" || bad "A not abandoned on the Mac"
  n=0; while [ $n -lt 20 ] && [ "$(estat bld $BA | cut -d'|' -f1)" != abandoned ]; do sleep 2; n=$((n+1)); done
  [ "$(estat bld $BA | cut -d'|' -f1)" = abandoned ] && ok "the builder's copy of A was abandoned" || bad "the builder's copy of A is still $(estat bld $BA)"
  sb=$(waitdone mac "$EB"); [ "$sb" = complete ] && ok "effort B completed on the Mac" || bad "effort B did not complete ($sb)"
  if [ -n "$(git -C "$AFS_MAC_REPO" branch --list "agentflow/effort-$EA")" ] && git -C "$AFS_MAC_REPO" log --format=%s "agentflow/effort-$EA" | grep -q "merge peer result"; then bad "a cancelled effort's result was merged"; else ok "nothing from the cancelled effort was merged"; fi
  finish
fi
mrem=""
while ! over; do
  sb=$(estat mac $EB); sa=$(estat bld $BA)
  [ "$sb|$sa" != "$mrem" ] && say "B(mac) ${sb%%|*}   A(builder) ${sa%%|*}"; mrem="$sb|$sa"
  case "$sb$sa" in *failed*|*abandoned*) bad "an effort failed: $sb / $sa"; break;; esac
  [ "${sb%%|*}" = complete ] && [ "${sa%%|*}" = complete ] && break
  sleep 3
done
[ "${sb%%|*}" = complete ] && ok "effort B completed on the Mac" || bad "effort B did not complete ($sb)"
[ "${sa%%|*}" = complete ] && ok "effort A completed on the builder" || bad "effort A did not complete ($sa)"

# --- A's result comes back: the Mac integrates it as a merge on effort A's branch ----------------
mac POST /api/projects/$AFS_SLUG/run/start -d '{}' -o /dev/null   # the Mac's own run does the integration
pr=""
while ! over; do
  pr=$(mac GET /api/projects/$AFS_SLUG/efforts/$EA/peer-result | jq -r '.state+" "+(.blocker//"")')
  case "$pr" in integrated*) break;; esac; sleep 2
done
case "$pr" in integrated*) ok "A's result is back on the Mac and integrated";; *) bad "A's result did not come back ($pr)";; esac
fi

# --- merge both efforts into the agreed feature branch and check the program ---------------------
R="$AFS_MAC_REPO"; G="git -C $R -c user.name=afs -c user.email=afs@localhost"
if $G checkout -q -b "$AFS_FEATURE" main 2>/dev/null \
   && $G merge -q --no-edit "agentflow/effort-$EA" 2>/dev/null && $G merge -q --no-edit "agentflow/effort-$EB" 2>/dev/null; then
  ok "both efforts merged into $AFS_FEATURE"
else bad "merging into $AFS_FEATURE"; fi
while IFS=$'\t' read -r f needle; do
  if $G show "$AFS_FEATURE:$f" 2>/dev/null | grep -q "$needle"; then ok "$f is on $AFS_FEATURE"; else bad "$f missing or wrong on $AFS_FEATURE"; fi
done < <(jq -r '.expect|to_entries[]|[.key,.value]|@tsv' "$FRD")
got=$(cd "$R" && printf 'Steve\n' | sh ./hello.sh 2>&1 | tail -1)
[ "$got" = "Hello world, Steve!" ] && ok "hello.sh prints: $got" || bad "hello.sh printed: $got"
# --- scenario checks against what the fake model was asked --------------------------------------
if [ "$AFS_MODE" = fake ]; then
  FLOG=$(curl -s "http://127.0.0.1:$AFS_FAKE_PORT/_afm/log")
  nlog() { echo "$FLOG" | jq "[.[]|select($1)]|length"; }
  exp=$(jq -c '.expect // {}' "$AFS_FAKE_SCRIPT")
  for m in $(echo "$exp" | jq -r '.fail_models[]?'); do
    n=$(nlog ".model==\"$m\" and .kind==\"fail\""); [ "$n" -ge 1 ] && ok "$m refused work ($n times), as scripted" || bad "$m was never asked or never failed"
  done
  for m in $(echo "$exp" | jq -r '.served_models[]?'); do
    n=$(nlog ".model==\"$m\" and .kind!=\"fail\""); [ "$n" -ge 1 ] && ok "work moved to $m ($n replies)" || bad "work never moved to $m"
  done
  for k in $(echo "$exp" | jq -r '.min_conversations // {} | keys[]'); do
    want=$(echo "$exp" | jq -r --arg k "$k" '.min_conversations[$k]'); n=$(nlog ".scenario==\"$k\" and .step==0")
    [ "$n" -ge "$want" ] && ok "scenario $k ran ($n conversation(s))" || bad "scenario $k never ran"
  done
fi
if over; then bad "over the ${AFS_BUDGET}s budget"; fi
finish
