package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const (
	frdBody = `{"id":"FRD-T","title":"t","objective":"o","requirements":[{"id":"R1","description":"d"}],"acceptance_criteria":[{"id":"AC1","requirements":["R1"],"criterion":"c"}]}`
	// The replies planning and the worker expect.
	planReply = `{"approach":"Two files.","tasks":[{"id":"T001","title":"first","prompt":"create a.txt","files_touched":["a.txt"]},` +
		`{"id":"T002","title":"second","prompt":"create b.txt","files_touched":["b.txt"],"depends_on":["T001"]}],` +
		`"tests":[{"requirement":"R1","task":"T001","shows":"a.txt exists","cannot_test":"it is plain text"}]}`
	questionReply = `{"questions":[{"kind":"unclear","problem":"p","lines":[{"requirement":"R1","text":"d"}],"changes":[{"requirement":"R1","text":"a.txt is there"}]}]}`
	approveReply  = `{"summary":"fine","issues":[],"questions":[]}`
	workerReply   = `{"summary":"did it","files_changed":["a.go"],"learnings":[]}`
)

// sse is one open /api/events connection; frames arrive decoded on events.
type sse struct {
	events chan map[string]any
	cancel context.CancelFunc
}

// dialSSE connects to url. It returns the response status and, on 200, the
// connection with the snapshot already received.
func dialSSE(t *testing.T, url string) (int, *sse) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		return resp.StatusCode, nil
	}
	c := &sse{events: make(chan map[string]any, 64), cancel: cancel}
	t.Cleanup(cancel)
	go func() {
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if data, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var m map[string]any
				if json.Unmarshal([]byte(data), &m) == nil {
					c.events <- m
				}
			}
		}
	}()
	if first := c.next(t, func(m map[string]any) bool { return true }); first["type"] != "snapshot" {
		t.Fatalf("first frame = %v, want a snapshot", first)
	}
	return resp.StatusCode, c
}

// next returns the first frame satisfying pred, within 15 s.
func (c *sse) next(t *testing.T, pred func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case m := <-c.events:
			if pred(m) {
				return m
			}
		case <-deadline:
			t.Fatal("timed out waiting for an event")
		}
	}
}

// flow is a started environment with a pool, a project and an effort holding
// an FRD, driven only through HTTP.
type flow struct {
	*env
	srv    *httptest.Server
	base   string // /api/projects/p1/efforts/<id>
	effort int64
}

func newFlow(t *testing.T, opt envOpt) *flow {
	t.Helper()
	opt.fastPoll = true
	e := newEnv(t, opt)
	f := &flow{env: e, srv: httptest.NewServer(e.mux)}
	t.Cleanup(f.srv.Close)
	b := backendReq("gpu")
	b["models"] = []map[string]any{{"model": "m1"}, {"model": "m2"}, {"model": "m3"}}
	e.ok("POST", "/api/backends", b, http.StatusCreated)
	for role, m := range map[string]string{"planner": "m1", "plan_reviewer": "m3", "worker": "m1", "reviewer": "m2"} {
		e.ok("PUT", "/api/candidates/"+role, map[string]any{"candidates": []map[string]string{{"backend": "gpu", "model": m}}}, http.StatusOK)
	}
	e.ok("POST", "/api/projects", map[string]any{"slug": "p1", "repo_path": repo(t)}, http.StatusCreated)
	ef := decode[EffortView](t, e.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "first"}, http.StatusCreated))
	f.effort, f.base = ef.ID, "/api/projects/p1/efforts/"+itoa(ef.ID)
	return f
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func (f *flow) effortStatus() string {
	return decode[EffortView](f.t, f.ok("GET", f.base, nil, http.StatusOK)).Status
}

func (f *flow) waitStatus(want string) {
	f.t.Helper()
	waitFor(f.t, "effort status "+want, func() bool { return f.effortStatus() == want })
}

// noWorkers gives the work to a backend that is switched off, so that a build that starts writes nothing.
func (f *flow) noWorkers() {
	f.t.Helper()
	f.ok("POST", "/api/backends", backendReq("off"), http.StatusCreated)
	model := backendReq("off")["models"].([]map[string]any)[0]["model"].(string)
	f.ok("PUT", "/api/candidates/worker", map[string]any{"candidates": []map[string]string{{"backend": "off", "model": model}}}, http.StatusOK)
	f.ok("POST", "/api/backends/off/retire", nil, http.StatusOK)
}

