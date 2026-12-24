#!/usr/bin/env bash
# af-status.sh [effort-id]: one-screen AF status on this node (read-only). Default: the project's unfinished effort.
M="Host: agentflow.applepipro.cmdhome.net"; A=localhost:8787; DB=/opt/unified-webapp/data/agentflow/agentflow.db
P=$A/api/projects/unified-webapp
id=${1:-$(curl -s -H "$M" $P/efforts | jq -r '[.[]? | select(.status != "complete" and .status != "abandoned")][0].id // empty')}
if [ -n "$id" ] && [ "$(curl -s -H "$M" $P/efforts/$id | jq -r .id)" != null ]; then curl -s -H "$M" $P/efforts/$id | jq -r '"effort \(.id) \(.status) budget=\(.budget.state // "none") tokens=\(.budget.tokens // "-")"'; else echo "no active effort"; id=; fi
[ -n "$id" ] && sqlite3 $DB "select t.task_key||' '||ifnull((select group_concat(a.kind||':'||ifnull(a.outcome,'running'),',') from attempts a where a.task=t.id),'not started') from tasks t join queues q on q.id=t.queue where q.effort=$id order by t.task_key" | sed 's/^/  /'
sqlite3 $DB "select '  open stage '||id||' '||role||' '||backend||' '||state from stages where state<>'done' order by id" | head -6
curl -s -H "$M" $A/api/attention | jq -r '.[]?|"  ATTENTION \(.kind): \(.message|.[0:110])"'
curl -s -H "$M" $A/api/seats/managed | jq -r '[.[]|.state]|group_by(.)|map("\(.[0])=\(length)")|join(" ")|"  seats "+.'
