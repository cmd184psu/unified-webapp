#!/usr/bin/env python3
"""af.py: drive AgentFlow from the shell without long one-liners.

  af.py submit FRD.json [--no-yolo]   create an effort from an FRD file, approve it, turn YOLO on
  af.py status [EFFORT]               efforts, open stages, task table, attention, last events
  af.py issue TITLE [DESCRIPTION]     file a weak-point issue under the AF weak-points story
  af.py watch [MINUTES]               print a line when something needs a person (halt, block, merge, stall)
  af.py wait                          block until something needs a person, print why, exit (run it in the background)
  af.py retry EFFORT TASK             retry a task without cleaning its worktree
  af.py candidates ROLE               show the project's candidates for a role
  af.py first ROLE BACKEND...         move these backends to the front of the project's candidates for a role

Settings come from the environment (AF_URL, AF_HOST, AF_PROJECT, TRACKER_HOST, AF_DB); the defaults are this machine's.
"""
import json
import os
import sqlite3
import sys
import time
import urllib.error
import urllib.request

URL = os.environ.get("AF_URL", "http://localhost:8787")
HOST = os.environ.get("AF_HOST", "agentflow.applepipro.cmdhome.net")
PROJECT = os.environ.get("AF_PROJECT", "unified-webapp")
TRACKER_HOST = os.environ.get("TRACKER_HOST", "issues.applepipro.cmdhome.net")
TEAM = os.environ.get("TRACKER_TEAM", "b7cfc03387f26619c612a577")
STORY = os.environ.get("TRACKER_STORY", "cf6b5575f4b080e54fdb0874")
DB = os.environ.get("AF_DB", "/opt/unified-webapp/data/agentflow/agentflow.db")
P = f"/api/projects/{PROJECT}"