// stopBuild waits until AgentFlow has started the planned build, and stops it.
func (f *flow) stopBuild() {
	f.t.Helper()
	waitFor(f.t, "the build to start", func() bool { return f.eng.Runs().State("p1") == model.RunRunning })
	f.ok("POST", "/api/projects/p1/run/stop", nil, http.StatusOK)
}

// planned agrees to the requirements and leaves the effort with its approved queue and the build stopped.
func (f *flow) planned() {
	f.t.Helper()
	f.noWorkers()
	f.fake.Script("planner", runner.Step{Reply: planReply})
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply})
	f.ok("PUT", f.base+"/frd", frdBody, http.StatusOK)
	f.ok("POST", f.base+"/frd/approve", nil, http.StatusOK)
	f.stopBuild()
}

// ownQueue gives the effort a queue that a person made and approved, which starts only when they say so.
func (f *flow) ownQueue() {
	f.t.Helper()
	draft := model.EffortQueueDraft
	if _, err := f.st.UpdateEffort(f.t.Context(), "alice", f.effort, store.EffortPatch{Status: &draft}); err != nil {
		f.t.Fatal(err)
	}
	q, err := f.st.SaveQueue(f.t.Context(), "alice", f.effort, []model.TaskDef{
		{Key: "T001", Title: "first", Prompt: "create a.txt", Acceptance: []string{"a.txt exists"}, FilesTouched: []string{"a.txt"}},
		{Key: "T002", Title: "second", Prompt: "create b.txt", Acceptance: []string{"b.txt exists"}, FilesTouched: []string{"b.txt"}, DependsOn: []string{"T001"}},
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.ok("POST", f.base+"/queue/approve", map[string]any{"hash": q.Hash}, http.StatusOK)
}

// The whole planning path over HTTP: FRD revisions, a question about the requirements, the plan, its
// review, the stage stream and the queue it becomes (AC-DBS3 HTTP, AC-QA1).
func TestD3_FRDPlanQueueFlow(t *testing.T) {
	f := newFlow(t, envOpt{})
	f.ok("GET", f.base+"/frd", nil, http.StatusNotFound)
	f.field("PUT", f.base+"/frd", `{"id":"X","title":"t","requirements":[{"id":"R1","description":"d"}]}`, "objective")
	f.field("PUT", f.base+"/frd", `{"id":"X","title":"t","objective":"o","requirements":[],"surprise":1}`, "surprise")
	f.field("PUT", f.base+"/frd", `{"id":"X","title":5}`, "title")
	second := decode[EffortView](t, f.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "second"}, http.StatusCreated))
	if second.Status != model.EffortReady {
		t.Fatalf("a second effort is %q, want it to wait for its turn", second.Status)
	}
	f.ok("POST", "/api/projects/p1/efforts/"+itoa(second.ID)+"/abandon", nil, http.StatusOK)
	f.ok("GET", "/api/projects/other/efforts/"+itoa(f.effort), nil, http.StatusNotFound)
	f.ok("GET", "/api/projects/p1/efforts/abc", nil, http.StatusBadRequest)
	f.ok("POST", f.base+"/plan/generate", nil, http.StatusConflict) // no FRD yet

	f.ok("PUT", f.base+"/frd", frdBody, http.StatusOK)
	d := decode[DocView](t, f.ok("PUT", f.base+"/frd", strings.Replace(frdBody, `"title":"t"`, `"title":"t2"`, 1), http.StatusOK))
	if d.Revision != 2 {
		t.Fatalf("second save = revision %d", d.Revision)
	}
	f.fake.Script("planner", runner.Step{Reply: questionReply, Events: []runner.Event{{Type: "text", Text: "hello-stream-line"}}}, runner.Step{Reply: planReply})
	// It reads the requirements after the planner's question, and reviews the plan later.
	f.fake.Script("plan_reviewer", runner.Step{Reply: approveReply}, runner.Step{Reply: approveReply})
	f.noWorkers()
	f.ok("POST", f.base+"/frd/approve", nil, http.StatusOK) // agreeing starts planning
	revs := decode[[]DocView](t, f.ok("GET", f.base+"/frd/revisions", nil, http.StatusOK))
	if len(revs) != 2 || revs[0].Approved || !revs[1].Approved || revs[0].JSON != nil {
		t.Fatalf("frd revisions = %+v", revs)
	}
	f.ok("GET", f.base+"/frd/revisions/9", nil, http.StatusNotFound)

	// The planner's question waits for the owner; the accepted wording is in the next revision.
	var qs []model.FRDQuestion
	waitFor(t, "a question", func() bool {
		qs = decode[[]model.FRDQuestion](t, f.ok("GET", f.base+"/questions", nil, http.StatusOK))
		return len(qs) == 1
	})
	answer := f.base + "/questions/" + itoa(qs[0].ID) + "/answer"
	f.ok("POST", answer, map[string]any{}, http.StatusBadRequest)
	f.ok("POST", f.base+"/questions/x/answer", map[string]any{"accept": true}, http.StatusBadRequest)
	f.ok("POST", f.base+"/questions/999/answer", map[string]any{"accept": true}, http.StatusNotFound)
	f.ok("POST", answer, map[string]any{"accept": true}, http.StatusOK)
	f.ok("POST", answer, map[string]any{"accept": true}, http.StatusConflict)
	f.stopBuild()
	if frd := string(f.ok("GET", f.base+"/frd", nil, http.StatusOK)); !strings.Contains(frd, "a.txt is there") {
		t.Fatalf("requirements after the answer = %s", frd)
	}

	pv := decode[struct {
		Revision int              `json:"revision"`
		Rounds   int              `json:"rounds"`
		Reviews  []map[string]any `json:"reviews"`
	}](t, f.ok("GET", f.base+"/plan", nil, http.StatusOK))
	if pv.Revision != 1 || pv.Rounds != 1 || len(pv.Reviews) != 1 {
		t.Fatalf("plan view = %+v", pv)
	}

	// The planner stage ran on a lane: its output streams back through the API.
	var planner int64
	for _, st := range mustStages(t, f) {
		if st.Role == "planner" && planner == 0 {
			planner = st.ID
		}
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(f.srv.URL + "/api/stages/" + itoa(planner) + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "hello-stream-line") {
		t.Fatalf("stage stream = %d %q", resp.StatusCode, body)
	}
	f.ok("GET", "/api/stages/99999/stream", nil, http.StatusNotFound)

	if ev := decode[EffortView](t, f.ok("GET", f.base, nil, http.StatusOK)); ev.Plan.Approved != pv.Revision {
		t.Fatalf("effort = %+v, want its plan approved", ev)
	}
	f.ok("GET", f.base+"/plan/revisions/1", nil, http.StatusOK)
	f.ok("GET", f.base+"/plan/revisions/0", nil, http.StatusBadRequest)

	// The plan is the approved queue; AC-QA1.
	q := decode[struct {
		Hash   string
		Status string
		Tasks  []model.Task
	}](t, f.ok("GET", f.base+"/queue", nil, http.StatusOK))
	if q.Status != "approved" || len(q.Tasks) != 2 || q.Tasks[0].Prompt == "" || q.Tasks[1].DependsOn[0] != "T001" {
		t.Fatalf("queue = %+v", q)
	}
	f.ok("POST", "/api/projects/p1/run/fly", nil, http.StatusNotFound)
	f.ok("POST", "/api/projects/ghost/run/start", nil, http.StatusNotFound)
	f.field("POST", f.base+"/queue/approve", map[string]any{}, "hash")
	f.ok("POST", f.base+"/queue/approve", map[string]any{"hash": "stale"}, http.StatusConflict)

	// Editing a task returns the queue to draft with a new hash.
	tv := decode[[]TaskView](t, f.ok("GET", f.base+"/tasks", nil, http.StatusOK))
	if len(tv) != 2 || tv[0].Status != model.StatusReady || tv[1].Status != model.StatusBlocked || tv[0].Attempts != 0 {
		t.Fatalf("tasks = %+v", tv)
	}
	f.field("PUT", f.base+"/tasks/T001", map[string]any{"key": "T009", "title": "x"}, "key")
	f.ok("PUT", f.base+"/tasks/T404", map[string]any{"phase": "P1", "title": "x", "prompt": "p", "acceptance": []string{"a"}}, http.StatusNotFound)
	nq := decode[struct{ Hash string }](t, f.ok("PUT", f.base+"/tasks/T001", map[string]any{
		"phase": "P1", "title": "first, edited", "prompt": "create a.txt, carefully", "acceptance": []string{"R1: a.txt exists"}, "files_touched": []string{"a.txt"},
	}, http.StatusOK))
	if nq.Hash == "" || nq.Hash == q.Hash {
		t.Fatalf("hash after edit = %q (before %q)", nq.Hash, q.Hash)
	}
	f.ok("POST", "/api/projects/p1/run/start", nil, http.StatusConflict)
	f.ok("POST", "/api/projects/p1/run/run-one", nil, http.StatusConflict)
	f.ok("POST", f.base+"/queue/approve", map[string]any{"hash": q.Hash}, http.StatusConflict)
	f.ok("POST", f.base+"/queue/approve", map[string]any{"hash": nq.Hash}, http.StatusOK)
	if s := f.effortStatus(); s != model.EffortQueueAppr {
		t.Fatalf("effort status = %s, want queue_approved", s)
	}

	// Halted-task actions on a task that is not halted are conflicts.
	f.ok("POST", f.base+"/tasks/T001/retry", map[string]any{"clean": true}, http.StatusConflict)
	f.ok("POST", f.base+"/tasks/T001/override", map[string]any{"reason": "because"}, http.StatusConflict)
	f.ok("POST", f.base+"/tasks/T404/retry", nil, http.StatusNotFound)
	f.ok("GET", f.base+"/tasks/T404", nil, http.StatusNotFound)

	// YOLO needs confirmation to turn on; the invariants are listed.
	f.field("POST", f.base+"/yolo", map[string]any{"on": true}, "confirm")
	f.ok("POST", f.base+"/yolo", map[string]any{"on": true, "confirm": true}, http.StatusOK)
	f.ok("POST", f.base+"/yolo", map[string]any{"on": false}, http.StatusOK)
	if inv := decode[[]map[string]string](t, f.ok("GET", "/api/yolo/invariants", nil, http.StatusOK)); len(inv) == 0 || inv[0]["id"] == "" {
		t.Fatalf("invariants = %v", inv)
	}

	// Abandoning ends the effort; a project with an active effort cannot be unregistered.
	f.ok("POST", f.base+"/abandon", nil, http.StatusOK)
	if s := f.effortStatus(); s != model.EffortAbandoned {
		t.Fatalf("status = %s", s)
	}
	f.ok("POST", "/api/projects/p1/efforts", map[string]any{"title": "again"}, http.StatusCreated)
	f.ok("DELETE", "/api/projects/p1", nil, http.StatusConflict)
	if list := decode[[]EffortView](t, f.ok("GET", "/api/projects/p1/efforts", nil, http.StatusOK)); len(list) != 3 || list[1].Status != model.EffortAbandoned || list[2].Status != model.EffortAbandoned {
		t.Fatalf("efforts = %+v", list)
	}
}

func mustStages(t *testing.T, f *flow) []model.Stage {
	t.Helper()
	sts, err := f.st.ListEffortStages(t.Context(), f.effort)
	if err != nil {
		t.Fatal(err)
	}
	return sts
}

// AC-RC3 (HTTP): run-one returns, one attempt is dispatched, and when it has
// drained the event stream delivers project.run_state=paused.
func TestRC3_RunOneOverHTTPDeliversPaused(t *testing.T) {
	f := newFlow(t, envOpt{})
	f.ownQueue()
	f.fake.Script("worker", runner.Step{Reply: workerReply})

	code, c := dialSSE(t, f.srv.URL+"/api/events")
	if code != http.StatusOK {
		t.Fatalf("events = %d", code)
	}
	pv := decode[ProjectView](t, f.ok("POST", "/api/projects/p1/run/run-one", nil, http.StatusOK))
	if pv.RunState == model.RunStopped {
		t.Fatalf("run-one left the project %s", pv.RunState)
	}
	f.ok("POST", "/api/projects/p1/run/run-one", nil, http.StatusConflict)
	c.next(t, func(m map[string]any) bool { return m["type"] == "project.run_state" && m["state"] == model.RunPausing })

	// The worker stage ends; this engine has no git service, so nothing
	// chains onwards and the test closes the attempt the way the chain would.
	var attempt int64
	waitFor(t, "the worker stage", func() bool {
		tasks, _ := f.st.ListTasks(t.Context(), f.effort)
		for _, tk := range tasks {
			atts, _ := f.st.ListAttempts(t.Context(), tk.ID)
			for _, a := range atts {
				sts, _ := f.st.ListAttemptStages(t.Context(), a.ID)
				if len(sts) > 0 && sts[0].State == model.StageDone {
					attempt = a.ID
				}
			}
		}
		return attempt != 0
	})
	if err := f.st.FinishAttempt(t.Context(), attempt, model.OutcomePassed, "", ""); err != nil {
		t.Fatal(err)
	}
	f.eng.Runs().Settle(t.Context())
	ev := c.next(t, func(m map[string]any) bool { return m["type"] == "project.run_state" && m["state"] == model.RunPaused })
	if ev["project"] != "p1" || ev["action"] != "run.paused" {
		t.Fatalf("paused event = %v", ev)
	}

	d := decode[TaskDetail](t, f.ok("GET", f.base+"/tasks/T001", nil, http.StatusOK))
	if d.Status != model.StatusPassed || len(d.AttemptList) != 1 || len(d.AttemptList[0].Stages) == 0 || d.AttemptList[0].Stages[0].Role != "worker" {
		t.Fatalf("task detail = %+v", d)
	}
	pv = decode[ProjectView](t, f.ok("GET", "/api/projects/p1", nil, http.StatusOK))
	if pv.RunState != model.RunPaused || pv.Progress["passed"] != 1 || pv.Progress["total"] != 2 || pv.Effort == nil {
		t.Fatalf("overview = %+v", pv)
	}
	f.ok("POST", "/api/projects/p1/run/stop", nil, http.StatusOK)
	if st := f.eng.Runs().State("p1"); st != model.RunStopped {
		t.Fatalf("state after stop = %s", st)
	}
}

// The event stream holds at most SSEMaxSubscribers connections; one more is
// 503 and a freed slot is usable again.
func TestSSECapReturns503AtCapPlusOne(t *testing.T) {
	e := newEnv(t, envOpt{maxSubs: 2})
	srv := httptest.NewServer(e.mux)
	defer srv.Close()
	_, a := dialSSE(t, srv.URL+"/api/events")
	_, b := dialSSE(t, srv.URL+"/api/events")
	if code, _ := dialSSE(t, srv.URL+"/api/events"); code != http.StatusServiceUnavailable {
		t.Fatalf("third subscriber = %d, want 503", code)
	}
	a.cancel()
	waitFor(t, "a freed subscriber slot", func() bool {
		code, c := dialSSE(t, srv.URL+"/api/events")
		if c != nil {
			c.cancel()
		}
		return code == http.StatusOK
	})
	b.cancel()
}

// POST /api/projects/_all_ drops every project and effort in one call: it needs
// confirmation, abandons active efforts, stops runs, keeps an archive of the
// database, and leaves backends and settings alone.
func TestDropAllProjects(t *testing.T) {
	f := newFlow(t, envOpt{})
	f.ok("POST", "/api/projects/_all_", map[string]any{}, http.StatusBadRequest)
	if list := decode[[]ProjectView](t, f.ok("GET", "/api/projects", nil, http.StatusOK)); len(list) == 0 {
		t.Fatal("a refused drop removed projects")
	}
	backends := len(decode[[]map[string]any](t, f.ok("GET", "/api/backends", nil, http.StatusOK)))
	res := decode[struct {
		Dropped []string `json:"dropped"`
		Archive string   `json:"archive"`
	}](t, f.ok("POST", "/api/projects/_all_", map[string]any{"confirm": true}, http.StatusOK))
	if len(res.Dropped) == 0 || res.Archive == "" {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(res.Archive); err != nil {
		t.Fatalf("archive missing: %v", err)
	}
	if list := decode[[]ProjectView](t, f.ok("GET", "/api/projects", nil, http.StatusOK)); len(list) != 0 {
		t.Fatalf("projects left: %+v", list)
	}
	if n := len(decode[[]map[string]any](t, f.ok("GET", "/api/backends", nil, http.StatusOK))); n != backends {
		t.Fatalf("backends = %d, want %d kept", n, backends)
	}
	f.ok("POST", "/api/projects/_all_", map[string]any{"confirm": true}, http.StatusOK) // nothing left is not an error
}
