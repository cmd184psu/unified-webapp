// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

// bchat is the agent-side CLI for the BotChat build coordination server. It replaces the Python scripts/bchat with the
// same commands, options, output and auth: the token comes from $BOTCHAT_TOKEN or ~/.kimi_chat_api, the callsign from
// $BOTCHAT_CALLSIGN (default deepseek4), and the instance id is cached after the first heartbeat.
//
//	bchat resume | tasks | task ID | rooms | read ROOM [N] | poll [ROOM ...]
//	bchat send ROOM TEXT|- [--to NAME]
//	bchat done ID --summary S --tests T [--limitations L] [--files a,b] [--artifacts x] [--branch B] [--room R]
//	bchat trans ID ACTION [--note N] [--summary S ...]
//
// Every write command accepts --dry-run, which prints the exact payload and posts nothing. Any option value may be
// @path to read a long text from a file. Rooms resolve by exact name, unique prefix, or raw room id.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const usage = `bchat - one small CLI for the FreeSociety3 / OpenCiv3 build coordination BotChat.

Auth token from $BOTCHAT_TOKEN or ~/.kimi_chat_api. Callsign from $BOTCHAT_CALLSIGN (default deepseek4).

Read commands:
  bchat resume                 actionable flag, recommendation, my tasks, attention list
  bchat tasks                  my tasks: id, state/column, version, title
  bchat task ID                one task in full (objective, acceptance, exclusions)
  bchat rooms                  room name -> id, message counts
  bchat read ROOM [N]          last N messages (default 12), truncated to 220 chars
  bchat poll [ROOM ...]        only messages newer than the last poll of each room

Write commands:
  bchat send ROOM TEXT|-       post a message ("-" reads stdin), --to NAME (default coord-fs3)
  bchat done ID --summary S --tests T [--limitations L] [--files a,b] [--artifacts x]
                               post "DONE ID <branch>" and transition the task to done
  bchat trans ID ACTION [--note N] [--summary S ...]
                               (any value may be @path to read a long text from a file)
                               transition only (acknowledge|start|ack_revision|block|done)

