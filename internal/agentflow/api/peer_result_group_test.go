package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

const lentID = "11111111111111111111111111111111"

// lentGroup is a build that one node has lent to another: a task that was finished before the trip, and a group.
type lentGroup struct {
	t                      *testing.T
	owner, builder         *env
	ownerRepo, buildRepo   string
	base                   string
	ownerEffort, atBuilder model.Effort
}

var groupTasks = []model.TaskDef{
	{Key: "T1", Title: "manual", Prompt: "write it", Acceptance: []string{"there"}, FilesTouched: []string{"manual.txt"}},
	{Key: "T2", Title: "a", Prompt: "write it", Acceptance: []string{"there"}, FilesTouched: []string{"a.txt"}, Cluster: "g", Part: model.PartFile},
	{Key: "T3", Title: "b", Prompt: "write it", Acceptance: []string{"there"}, FilesTouched: []string{"b.txt"}, Cluster: "g", Part: model.PartFile},
	{Key: "g", Title: "close", Prompt: "check it", Acceptance: []string{"there"}, FilesTouched: []string{"a.txt", "b.txt"}, Cluster: "g", Part: model.PartClose,
		DependsOn: []string{"T2", "T3"}},
}

func newLentGroup(t *testing.T) *lentGroup {
	t.Helper()
	g := &lentGroup{t: t, owner: newEnv(t, envOpt{engineGit: true, fastPoll: true}), builder: newEnv(t, envOpt{}), ownerRepo: smallRepo(t)}
	g.buildRepo = filepath.Join(t.TempDir(), "copy")
	gitIn(t, g.ownerRepo, "clone", "-q", "--no-local", "--", g.ownerRepo, g.buildRepo)
	g.base = strings.TrimSpace(gitIn(t, g.ownerRepo, "rev-parse", "HEAD"))
	peerTestMust(t, g.owner.st.UpdateSettings(t.Context(), "t", map[string]string{"min_free_space_gb": "1"}))
	g.ownerEffort, g.atBuilder = g.effort(g.owner, g.ownerRepo), g.effort(g.builder, g.buildRepo)
	enablePeers(t, g.owner)
	enablePeers(t, g.builder)
	there, here := httptest.NewServer(g.builder.mux), httptest.NewServer(g.owner.mux)
	t.Cleanup(there.Close)
	t.Cleanup(here.Close)
	fixturePeerGrant(t, g.owner, "builder", there.URL, "p1", true)
	fixturePeerGrant(t, g.builder, "mac", here.URL, "p1", true)
	fixturePeerCredential(t, g.owner, g.builder, "builder", "mac", "fixture-outbound-result-key")
	fixturePeerCredential(t, g.builder, g.owner, "mac", "builder", "fixture-inbound-receipt-key")
	g.lent(g.owner, "builder", g.ownerEffort.ID, "out")
	g.lent(g.builder, "mac", g.atBuilder.ID, "in")
	return g
}

func (g *lentGroup) effort(e *env, repo string) model.Effort {
	g.t.Helper()
	ctx := g.t.Context()
	peerTestMust(g.t, e.st.CreateProject(ctx, "t", store.Project{Slug: "p1", RepoPath: repo, ModelScope: "any"}))
	ef, err := e.st.CreateEffort(ctx, "t", "p1", "first", false)
	peerTestMust(g.t, err)
	q, err := e.st.SaveQueue(ctx, "t", ef.ID, groupTasks)
	peerTestMust(g.t, err)
	_, err = e.st.ApproveQueue(ctx, "t", ef.ID, q.Hash)
	peerTestMust(g.t, err)
	g.passed(e, ef.ID, "T1", "", "reader")
	return ef
}

func (g *lentGroup) lent(e *env, peer string, effort int64, direction string) {
	g.t.Helper()
	_, err := e.st.DB().ExecContext(g.t.Context(), `INSERT INTO delegations
		(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,created)
		VALUES (?,?,'p1',?,?,?,?,?,'running','fixture',1)`, lentID, peer, effort, g.ownerEffort.ID, g.atBuilder.ID, g.base, direction)
	peerTestMust(g.t, err)
	if direction == "out" {
		_, err = e.st.DB().ExecContext(g.t.Context(), "UPDATE efforts SET execution_peer=? WHERE id=?", peer, effort)
		peerTestMust(g.t, err)
	}
}

