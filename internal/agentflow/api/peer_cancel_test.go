package api

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// movedPair builds two paired nodes with one effort moved from a to b and running there.
func movedPair(t *testing.T, fault func(http.ResponseWriter, *http.Request) bool) (a, b *transferNode, effort, remote int64) {
	t.Helper()
	ctx := t.Context()
	left, right := t.TempDir(), t.TempDir()
	git := func(repo string, args ...string) string {
		t.Helper()
		v, err := moveGit(ctx, repo, nil, args...)
		moveMust(t, err)
		return v
	}
	git(left, "init", "-q")
	git(left, "-c", "user.name=fixture", "-c", "user.email=a@example.org", "commit", "--allow-empty", "-qm", "base")
	base := git(left, "rev-parse", "HEAD")
	git(right, "clone", "-q", "--", left, ".")
	a = openTransferNode(t, left, false, nil)
	b = openTransferNode(t, right, false, fault)
	a.pair("builder", b, "fixture-outbound-A", "fixture-outbound-B")
	b.pair("mac", a, "fixture-outbound-B", "fixture-outbound-A")
	s := a.api.deps.Store
	ef, err := s.CreateEffort(ctx, "fixture", "game", "moved", false)
	moveMust(t, err)
	tasks := []model.TaskDef{{Key: "T1", Title: "Implement", Prompt: "implement", Acceptance: []string{"pass"}}}
	q, err := s.SaveQueue(ctx, "fixture", ef.ID, tasks)
	moveMust(t, err)
	_, err = s.ApproveQueue(ctx, "fixture", ef.ID, q.Hash)
	moveMust(t, err)
	branch, err := a.api.deps.Git.EnsureIntegrationBranch(ctx, left, fmt.Sprintf("effort-%d", ef.ID), base, "")
	moveMust(t, err)
	_, err = a.api.deps.Git.AddIntegrationWorktree(ctx, left, "game", fmt.Sprintf("effort-%d", ef.ID), branch)
	moveMust(t, err)
	a.sql("UPDATE efforts SET status='running',run_state='running',base_commit=?,integration_branch=? WHERE id=?", base, branch, ef.ID)
	moveMust(t, a.api.deps.Engine.Runs().Start(ctx, "game", "game"))
	b.api.transferOS = "linux"
	rows := a.call("builder", moveScope{Request: strings.Repeat("c", 32), Project: "game", Effort: ef.ID}, 202)
	if len(rows) != 1 || rows[0].Status != "running" || rows[0].RemoteEffort <= 0 {
		t.Fatalf("move did not reach running: %+v", rows)
	}
	return a, b, ef.ID, rows[0].RemoteEffort
}