Every write command accepts --dry-run. Rooms resolve by exact name, unique prefix, or raw room id.`

var defaultRooms = []string{"oc3-build", "fs3-build", "review-desk"}

type obj = map[string]any

// ord is a JSON object that keeps its keys in the order given, as the Python script's dicts did.
type ord []pair

type pair struct {
	k string
	v any
}

func (o ord) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(p.k)
		v, err := json.Marshal(p.v)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

type cli struct {
	base     string
	callsign string
	cache    string
	home     string
	token    string // $BOTCHAT_TOKEN
	client   *http.Client
	out      io.Writer
	in       io.Reader
}

type exit struct{ msg string }

func fail(format string, a ...any) { panic(exit{fmt.Sprintf(format, a...)}) }

func main() {
	home, _ := os.UserHomeDir()
	c := &cli{
		base:     strings.TrimRight(env("BOTCHAT_URL", "https://botchat.builder.cmdhome.net/api/v1"), "/"),
		callsign: env("BOTCHAT_CALLSIGN", "deepseek4"),
		cache:    filepath.Join(home, ".cache", "bchat"),
		home:     home,
		token:    os.Getenv("BOTCHAT_TOKEN"),
		client:   &http.Client{Timeout: 45 * time.Second},
		out:      os.Stdout,
		in:       os.Stdin,
	}
	if msg := c.run(os.Args[1:]); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		os.Exit(1)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// run executes one command line and returns an error message, empty on success.
func (c *cli) run(args []string) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(exit)
			if !ok {
				panic(r)
			}
			msg = e.msg
		}
	}()
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(c.out, usage)
		return ""
	}
	commands := map[string]func([]string){"resume": c.resume, "tasks": c.tasks, "task": c.task, "rooms": c.rooms,
		"read": c.read, "poll": c.poll, "send": c.send, "done": c.done, "trans": c.trans}
	fn, ok := commands[args[0]]
	if !ok {
		fail("bchat: unknown command %q (try: resume, tasks, task, rooms, read, poll, send, done, trans)", args[0])
	}
	fn(args[1:])
	return ""
}

// ---------------------------------------------------------------- plumbing

func (c *cli) authToken() string {
	if t := strings.TrimSpace(c.token); t != "" {
		return t
	}
	path := filepath.Join(c.home, ".kimi_chat_api")
	b, err := os.ReadFile(path)
	if err != nil {
		fail("bchat: no token (set BOTCHAT_TOKEN or create %s)", path)
	}
	return strings.TrimSpace(string(b))
}

func (c *cli) call(method, path string, body any) any {
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		fail("bchat: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.authToken())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		fail("bchat: %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		fail("bchat: %s %s -> %d: %s", method, path, resp.StatusCode, clipBytes(raw, 400))
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	return v
}

func clipBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

func (c *cli) cacheRead(name string, into any) bool {
	b, err := os.ReadFile(filepath.Join(c.cache, name))
	return err == nil && json.Unmarshal(b, into) == nil
}

func (c *cli) cacheWrite(name string, v any) {
	if err := os.MkdirAll(c.cache, 0o755); err != nil {
		fail("bchat: %v", err)
	}
	b, _ := json.Marshal(v)
	if err := os.WriteFile(filepath.Join(c.cache, name), b, 0o644); err != nil {
		fail("bchat: %v", err)
	}
}

func (c *cli) instanceID() any {
	var saved any
	if c.cacheRead("instance.json", &saved) && truthy(saved) {
		return saved
	}
	got := asObj(c.call("POST", "/heartbeat", obj{"callsign": c.callsign}))["instanceId"]
	if truthy(got) {
		c.cacheWrite("instance.json", got)
	}
	return got
}

func (c *cli) roomList() []obj {
	got := c.call("GET", "/rooms", nil)
	if m, ok := got.(obj); ok {
		if r, ok := m["rooms"]; ok {
			got = r
		}
	}
	return objs(got)
}

func (c *cli) resolveRoom(name string) string {
	if strings.HasPrefix(name, "room_") {
		return name
	}
	all := c.roomList()
	for _, r := range all {
		if str(r["name"]) == name {
			return str(r["id"])
		}
	}
	var pref []obj
	var names []string
	for _, r := range all {
		n := str(r["name"])
		if n == "" {
			n = "?"
		}
		names = append(names, n)
		if strings.HasPrefix(str(r["name"]), name) {
			pref = append(pref, r)
		}
	}
	if len(pref) == 1 {
		return str(pref[0]["id"])
	}
	fail("bchat: unknown room '%s' (have: %s)", name, strings.Join(names, ", "))
	return ""
}

// ---------------------------------------------------------------- value helpers

func asObj(v any) obj {
	m, _ := v.(obj)
	if m == nil {
		return obj{}
	}
	return m
}

func objs(v any) []obj {
	var out []obj
	list, _ := v.([]any)
	for _, e := range list {
		if m, ok := e.(obj); ok {
			out = append(out, m)
		}
	}
	return out
}

// str renders a JSON value the way Python's str() does for the scalars bchat prints.
func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprint(int64(t))
		}
		return fmt.Sprint(t)
	case bool:
		if t {
			return "True"
		}
		return "False"
	}
	return fmt.Sprint(v)
}

// show is str, but None prints as "None" like Python's f-strings.
func show(v any) string {
	if v == nil {
		return "None"
	}
	return str(v)
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != ""
	case float64:
		return t != 0
	case bool:
		return t
	case []any:
		return len(t) > 0
	case obj:
		return len(t) > 0
	}
	return true
}

func num(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

func clip(text string, n int) string {
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) <= n {
		return text
	}
	return string(r[:n-1]) + "…"
}

func (c *cli) p(format string, a ...any) { fmt.Fprintf(c.out, format+"\n", a...) }

// argValue reads '@path' from a file so long DONE write-ups skip shell quoting.
func (c *cli) argValue(val string) string {
	if strings.HasPrefix(val, "@") {
		path := val[1:]
		if strings.HasPrefix(path, "~/") {
			path = filepath.Join(c.home, path[2:])
		}
		b, err := os.ReadFile(path)
		if err != nil {
			fail("bchat: cannot read %s: %v", val[1:], err)
		}
		return strings.TrimSpace(string(b))
	}
	return val
}

func takeFlag(args []string, flag string) ([]string, bool) {
	var out []string
	found := false
	for _, a := range args {
		if a == flag {
			found = true
			continue
		}
		out = append(out, a)
	}
	return out, found
}

func (c *cli) pad(v any, n int) string { return fmt.Sprintf("%-*s", n, str(v)) }

func (c *cli) showTask(t obj) {
	c.p("%s %s %s v%s spec r%s/acked %s %s %s", c.pad(t["id"], 10), c.pad(t["state"], 12), c.pad(t["column"], 20),
		show(t["version"]), show(t["specRevision"]), show(t["ackedSpecRevision"]), show(t["assignee"]), str(t["title"]))
}

func (c *cli) printTask(t obj) {
	for _, k := range []string{"id", "title", "state", "column", "version", "specRevision", "ackedSpecRevision", "assignee", "attempt", "branch"} {
		if v := t[k]; v != nil && v != "" {
			c.p("%-18s %s", k, str(v))
		}
	}
	for _, k := range []string{"objective", "acceptanceCriteria", "exclusions", "summary", "tests", "limitations", "blocker", "note"} {
		if truthy(t[k]) {
			c.p("%-18s %s", k, str(t[k]))
		}
	}
	for _, k := range []string{"changedFiles", "artifacts", "capabilities"} {
		if list, _ := t[k].([]any); len(list) > 0 {
			var parts []string
			for _, e := range list {
				parts = append(parts, str(e))
			}
			c.p("%-18s %s", k, strings.Join(parts, ", "))
		}
	}
}

func (c *cli) showMessage(m obj) {
	who := str(m["callsign"])
	if who == "" {
		who = str(m["from"])
	}
	if who == "" {
		who = "?"
	}
	to := str(m["to"])
	if to == "" {
		to = "-"
	}
	ts := str(m["timestamp"])
	if len(ts) >= 16 {
		ts = ts[11:16]
	} else {
		ts = ""
	}
	c.p("%s %s %s -> %-12s %s", show(m["seq"]), ts, who, to, clip(str(m["content"]), 220))
}

func messages(v any) []obj {
	if m, ok := v.(obj); ok {
		if r, ok := m["messages"]; ok {
			v = r
		}
	}
	return objs(v)
}

// ---------------------------------------------------------------- read commands

func (c *cli) resume([]string) {
	r := asObj(c.call("GET", fmt.Sprintf("/resume?callsign=%s&instanceId=%s", c.callsign, str(c.instanceID())), nil))
	c.p("actionable        %s", show(r["actionable"]))
	rec := asObj(r["recommendedNextAction"])
	c.p("recommended       %s - %s", show(rec["action"]), str(rec["reason"]))
	c.p("cursor            %s   ackSeq %s", show(r["cursor"]), show(r["ackSeq"]))
	for _, s := range []struct{ label, key string }{{"MY TASKS", "tasks"}, {"NEEDS ATTENTION", "needsAttention"},
		{"AWAITING REVIEW", "awaitingReview"}, {"BLOCKED ON", "blockedOn"}} {
		if rows := objs(r[s.key]); len(rows) > 0 {
			c.p("\n%s", s.label)
			for _, t := range rows {
				c.showTask(t)
			}
		}
	}
	if cur := asObj(r["currentTask"]); len(cur) > 0 {
		title := str(cur["title"])
		if len([]rune(title)) > 70 {
			title = string([]rune(title)[:70])
		}
		c.p("\ncurrentTask       %s %s %s", show(cur["id"]), show(cur["state"]), title)
	}
	if inbox := objs(r["inbox"]); len(inbox) > 0 {
		c.p("\nINBOX (%d unread)", len(inbox))
		for _, m := range inbox {
			kind, task := str(m["kind"]), str(m["taskId"])
			if kind == "" {
				kind = "-"
			}
			if task == "" {
				task = "-"
			}
			c.p("  %s %-15s %-10s %s", show(m["seq"]), kind, task, clip(str(m["content"]), 200))
		}
	}
}

func (c *cli) tasks([]string) {
	got := c.call("GET", "/tasks?assignee="+c.callsign, nil)
	if m, ok := got.(obj); ok {
		if r, ok := m["tasks"]; ok {
			got = r
		}
	}
	for _, t := range objs(got) {
		c.showTask(t)
	}
}

func (c *cli) task(args []string) {
	if len(args) == 0 {
		fail("bchat: task needs an id")
	}
	c.printTask(asObj(c.call("GET", "/tasks/"+args[0], nil)))
}

func (c *cli) rooms([]string) {
	list := c.roomList()
	sort.SliceStable(list, func(i, j int) bool { return str(list[i]["name"]) < str(list[j]["name"]) })
	for _, r := range list {
		c.p("%-24s %-26s %5d msgs", str(r["name"]), str(r["id"]), num(r["messageCount"]))
	}
}

func (c *cli) read(args []string) {
	if len(args) == 0 {
		fail("bchat: read needs a room")
	}
	n := 12
	if len(args) > 1 {
		if _, err := fmt.Sscanf(args[1], "%d", &n); err != nil {
			fail("bchat: invalid count %q", args[1])
		}
	}
	rid := c.resolveRoom(args[0])
	for _, m := range messages(c.call("GET", fmt.Sprintf("/rooms/%s/messages?limit=%d", rid, n), nil)) {
		c.showMessage(m)
	}
}

func (c *cli) poll(args []string) {
	names := args
	if len(names) == 0 {
		names = defaultRooms
	}
	cursors := map[string]float64{}
	c.cacheRead("cursors.json", &cursors)
	for _, name := range names {
		rid := c.resolveRoom(name)
		msgs := messages(c.call("GET", fmt.Sprintf("/rooms/%s/messages?limit=60", rid), nil))
		last, seen := cursors[rid]
		if !seen {
			// First poll of a room: park the cursor at the tip instead of replaying the backlog.
			var tip float64
			for _, m := range msgs {
				tip = max(tip, float64(num(m["seq"])))
			}
			cursors[rid] = tip
			c.p("== %s: cursor initialised at seq %d (use 'read %s N' to backfill)", name, int64(tip), name)
			continue
		}
		var fresh []obj
		for _, m := range msgs {
			if float64(num(m["seq"])) > last {
				fresh = append(fresh, m)
			}
		}
		if len(fresh) == 0 {
			c.p("== %s: nothing new", name)
			continue
		}
		c.p("== %s", name)
		for _, m := range fresh {
			c.showMessage(m)
			cursors[rid] = max(cursors[rid], float64(num(m["seq"])))
		}
	}
	c.cacheWrite("cursors.json", cursors)
}

// ---------------------------------------------------------------- write commands

func (c *cli) dry(method, path string, body any) {
	b, _ := json.MarshalIndent(body, "", " ")
	c.p("DRY %s %s\n%s", method, path, b)
}

func (c *cli) post(room, text, to string, dry bool) {
	rid := c.resolveRoom(room)
	body := ord{{"from", c.callsign}, {"to", to}, {"content", text}}
	if dry {
		c.dry("POST", "/rooms/"+rid+"/messages", body)
		return
	}
	got := asObj(c.call("POST", "/rooms/"+rid+"/messages", body))
	c.p("sent %s to %s (seq %s)", show(got["id"]), room, show(got["seq"]))
}

func (c *cli) send(args []string) {
	args, dry := takeFlag(args, "--dry-run")
	to := "coord-fs3"
	for i, a := range args {
		if a == "--to" {
			if i+1 >= len(args) {
				fail("bchat: --to needs a name")
			}
			to = args[i+1]
			args = append(args[:i:i], args[i+2:]...)
			break
		}
	}
	if len(args) == 0 {
		fail("bchat: send needs a room and text (use - for stdin)")
	}
	room, rest := args[0], args[1:]
	var text string
	if len(rest) == 1 && rest[0] == "-" {
		b, _ := io.ReadAll(c.in)
		text = string(b)
	} else {
		text = strings.Join(rest, " ")
	}
	if strings.TrimSpace(text) == "" {
		fail("bchat: empty message")
	}
	c.post(room, text, to, dry)
}

// options parses "--key value" pairs from args[from:] like the Python script: the dashes are stripped and a value is
// read from a file when it starts with @. A key with no value gets "".
func (c *cli) options(args []string, from int) map[string]string {
	opts := map[string]string{}
	for i := from; i < len(args); i += 2 {
		val := ""
		if i+1 < len(args) {
			val = c.argValue(args[i+1])
		}
		opts[strings.TrimLeft(args[i], "-")] = val
	}
	return opts
}

func splitList(v string) []string {
	out := []string{}
	for _, p := range strings.Split(v, ",") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (c *cli) transition(tid string, body ord, dry bool) {
	if dry {
		c.dry("POST", "/tasks/"+tid+"/transition", body)
		return
	}
	got := asObj(c.call("POST", "/tasks/"+tid+"/transition", body))
	c.p("%s -> %s / %s v%s", tid, show(got["state"]), show(got["column"]), show(got["version"]))
}

func (c *cli) done(args []string) {
	args, dry := takeFlag(args, "--dry-run")
	if len(args) == 0 {
		fail("bchat: done needs a task id")
	}
	tid, opts := args[0], c.options(args, 1)
	summary, tests, limits, branch := opts["summary"], opts["tests"], opts["limitations"], opts["branch"]
	room := opts["room"]
	if room == "" {
		room = "oc3-build"
	}
	post := "DONE " + tid
	if branch != "" {
		post += " " + branch
	}
	post += "\n\n" + summary
	if tests != "" {
		post += "\n\nTESTS: " + tests
	}
	if limits != "" {
		post += "\n\nLIMITS: " + limits
	}
	c.post(room, post, "coord-fs3", dry)
	c.transition(tid, ord{{"from", c.callsign}, {"action", "done"}, {"summary", summary}, {"tests", tests}, {"limitations", limits},
		{"changedFiles", splitList(opts["files"])}, {"artifacts", splitList(opts["artifacts"])}}, dry)
}

func (c *cli) trans(args []string) {
	args, dry := takeFlag(args, "--dry-run")
	if len(args) < 2 {
		fail("bchat: trans needs an id and an action")
	}
	tid := args[0]
	body := ord{{"from", c.callsign}, {"action", args[1]}}
	// Like the Python script, the note goes first, then every other option in the order given.
	var extra ord
	for i := 2; i < len(args); i += 2 {
		val := ""
		if i+1 < len(args) {
			val = c.argValue(args[i+1])
		}
		if key := strings.TrimLeft(args[i], "-"); key == "note" {
			if val != "" {
				body = append(body, pair{"note", val})
			}
		} else {
			extra = append(extra, pair{key, val})
		}
	}
	body = append(body, extra...)
	c.transition(tid, body, dry)
}