def call(method, path, body=None, host=HOST):
    req = urllib.request.Request(
        URL + path, method=method, data=None if body is None else json.dumps(body).encode(),
        headers={"Host": host, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            raw = r.read()
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        return {"error": e.read().decode()[:400], "http": e.code}


def db():
    c = sqlite3.connect(f"file:{DB}?mode=ro", uri=True)
    c.row_factory = sqlite3.Row
    return c


def submit(args):
    path = args[0]
    frd = json.load(open(path))
    eff = call("POST", f"{P}/efforts", {"title": frd["title"]})
    if "id" not in eff:
        sys.exit(f"create failed: {eff}")
    eid = eff["id"]
    for step, r in (
        ("frd", call("PUT", f"{P}/efforts/{eid}/frd", frd)),
        ("yolo", {} if "--no-yolo" in args else call("POST", f"{P}/efforts/{eid}/yolo", {"on": True, "confirm": True})),
        ("approve", call("POST", f"{P}/efforts/{eid}/frd/approve", {})),
    ):
        if "error" in r:
            sys.exit(f"{step} failed: {r['error']}")
    print(f"effort {eid} planning: {frd['title'][:90]}")


def status(args):
    c = db()
    for e in c.execute("select id,status,run_state from efforts order by id"):
        print(f"effort {e['id']}: {e['status']} / run {e['run_state']}")
    eid = int(args[0]) if args else (c.execute("select max(id) from efforts").fetchone()[0] or 0)
    for s in c.execute("select id,role,state,backend,datetime(started/1000,'unixepoch','localtime') t from stages where state<>'done'"):
        print(f"  open stage {s['id']} {s['role']} on {s['backend']} since {s['t']}")
    rows = c.execute(
        "select t.task_key k,(select count(*) from attempts a where a.task=t.id) n,"
        "(select outcome from attempts a where a.task=t.id order by a.id desc limit 1) o "
        "from tasks t join queues q on q.id=t.queue where q.effort=? order by t.id", (eid,)).fetchall()
    if rows:
        done = sum(1 for r in rows if r["o"] == "passed")
        print(f"  tasks {done}/{len(rows)} passed: " + " ".join(f"{r['k']}:{r['o'] or ('run' if r['n'] else '-')}({r['n']})" for r in rows if r["o"] != "passed"))
    att = call("GET", "/api/attention")
    for i in att if isinstance(att, list) else []:
        print(f"  attention {i.get('kind')}: {i.get('message', '')[:160]}")
    for ev in c.execute("select id,datetime(ts/1000,'unixepoch','localtime') t,action,substr(detail_json,1,100) d from events where action not like 'stage.home%' order by id desc limit 3"):
        print(f"  event {ev['id']} {ev['t']} {ev['action']} {ev['d']}")


def issue(args):
    desc = args[1] if len(args) > 1 else ""
    r = call("POST", "/api/issues", {"teamId": TEAM, "storyId": STORY, "title": args[0], "description": desc}, host=TRACKER_HOST)
    print(r.get("identifier") or r)


def watch(args):
    limit = float(args[0]) * 60 if args else 1800
    c = db()
    last = c.execute("select coalesce(max(id),0) from events").fetchone()[0]
    prev, same, start = None, 0, time.time()
    hot = ("plan.halted", "release.blocked", "release.merged", "release.published", "run.complete",
           "compile.halted", "run.halted", "stall.detected")
    while time.time() - start < limit:
        c = db()
        for ev in c.execute("select id,action,substr(detail_json,1,160) d from events where id>? order by id", (last,)):
            last = ev["id"]
            a = ev["action"]
            if a in hot or "halt" in a or "stuck" in a or "exhaust" in a:
                print(f"{ev['id']} {a} {ev['d']}", flush=True)
        cur = (tuple(r[0] for r in c.execute("select id||state||outcome from stages where state<>'done'")),
               c.execute("select max(id) from stages").fetchone()[0])
        active = c.execute("select count(*) from efforts where status not in ('complete','abandoned')").fetchone()[0]
        same = same + 1 if active and cur == prev else 0
        prev = cur
        if same == 60:
            print(f"NO PROGRESS 30min: stages unchanged {cur}", flush=True)
        time.sleep(30)


HOT = ("plan.halted", "compile.halted", "run.halted", "release.published", "run.complete")
QUIET_KINDS = ("stalled", "task_resolved")
SETTLE_SECONDS = 600
NO_PROGRESS_SECONDS = 2700
POLL_SECONDS = 30


def hot_event(c, last):
    for ev in c.execute("select id,action,substr(detail_json,1,200) d from events where id>? order by id", (last,)):
        if ev["action"] in HOT or "exhaust" in ev["action"]:
            return ev["id"], f"{ev['action']} {ev['d']}"
    return None, ""


def person_items():
    items = call("GET", "/api/attention")
    if not isinstance(items, list):
        return {}
    return {f"{i.get('kind')}|{i.get('task')}|{i.get('message', '')[:80]}": i for i in items if i.get("kind") not in QUIET_KINDS}


def stage_state(c):
    rows = tuple(r[0] for r in c.execute("select id||state||outcome from stages where state<>'done'"))
    return rows, c.execute("select max(id) from stages").fetchone()[0]


def wait(args):
    c = db()
    last = c.execute("select coalesce(max(id),0) from events").fetchone()[0]
    first_seen, prev_stages, unchanged_since = {}, None, time.time()
    while True:
        c = db()
        found, why = hot_event(c, last)
        if found:
            print(f"EVENT: {why}")
            return
        last = c.execute("select coalesce(max(id),0) from events").fetchone()[0]
        now = time.time()
        items = person_items()
        first_seen = {k: first_seen.get(k, now) for k in items}
        for key, since in first_seen.items():
            if now - since >= SETTLE_SECONDS:
                print(f"ATTENTION for {int((now - since) / 60)} min: {items[key].get('kind')} {items[key].get('message', '')[:200]}")
                return
        stages = stage_state(c)
        active = c.execute("select count(*) from efforts where status not in ('complete','abandoned')").fetchone()[0]
        if stages != prev_stages or not active:
            prev_stages, unchanged_since = stages, now
        elif now - unchanged_since >= NO_PROGRESS_SECONDS:
            print(f"NO PROGRESS for {int((now - unchanged_since) / 60)} min: open stages {stages[0]}")
            return
        time.sleep(POLL_SECONDS)


def retry(args):
    r = call("POST", f"{P}/efforts/{args[0]}/tasks/{args[1]}/retry", {"clean": False})
    print(r.get("status") or r)


def candidates(args):
    for x in call("GET", "/api/candidates"):
        if x["role"] == args[0] and (x["scope"] == "global" or x.get("project") == PROJECT):
            print(x["scope"], x["position"], x["backend"], x["model"])


def first(args):
    role, front = args[0], args[1:]
    rows = [x for x in call("GET", "/api/candidates") if x["role"] == role and x["scope"] == "project" and x.get("project") == PROJECT]
    rows.sort(key=lambda x: x["position"])
    moved = [x for x in rows if x["backend"] in front]
    kept = [x for x in rows if x["backend"] not in front]
    moved.sort(key=lambda x: front.index(x["backend"]))
    order = [{"backend": x["backend"], "model": x["model"]} for x in moved + kept]
    result = call("PUT", f"{P}/candidates/{role}", {"candidates": order})
    if isinstance(result, dict):
        sys.exit(result.get("error", "failed"))
    print(" ".join(x["backend"] for x in moved + kept))


def main():
    cmds = {"first": first, "submit": submit, "status": status, "issue": issue, "watch": watch, "wait": wait, "retry": retry, "candidates": candidates}
    if len(sys.argv) < 2 or sys.argv[1] not in cmds:
        print(__doc__)
        sys.exit(2)
    cmds[sys.argv[1]](sys.argv[2:])


if __name__ == "__main__":
    main()
