package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/botchat"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// agreedBuild gives a node a project with one build whose tasks are agreed, and returns its page's address.
func (n *clusterNode) agreedBuild() (string, int64) {
	n.t.Helper()
	ctx := n.t.Context()
	moveMust(n.t, n.st.CreateProject(ctx, "t", store.Project{Slug: "p1", RepoPath: smallRepo(n.t), ModelScope: "any"}))
	ef, err := n.st.CreateEffort(ctx, "t", "p1", "first", false)
	moveMust(n.t, err)
	q, err := n.st.SaveQueue(ctx, "t", ef.ID, []model.TaskDef{{Key: "T1", Title: "one", Prompt: "do it", Acceptance: []string{"done"}}})
	moveMust(n.t, err)
	_, err = n.st.ApproveQueue(ctx, "t", ef.ID, q.Hash)
	moveMust(n.t, err)
	return fmt.Sprintf("/api/projects/p1/efforts/%d", ef.ID), ef.ID
}

func (n *clusterNode) build(page string) engine.BuildView {
	n.t.Helper()
	return decode[engine.BuildView](n.t, n.ok("GET", page+"/build", nil, http.StatusOK))
}

// untilBuiltOn waits until a build's page names the node that does it, "" for its own.
func (n *clusterNode) untilBuiltOn(page, node string, nodes ...*clusterNode) engine.BuildView {
	n.t.Helper()
	var view engine.BuildView
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		for _, other := range nodes {
			other.api.recoverMoves(n.t.Context())
		}
		if view = n.build(page); view.Node == node && !strings.Contains(view.Waiting, "on its way") {
			return view
		}
	}
	n.t.Fatalf("the build is not on %q: %+v", node, view)
	return view
}

func TestABuildIsSentToAnotherNodeAndBroughtBack(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	box.set("copies_folder", filepath.Join(t.TempDir(), "copies"))
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	page, id := mac.agreedBuild()
	if v := mac.build(page); !slices.Equal(v.Nodes, []string{"box"}) || v.Node != "" {
		t.Fatalf("before: %+v", v)
	}
	mac.ok("PUT", page+"/node", map[string]string{"node": "nowhere"}, http.StatusBadRequest)
	mac.ok("PUT", page+"/node", map[string]string{"node": "box"}, http.StatusOK)
	view := mac.untilBuiltOn(page, "box", mac, box)
	if view.Effort != id || view.Title != "first" || len(view.Files) != 1 || len(view.Nodes) != 0 || view.Silent {
		t.Errorf("the build on box, seen from mac: %+v", view)
	}
	if state := box.eng.Runs().State("p1"); state != model.RunRunning {
		t.Errorf("the build is %s on box, want it started", state)
	}
	cards := decode[engine.WorkBoard](t, mac.ok("GET", "/api/work", nil, http.StatusOK)).Cards
	if len(cards) != 1 || cards[0].Node != "box" {
		t.Errorf("the project's card: %+v", cards)
	}
	mac.ok("PUT", page+"/node", map[string]string{"node": "box"}, http.StatusConflict)
	box.cutOff.Store(true)
	if v := mac.build(page); !v.Silent || v.Node != "box" {
		t.Errorf("while box does not answer: %+v", v)
	}
	box.cutOff.Store(false)
	step(box, mac)
	mac.ok("PUT", page+"/node", map[string]string{"node": ""}, http.StatusOK)
	mac.untilBuiltOn(page, "", box, mac)
	if cards := decode[engine.WorkBoard](t, box.ok("GET", "/api/work", nil, http.StatusOK)).Cards; len(cards) != 0 {
		t.Errorf("the build went home, and box still shows %+v", cards)
	}
	if n, err := box.st.LentTo(t.Context(), "mac"); err != nil || n != 0 {
		t.Errorf("box says that mac has %d of its builds (%v); it is mac's own", n, err)
	}
}

func TestABuildOnANodeNobodyKnowsAnyMoreIsStillShown(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	box.set("copies_folder", filepath.Join(t.TempDir(), "copies"))
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	page, _ := mac.agreedBuild()
	mac.ok("PUT", page+"/node", map[string]string{"node": "box"}, http.StatusOK)
	mac.untilBuiltOn(page, "box", mac, box)
	if _, err := mac.st.DB().ExecContext(t.Context(), "DELETE FROM peers"); err != nil {
		t.Fatal(err)
	}
	if v := mac.build(page); !v.Silent || v.Node != "box" {
		t.Errorf("the build: %+v", v)
	}
	mac.ok("GET", "/api/work", nil, http.StatusOK)
}

func TestTheBoardIsAListEvenWhenNothingNeedsTheOwner(t *testing.T) {
	alone := newClusterNode(t, "mac", "9")
	for _, page := range []string{"/api/work", "/api/nodes", "/api/homes"} {
		if body := string(alone.ok("GET", page, nil, http.StatusOK)); strings.Contains(body, ":null") {
			t.Errorf("%s: %s", page, body)
		}
	}
}

// The node that builds may split a task in ways this one never hears of. Its tasks and its log are what the build
// screen shows, and "Try again" reaches the task there.
func TestTheTasksAndTheLogOfALentBuildAreThoseOfItsNode(t *testing.T) {
	mac, box := newClusterNode(t, "mac", "9"), newClusterNode(t, "box", "1")
	box.set("copies_folder", filepath.Join(t.TempDir(), "copies"))
	pairNodes(t, mac, box)
	step(mac, box, mac, box)
	page, _ := mac.agreedBuild()
	mac.ok("PUT", page+"/node", map[string]string{"node": "box"}, http.StatusOK)
	mac.untilBuiltOn(page, "box", mac, box)
	split := "UPDATE tasks SET task_key = 'T1-R1', title = 'one, second part', needs_repair_reason = 'it failed'"
	if _, err := box.st.DB().ExecContext(t.Context(), split); err != nil {
		t.Fatal(err)
	}
	there, err := box.st.ActiveEffort(t.Context(), "p1")
	moveMust(t, err)
	st, err := box.st.CreateStage(t.Context(), store.StageSpec{Effort: there.ID, Role: "planner", Backend: "box-only", Model: "m"})
	moveMust(t, err)
	moveMust(t, box.st.StartStage(t.Context(), st.ID, "x"))
	moveMust(t, box.st.FinishStage(t.Context(), st.ID, "pass", "", nil))

	if got := decode[TaskDetail](t, mac.ok("GET", page+"/tasks/T1-R1", nil, http.StatusOK)); got.Key != "T1-R1" || got.Title != "one, second part" {
		t.Errorf("the task: %+v", got.Task)
	}
	mac.ok("GET", page+"/tasks/T9", nil, http.StatusNotFound)
	if lines := decode[[]botchat.LogLine](t, mac.ok("GET", page+"/log", nil, http.StatusOK)); len(lines) == 0 || !strings.Contains(lines[0].Text, "box-only") {
		t.Errorf("the log is not that of box: %+v", lines)
	}
	mac.ok("POST", page+"/tasks/T1-R1/retry", map[string]bool{"clean": false}, http.StatusOK)
	tasks, err := box.st.ListTasks(t.Context(), there.ID)
	moveMust(t, err)
	if len(tasks) != 1 || tasks[0].NeedsRepairReason != "" {
		t.Errorf("the task on box after another try: %+v", tasks)
	}
	box.cutOff.Store(true)
	mac.ok("GET", page+"/tasks/T1-R1", nil, http.StatusConflict)
}