func cancelMoveCall(t *testing.T, n *transferNode, effort int64, abandon bool) (int, string) {
	t.Helper()
	body := fmt.Sprintf(`{"abandon":%v}`, abandon)
	req, err := http.NewRequest("POST", fmt.Sprintf("%s/api/projects/game/efforts/%d/cancel-move", n.server.URL, effort), bytes.NewReader([]byte(body)))
	moveMust(t, err)
	req.Header.Set("Authorization", "Bearer fixture-agent")
	resp, err := http.DefaultClient.Do(req)
	moveMust(t, err)
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

// The owner cancels a move: it gets its effort back (unfenced) and the peer's copy is abandoned.
func TestCancelMoveReleasesTheOwnerAndAbandonsThePeerCopy(t *testing.T) {
	a, b, effort, remote := movedPair(t, nil)
	if fenced, _ := a.api.deps.Store.TransferFenced(t.Context(), effort); !fenced {
		t.Fatal("effort should be fenced while it is moved")
	}
	code, body := cancelMoveCall(t, a, effort, false)
	if code != 200 {
		t.Fatalf("cancel-move = %d %s", code, body)
	}
	if fenced, _ := a.api.deps.Store.TransferFenced(t.Context(), effort); fenced {
		t.Fatal("effort still fenced after cancel")
	}
	if n := a.count("SELECT count(*) FROM delegations WHERE effort=? AND status='cancelled' AND detail=''", effort); n != 1 {
		t.Fatal("delegation not cancelled with the notice delivered")
	}
	if n := b.count("SELECT count(*) FROM efforts WHERE id=? AND status='abandoned'", remote); n != 1 {
		t.Fatal("the peer's copy was not abandoned")
	}
	// The owner can now close the effort like any local one, and cancelling twice is refused.
	if err := a.api.deps.Engine.AbandonEffort(t.Context(), "fixture", effort); err != nil {
		t.Fatalf("abandon after cancel: %v", err)
	}
	if code, _ := cancelMoveCall(t, a, effort, false); code != 409 {
		t.Fatalf("second cancel = %d, want 409", code)
	}
}

// With "abandon" the owner closes the effort in the same call.
func TestCancelMoveCanAbandonInOneCall(t *testing.T) {
	a, _, effort, _ := movedPair(t, nil)
	if code, body := cancelMoveCall(t, a, effort, true); code != 200 {
		t.Fatalf("cancel-move abandon = %d %s", code, body)
	}
	if n := a.count("SELECT count(*) FROM efforts WHERE id=? AND status='abandoned'", effort); n != 1 {
		t.Fatal("effort not abandoned")
	}
}

// An offline peer is told later: the notice stays queued and the poller delivers it.
func TestCancelMoveQueuesTheNoticeForAnOfflinePeer(t *testing.T) {
	offline := true
	a, b, effort, remote := movedPair(t, func(w http.ResponseWriter, r *http.Request) bool {
		if offline && r.URL.Path == "/api/peer/cancel" {
			http.Error(w, "offline", 503)
			return true
		}
		return false
	})
	if code, body := cancelMoveCall(t, a, effort, true); code != 200 {
		t.Fatalf("cancel-move = %d %s", code, body)
	}
	if n := a.count("SELECT count(*) FROM delegations WHERE effort=? AND status='cancelled' AND detail='cancel-notice'", effort); n != 1 {
		t.Fatal("notice not queued for the offline peer")
	}
	if n := b.count("SELECT count(*) FROM efforts WHERE id=? AND status='abandoned'", remote); n != 0 {
		t.Fatal("peer copy abandoned although it was offline")
	}
	offline = false
	a.api.retryCancelNotices(t.Context())
	if n := a.count("SELECT count(*) FROM delegations WHERE effort=? AND detail=''", effort); n != 1 {
		t.Fatal("queued notice not cleared after delivery")
	}
	if n := b.count("SELECT count(*) FROM efforts WHERE id=? AND status='abandoned'", remote); n != 1 {
		t.Fatal("peer copy not abandoned after the retry")
	}
}

// Another effort of the project is active here: a plain cancel would leave two, so it is refused,
// and cancelling with abandon leaves the other effort and the project's run alone.
func TestCancelMoveLeavesTheProjectsOtherEffortAlone(t *testing.T) {
	a, _, effort, _ := movedPair(t, nil)
	other, err := a.api.deps.Store.CreateEffort(t.Context(), "fixture", "game", "other", false)
	moveMust(t, err)
	runBefore := a.api.deps.Engine.Runs().State("game")
	if code, _ := cancelMoveCall(t, a, effort, false); code != 409 {
		t.Fatalf("cancel without abandon next to another active effort = %d, want 409", code)
	}
	if fenced, _ := a.api.deps.Store.TransferFenced(t.Context(), effort); !fenced {
		t.Fatal("a refused cancel changed the move")
	}
	if code, body := cancelMoveCall(t, a, effort, true); code != 200 {
		t.Fatalf("cancel with abandon = %d %s", code, body)
	}
	if n := a.count("SELECT count(*) FROM efforts WHERE id=? AND status='abandoned'", effort); n != 1 {
		t.Fatal("moved effort not abandoned")
	}
	if n := a.count("SELECT count(*) FROM efforts WHERE id=? AND status NOT IN ('abandoned','complete')", other.ID); n != 1 {
		t.Fatal("the other effort was touched")
	}
	if got := a.api.deps.Engine.Runs().State("game"); got != runBefore {
		t.Fatalf("cancelling changed the project's run from %s to %s", runBefore, got)
	}
}
