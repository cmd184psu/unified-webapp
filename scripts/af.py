#!/usr/bin/env python3
"""af.py: drive AgentFlow from the shell without long one-liners.

  af.py submit FRD.json [--no-yolo]   create an effort from an FRD file, approve it, turn YOLO on
  af.py status [EFFORT]               efforts, open stages, task table, attention, last events
  af.py issue TITLE [DESCRIPTION]     file a weak-point issue under the AF weak-points story
  af.py watch [MINUTES]               print a line when something needs a person (halt, block, merge, stall)
  af.py wait                          block until something needs a person, print why, exit (run it in the background)
  af.py notify TMUX_TARGET            run forever; type an alert line into that tmux pane when something needs a person
  af.py retry EFFORT TASK             retry a task without cleaning its worktree
  af.py candidates ROLE               show the project's candidates for a role
  af.py amend EFFORT TASK TEXT FILE...  add files and a sentence to a task, re-approve the queue, retry the task
  af.py copy FROM_ROLE TO_ROLE       give the project's TO_ROLE the same candidates as FROM_ROLE
  af.py first ROLE BACKEND...         move these backends to the front of the project's candidates for a role

Settings come from the environment (AF_URL, AF_HOST, AF_PROJECT, TRACKER_HOST, AF_DB); the defaults are this machine's.
"""
import json
import os
import sqlite3
import subprocess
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
TMUX = os.environ.get("TMUX_BIN", "tmux")


def person_items():
    items = call("GET", "/api/attention")
    if not isinstance(items, list):
        return {}
    return {f"{i.get('kind')}|{i.get('task')}|{i.get('message', '')[:80]}": i for i in items if i.get("kind") not in QUIET_KINDS}


def stage_state(c):
    rows = tuple(r[0] for r in c.execute("select id||state||outcome from stages where state<>'done'"))
    return rows, c.execute("select max(id) from stages").fetchone()[0]


def new_watch():
    c = db()
    return {"last": c.execute("select coalesce(max(id),0) from events").fetchone()[0],
            "first_seen": {}, "sent": set(), "stages": None, "unchanged": time.time()}


def hot_alert(c, state):
    for ev in c.execute("select id,action,substr(detail_json,1,160) d from events where id>? order by id", (state["last"],)):
        state["last"] = ev["id"]
        if ev["action"] in HOT or "exhaust" in ev["action"]:
            return f"{ev['action']} {ev['d']}"
    return ""


def attention_alert(state, now):
    items = person_items()
    state["first_seen"] = {k: state["first_seen"].get(k, now) for k in items}
    for key, since in state["first_seen"].items():
        if now - since >= SETTLE_SECONDS and key not in state["sent"]:
            state["sent"].add(key)
            return f"attention {int((now - since) / 60)} min: {items[key].get('kind')} {items[key].get('message', '')[:160]}"
    return ""


def progress_alert(c, state, now):
    stages = stage_state(c)
    active = c.execute("select count(*) from efforts where status not in ('complete','abandoned')").fetchone()[0]
    if stages != state["stages"] or not active:
        state["stages"], state["unchanged"] = stages, now
        return ""
    if now - state["unchanged"] < NO_PROGRESS_SECONDS or state.get("told_stages") == stages:
        return ""
    state["told_stages"] = stages
    return f"no progress for {int(NO_PROGRESS_SECONDS / 60)} min: open stages {stages[0]} (said once until something changes)"


def next_alert(state):
    c = db()
    now = time.time()
    return hot_alert(c, state) or attention_alert(state, now) or progress_alert(c, state, now)


def wait(args):
    state = new_watch()
    while True:
        alert = safe_next_alert(state)
        if alert:
            print(alert)
            return
        time.sleep(POLL_SECONDS)


def type_into(target, text):
    line = "[AF alert, automated] " + " ".join(text.split())[:300]
    subprocess.run([TMUX, "send-keys", "-t", target, "-l", line], check=True)
    subprocess.run([TMUX, "send-keys", "-t", target, "Enter"], check=True)


def safe_next_alert(state):
    try:
        return next_alert(state)
    except (urllib.error.URLError, sqlite3.Error, OSError) as err:
        print("watch: AF not answering, will retry:", err, flush=True)
        return ""


def notify(args):
    state = new_watch()
    while True:
        alert = safe_next_alert(state)
        if alert:
            type_into(args[0], alert)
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


def copy(args):
    src, dst = args
    rows = [x for x in call("GET", "/api/candidates") if x["role"] == src and x["scope"] == "project" and x.get("project") == PROJECT]
    rows.sort(key=lambda x: x["position"])
    result = call("PUT", f"{P}/candidates/{dst}", {"candidates": [{"backend": x["backend"], "model": x["model"]} for x in rows]})
    if isinstance(result, dict) and result.get("error"):
        sys.exit(result["error"])
    print(dst, "now has", " ".join(x["backend"] for x in rows))


def amend(args):
    eid, key, text, files = args[0], args[1], args[2], args[3:]
    base = f"{P}/efforts/{eid}"
    t = call("GET", f"{base}/tasks/{key}")
    body = {k: t[k] for k in ("title", "prompt", "acceptance", "files_touched", "depends_on", "risk", "risk_reason", "reference", "phase") if k in t}
    body["prompt"] = t["prompt"] + " " + text
    body["files_touched"] = sorted(set(t["files_touched"]) | set(files))
    edited = call("PUT", f"{base}/tasks/{key}", body)
    approved = call("POST", f"{base}/queue/approve", {"hash": edited["hash"]})
    print("approve:", approved.get("effort_status") or approved)
    print("retry:", call("POST", f"{base}/tasks/{key}/retry", {}).get("status"))


def main():
    cmds = {"amend": amend, "copy": copy, "first": first, "submit": submit, "status": status, "issue": issue, "watch": watch, "wait": wait, "notify": notify, "retry": retry, "candidates": candidates}
    if len(sys.argv) < 2 or sys.argv[1] not in cmds:
        print(__doc__)
        sys.exit(2)
    cmds[sys.argv[1]](sys.argv[2:])


if __name__ == "__main__":
    main()