// passed makes a task pass with the stages it has in a real build. A part of a group has no reviewer.
func (g *lentGroup) passed(e *env, effort int64, key, commit, reviewer string) {
	g.t.Helper()
	ctx := g.t.Context()
	task, err := e.api.taskNamed(ctx, effort, key)
	peerTestMust(g.t, err)
	attempt, err := e.st.StartAttempt(ctx, task.ID, model.AttemptNormal, "", "writer")
	peerTestMust(g.t, err)
	roles := []string{"verify", "reviewer", "merge"}
	if reviewer == "" {
		roles = []string{"verify", "merge"}
	}
	for _, role := range roles {
		st, err := e.st.CreateStage(ctx, store.StageSpec{Attempt: attempt.ID, Role: role, Model: reviewer})
		peerTestMust(g.t, err)
		var report json.RawMessage // a stage that came along with the build has none
		if commit != "" {
			report, _ = json.Marshal(map[string]any{"kind": "merged", "commit": commit, "report": map[string]any{"pass": true}})
		}
		peerTestMust(g.t, e.st.FinishStage(ctx, st.ID, "pass", "fixture", report))
	}
	peerTestMust(g.t, e.st.FinishAttempt(ctx, attempt.ID, model.OutcomePassed, "", reviewer))
}

// built is the finished build on the other node, which had to add a task with a file of its own.
func (g *lentGroup) built(files ...string) {
	g.t.Helper()
	ctx, effort := g.t.Context(), g.atBuilder.ID
	peerTestMust(g.t, g.builder.st.AddTasks(ctx, "system", effort, []model.TaskDef{{Key: "T3-F1", Title: "c", Prompt: "write it",
		Acceptance: []string{"there"}, FilesTouched: []string{"c.txt"}, Cluster: "g", Part: model.PartFile}}, "queue.split", map[string]any{}))
	for _, file := range files {
		peerTestMust(g.t, os.WriteFile(filepath.Join(g.buildRepo, file), []byte(file+"\n"), 0o600))
	}
	gitIn(g.t, g.buildRepo, "add", "-A")
	gitIn(g.t, g.buildRepo, "commit", "-qm", "built")
	commit := strings.TrimSpace(gitIn(g.t, g.buildRepo, "rev-parse", "HEAD"))
	branch := "agentflow/lent"
	gitIn(g.t, g.buildRepo, "branch", branch, commit)
	for _, key := range []string{"T2", "T3", "T3-F1"} {
		g.passed(g.builder, effort, key, commit, "")
	}
	g.passed(g.builder, effort, "g", commit, "reader")
	complete := model.EffortComplete
	_, err := g.builder.st.UpdateEffort(ctx, "t", effort, store.EffortPatch{BaseCommit: &g.base, IntegrationBranch: &branch, Status: &complete})
	peerTestMust(g.t, err)
}

func (g *lentGroup) fetched(state string) store.PeerResult {
	g.t.Helper()
	ctx := g.t.Context()
	d, err := g.owner.st.PeerResultDelegation(ctx, lentID)
	peerTestMust(g.t, err)
	if err := g.owner.api.pullPeerResult(ctx, d); err != nil {
		g.t.Fatalf("fetch the result: %v", err)
	}
	// The engine takes it up by itself, long before its next round.
	var r store.PeerResult
	peerResultObserved(g.t, func() bool { r, _ = g.owner.st.GetPeerResult(ctx, lentID); return r.State == state })
	return r
}

func TestABuildWithAGroupComesHome(t *testing.T) {
	g := newLentGroup(t)
	g.built("manual.txt", "a.txt", "b.txt", "c.txt")
	if r := g.fetched(store.PeerResultIntegrated); r.IntegratedCommit == "" {
		t.Errorf("the result: %+v", r)
	}
	peerResultObserved(t, func() bool {
		away, err := g.owner.st.TransferFenced(t.Context(), g.ownerEffort.ID)
		return err == nil && !away
	})
	status, err := g.owner.st.TaskStatuses(t.Context(), g.ownerEffort.ID, model.Limits{})
	for _, task := range groupTasks {
		if err != nil || status[task.Key] != model.StatusPassed {
			t.Errorf("at home %s is %q (%v)", task.Key, status[task.Key], err)
		}
	}
}

func TestAFileNoTaskNamesKeepsABuildAway(t *testing.T) {
	g := newLentGroup(t)
	g.built("manual.txt", "a.txt", "b.txt", "c.txt", "stray.txt")
	if r := g.fetched(store.PeerResultBlocked); r.Blocker != store.PeerResultPolicy {
		t.Errorf("the result: %+v", r)
	}
}
