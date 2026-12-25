package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

// checkingNodes are two paired nodes. The first has the project and a commit no branch has.
func checkingNodes(t *testing.T) (*transferNode, *transferNode, string) {
	t.Helper()
	repo := smallRepo(t)
	gitIn(t, repo, "checkout", "-q", "dev")
	commitFile(t, repo, "a.txt", "one\n")
	gitIn(t, repo, "checkout", "-q", "--detach")
	commit := commitFile(t, repo, "work.txt", "unfinished\n")
	gitIn(t, repo, "checkout", "-q", "dev")
	a, b := testNode(t, repo), openTransferNode(t, smallRepo(t), true, nil)
	a.pair("builder", b, "fixture-outbound-A", "fixture-outbound-B")
	b.pair("mac", a, "fixture-outbound-B", "fixture-outbound-A")
	b.sql("DELETE FROM projects WHERE slug='game'")
	moveMust(t, b.api.deps.Store.UpdateSettings(t.Context(), "t", map[string]string{"copies_folder": t.TempDir(),
		"load_cap_tenths": "100", "min_free_mem_gb": "1", "min_free_space_gb": "1"}))
	p := a.project("game")
	p.BaseBranch = "dev"
	moveMust(t, a.api.deps.Store.UpdateProject(t.Context(), "t", p))
	return a, b, commit
}

// checkOnBuilder repeats the check while the project is still being copied, as AF does at its next check.
func (n *transferNode) checkOnBuilder(order engine.AwayCheck) ([]verify.CommandResult, error) {
	n.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		got, err := n.api.checkOn(n.t.Context(), "box", "builder", order)
		if err == nil || !strings.Contains(err.Error(), "being copied") || time.Now().After(end) {
			return got, err
		}
	}
}

func TestAnotherNodeChecksUnfinishedWork(t *testing.T) {
	a, b, commit := checkingNodes(t)
	order := engine.AwayCheck{Project: "game", Commit: commit, Commands: []verify.Argv{{"/bin/cat", "work.txt"}, {"/only/on/the/mac.sh"}, {"/usr/bin/false"}}}
	got, err := a.checkOnBuilder(order)
	if err != nil || len(got) != 3 {
		t.Fatalf("the answer: %+v, %v", got, err)
	}
	if got[0].Node != "box" || got[0].Failed() || !strings.Contains(got[0].Output, "unfinished") {
		t.Errorf("the check of the work: %+v", got[0])
	}
	if got[1].Argv != nil {
		t.Errorf("a command that is not there was run: %+v", got[1])
	}
	if !got[2].Failed() {
		t.Errorf("a failing check passed: %+v", got[2])
	}
	if now := b.api.deps.Engine.RunningChecks(); len(now) != 0 {
		t.Errorf("finished checks are still listed: %+v", now)
	}
	repo := b.project("game").RepoPath
	if left := gitIn(t, repo, "for-each-ref", "--format=%(objectname)", "refs/agentflow"); strings.Contains(left, commit) {
		t.Errorf("the commit of the check was kept")
	}
	if trees := gitIn(t, repo, "worktree", "list"); strings.Contains(trees, "check-") {
		t.Errorf("the copy for the check was kept: %s", trees)
	}
	if on := gitIn(t, repo, "log", "-1", "--format=%s", "dev"); on != "a.txt" {
		t.Errorf("the check moved the branch to %q", on)
	}
}

func TestANodeWithoutRoomTakesNoCheck(t *testing.T) {
	a, b, commit := checkingNodes(t)
	moveMust(t, b.api.deps.Store.UpdateSettings(t.Context(), "t", map[string]string{store.TuneTakeChecks: "0"}))
	_, err := a.checkOnBuilder(engine.AwayCheck{Project: "game", Commit: commit, Commands: []verify.Argv{{"/usr/bin/true"}}})
	if err == nil || !strings.Contains(err.Error(), "no room") {
		t.Errorf("want it refused for want of room, got %v", err)
	}
}

// A node that goes away leaves no check running on the other one.
func TestAForgottenCheckIsStopped(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	var jobs checkJobs
	id, ok := jobs.begin(&checkJob{peer: "mac", stop: stop}, 1)
	if !ok {
		t.Fatal("not taken")
	}
	if _, ok := jobs.begin(&checkJob{peer: "mac"}, 1); ok {
		t.Error("a second check was taken where one is the most")
	}
	if jobs.dropForgotten(id, time.Now().Add(checkForgotten/2)) {
		t.Error("dropped too early")
	}
	if !jobs.dropForgotten(id, time.Now().Add(2*checkForgotten)) {
		t.Error("still kept")
	}
	if ctx.Err() == nil {
		t.Error("still running")
	}
	if got := jobs.ask(id, "mac"); got.Why == "" {
		t.Errorf("a dropped check is still known: %+v", got)
	}
}
