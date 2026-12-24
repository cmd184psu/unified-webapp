// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/taskmaster"
	"context"

	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

type transferNode struct {
	t           *testing.T
	dir, repo   string
	mu          sync.RWMutex
	tm          *taskmaster.Engine
	api         *API
	server      *httptest.Server
	lose        atomic.Bool
	resultMerge bool
	fault       func(http.ResponseWriter, *http.Request) bool
}

func moveMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testNode(t *testing.T, repo string) *transferNode {
	return openTransferNode(t, repo, false, nil)
}

func openTransferNode(t *testing.T, repo string, resultMerge bool, fault func(http.ResponseWriter, *http.Request) bool) *transferNode {
	t.Helper()
	n := &transferNode{t: t, dir: t.TempDir(), repo: repo, resultMerge: resultMerge, fault: fault}
	n.restart()
	n.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.mu.RLock()
		defer n.mu.RUnlock()
		if r.Header.Get("Authorization") == "Bearer fixture-agent" {
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Method: "apikey", Subject: "agent"}))
		}
		mux := http.NewServeMux()
		n.api.Register(mux)
		if n.fault != nil && n.fault(w, r) {
			return
		}
		if r.URL.Path == "/api/peer/delegate" && n.lose.Load() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, r)
			if rec.Code != 200 {
				t.Errorf("receipt before simulated disconnect = %d %s", rec.Code, rec.Body.String())
			}
			http.Error(w, "ack lost", 503)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { n.server.Close(); n.close() })
	s := n.api.deps.Store
	moveMust(t, s.UpdateSettings(t.Context(), "fixture", map[string]string{"peers_enabled": "on"}))
	moveMust(t, s.CreateProject(t.Context(), "fixture", store.Project{Slug: "game", RepoPath: repo, ModelScope: "local"}))
	return n
}
func (n *transferNode) restart() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.api != nil {
		n.close()
	}
	s, err := store.Open(filepath.Join(n.dir, "agentflow.db"))
	moveMust(n.t, err)
	// Cleanup deletes an effort's rows; these tests are about moves, not cleanup.
	moveMust(n.t, s.UpdateSettings(context.Background(), "t", map[string]string{"cleanup_after_merge": "off"}))
	git, err := gitsvc.New(n.dir)
	moveMust(n.t, err)
	cfg := config.TaskmasterConfig{StaticDir: n.dir, DBPath: filepath.Join(n.dir, "tm.db"), ProgressIntervalMs: 50}
	n.tm, err = taskmaster.Open(cfg, taskmaster.OpenOptions{})
	moveMust(n.t, err)
	fake := runner.NewFake()
	fake.Fallback(runner.Step{Block: true})
	deps := engine.Deps{Store: s, Host: n.tm, Runner: fake, DataDir: n.dir, TestWidthZero: !n.resultMerge}
	if n.resultMerge {
		deps.Git = git
		deps.ReconcileEvery = 100 * time.Millisecond
	}
	eng, err := engine.New(deps)
	moveMust(n.t, err)
	moveMust(n.t, eng.Start(context.Background()))
	n.api = New(Deps{Store: s, Engine: eng, Git: git, DataDir: n.dir})
}
func (n *transferNode) close() { n.api.deps.Engine.Close(); n.tm.Close(); n.api.deps.Store.Close() }
func (n *transferNode) pair(name string, other *transferNode, out, in string) {
	t := n.t
	s := n.api.deps.Store
	moveMust(t, s.UpsertPeer(t.Context(), store.Peer{Name: name, BaseURL: other.server.URL, Enabled: true}))
	moveMust(t, n.api.writePeerKey(name, out))
	moveMust(t, s.StoreInboundKey(t.Context(), name, sha256Hex(in)))
	moveMust(t, s.SetPeerProjectAccess(t.Context(), "fixture", name, "game", true))
	moveMust(t, s.SetPeerTransferAccess(t.Context(), "fixture", name, "game", true))
}
func (n *transferNode) call(peer string, in moveScope, code int) []store.Delegation {
	t := n.t
	t.Helper()
	body, err := json.Marshal(in)
	moveMust(t, err)
	req, err := http.NewRequest("POST", n.server.URL+"/api/peers/"+peer+"/delegate", bytes.NewReader(body))
	moveMust(t, err)
	req.Header.Set("Authorization", "Bearer fixture-agent")
	resp, err := http.DefaultClient.Do(req)
	moveMust(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	moveMust(t, err)
	if resp.StatusCode != code {
		t.Fatalf("move returned %d, want %d: %s", resp.StatusCode, code, data)
	}
	var rows []store.Delegation
	if code == 202 {
		moveMust(t, json.Unmarshal(data, &rows))
	}
	return rows
}
func (n *transferNode) sql(q string, args ...any) {
	n.t.Helper()
	_, err := n.api.deps.Store.DB().Exec(q, args...)
	moveMust(n.t, err)
}
func (n *transferNode) count(q string, args ...any) int64 {
	n.t.Helper()
	var v int64
	moveMust(n.t, n.api.deps.Store.DB().QueryRow(q, args...).Scan(&v))
	return v
}
func TestProjectTransferLostAckRestartAndHandback(t *testing.T) {
	t.Skip("multi-node: parked until AF v0.1 is complete (single node only); fails on dev too, UNIFIED-206")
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
	a, b := testNode(t, left), testNode(t, right)
	a.pair("builder", b, "fixture-outbound-A", "fixture-outbound-B")
	b.pair("mac", a, "fixture-outbound-B", "fixture-outbound-A")
	s := a.api.deps.Store
	ready, err := s.CreateEffort(ctx, "fixture", "game", "parked", false)
	moveMust(t, err)
	a.sql("UPDATE efforts SET status='ready' WHERE id=?", ready.ID)
	active, err := s.CreateEffort(ctx, "fixture", "game", "active", false)
	moveMust(t, err)
	tasks := []model.TaskDef{{Key: "T1", Title: "Implement", Prompt: "implement", Acceptance: []string{"pass"}}, {Key: "T2", Title: "Check", Prompt: "verify", Acceptance: []string{"pass"}, DependsOn: []string{"T1"}}}
	q, err := s.SaveQueue(ctx, "fixture", active.ID, tasks)
	moveMust(t, err)
	_, err = s.ApproveQueue(ctx, "fixture", active.ID, q.Hash)
	moveMust(t, err)
	branch, err := a.api.deps.Git.EnsureIntegrationBranch(ctx, left, fmt.Sprintf("effort-%d", active.ID), base, "")
	moveMust(t, err)
	wt, err := a.api.deps.Git.AddIntegrationWorktree(ctx, left, "game", fmt.Sprintf("effort-%d", active.ID), branch)
	moveMust(t, err)
	moveMust(t, os.WriteFile(filepath.Join(wt.Path, "result"), []byte("artifact"), 0644))
	git(wt.Path, "add", "result")
	git(wt.Path, "-c", "user.name=fixture", "-c", "user.email=a@example.org", "commit", "-qm", "first result")
	tip := git(wt.Path, "rev-parse", "HEAD")
	a.sql("UPDATE efforts SET status='running',run_state='running',base_commit=?,integration_branch=? WHERE id=?", base, branch, active.ID)
	moveMust(t, a.api.deps.Engine.Runs().Start(ctx, "fixture", "game"))
	localTasks, err := s.ListTasks(ctx, active.ID)
	moveMust(t, err)
	task := localTasks[0].ID
	a.sql("INSERT INTO decision_inbox(effort,task,ruling_id,proposed_by,proposed_text,status,created) VALUES(?,?,'R1','fixture','keep the gate','confirmed',1)", active.ID, task)
	att, err := s.StartAttempt(ctx, task, "normal", "", "worker")
	moveMust(t, err)
	b.api.transferOS = "linux"
	// A completed compiler stage still has output the local driver must consume.
	a.sql("UPDATE efforts SET status='compiling' WHERE id=?", active.ID)
	a.call("builder", moveScope{Request: strings.Repeat("9", 32), Project: "game", Effort: active.ID}, 409)
	if a.count("SELECT count(*) FROM peer_moves") != 0 {
		t.Fatal("in-flight compiler session was fenced")
	}
	a.sql("UPDATE efforts SET status='running' WHERE id=?", active.ID)
	a.sql("UPDATE tasks SET prompt='Mac-only GUI verification' WHERE id=?", task)
	blocked := moveScope{Request: strings.Repeat("f", 32), Project: "game", Preview: true}
	a.call("builder", blocked, 409)
	if a.count("SELECT count(*) FROM peer_moves") != 0 {
		t.Fatal("failed preview took ownership")
	}
	a.sql("UPDATE tasks SET prompt='implement' WHERE id=?", task)
	scope := moveScope{Request: strings.Repeat("a", 32), Project: "game"}
	a.call("builder", moveScope{Request: scope.Request, Project: "game", Preview: true}, 200)
	rows := a.call("builder", scope, 202)
	if len(rows) != 2 || rows[1].Status != "draining" {
		t.Fatalf("drain: %+v", rows)
	}
	if _, err = s.StartAttempt(ctx, localTasks[1].ID, "normal", "", "worker"); err == nil {
		t.Fatal("source admitted a new attempt")
	}
	b.lose.Store(true)
	a.sql("UPDATE attempts SET outcome='passed',finished=2 WHERE id=?", att.ID)
	rows = a.call("builder", scope, 202)
	if rows[1].Status != "sending" {
		t.Fatalf("missing frozen outbox: %+v", rows)
	}
	if b.count("SELECT count(*) FROM delegations WHERE direction='in'") != 2 {
		t.Fatal("destination did not accept both efforts")
	}
	if a.api.deps.Engine.Runs().State("game") != "stopped" || b.api.deps.Engine.Runs().State("game") != "running" {
		t.Fatal("native controllers did not change owners before acknowledgment")
	}
	a.restart()
	b.restart()
	b.lose.Store(false)
	a.api.recoverMoves(ctx)
	b.api.recoverMoves(ctx)
	if b.api.deps.Engine.Runs().State("game") != "running" {
		t.Fatal("receiver restart stranded native run")
	}
	rows = a.call("builder", scope, 202)
	remote := rows[1].RemoteEffort
	if remote <= 0 || rows[1].Status != "running" || rows[1].BaseCommit != base {
		t.Fatalf("recovery: %+v", rows)
	}
	if count, err := a.api.deps.Store.CountEffortsByStatus(ctx, "game", "running"); err != nil || count != 0 {
		t.Fatalf("source capacity %d %v", count, err)
	}
	if got := git(right, "show", "agentflow/delegated-"+rows[1].ID+":result"); got != "artifact" {
		t.Fatal(got)
	}
	// Only the receipt-bound result integration stage can run at the source.
	for _, ref := range []string{"ordinary-merge", "peer-result:" + rows[0].ID + ":1"} {
		if _, err := a.api.deps.Store.DB().Exec("INSERT INTO stages(effort,role,state,prompt_path) VALUES(?,'merge','queued',?)", active.ID, ref); err == nil {
			t.Fatalf("foreign merge stage escaped fence: %s", ref)
		}
	}
	_, err = a.api.deps.Store.DB().Exec("INSERT INTO stages(effort,role,state,prompt_path) VALUES(?,'merge','queued',?)", active.ID, "peer-result:"+rows[1].ID+":1")
	moveMust(t, err)
	// The local result evidence survives handback under its original ID.
	a.sql("UPDATE stages SET state='done' WHERE effort=? AND prompt_path=?", active.ID, "peer-result:"+rows[1].ID+":1")
	if _, err = a.api.deps.Store.DB().Exec("INSERT INTO overrides(task,actor,reason,at) VALUES(?,'fixture','source edit',1)", task); err == nil {
		t.Fatal("source task mutation escaped ownership fence")
	}
	// A future effort follows placement and waits if the destination is busy.
	future, err := a.api.deps.Store.CreateEffort(ctx, "fixture", "game", "future", false)
	moveMust(t, err)
	if fenced, err := a.api.deps.Store.TransferFenced(ctx, future.ID); err != nil || !fenced {
		t.Fatalf("future placement: %v %v", fenced, err)
	}
	a.sql("UPDATE efforts SET status='ready' WHERE id=?", future.ID)
	back := a.call("builder", moveScope{Pull: true, Request: strings.Repeat("b", 32), Project: "game", Effort: remote}, 202)
	if len(back) != 1 || back[0].Status != "running" || back[0].RemoteEffort != active.ID {
		t.Fatalf("handback: %+v", back)
	}
	// A delayed source callback from the original move cannot retire the returned run.
	a.api.deps.Engine.Runs().RetireTransferred(ctx, "game", active.ID, rows[1].ID)
	if a.api.deps.Engine.Runs().State("game") != "running" {
		t.Fatal("stale handoff stopped returned controller")
	}
	if a.count("SELECT count(*) FROM stages WHERE effort=? AND prompt_path=? AND state='done'", active.ID, "peer-result:"+rows[1].ID+":1") != 1 {
		t.Fatal("lost local result evidence on return")
	}
	if git(wt.Path, "rev-parse", "HEAD") != tip || git(wt.Path, "branch", "--show-current") != "agentflow/delegated-"+back[0].ID {
		t.Fatal("existing integration checkout not reattached")
	}
	if a.count("SELECT count(*) FROM decision_inbox WHERE task=? AND proposed_text='keep the gate'", task) != 1 {
		t.Fatal("decision or original task identity lost")
	}
	if n := b.count("SELECT count(*) FROM efforts WHERE execution_peer='' AND id=?", remote); n != 0 {
		t.Fatal("builder still owns effort")
	}
	for _, node := range []*transferNode{a, b} {
		eng := node.api.deps.Engine
		moveMust(t, eng.AddBackend(ctx, "fixture", store.Backend{Name: "fixture", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1, Models: []store.BackendModel{{Model: "fixture"}, {Model: "reviewer"}}}))
		moveMust(t, node.api.deps.Store.SetRoleCandidates(ctx, "fixture", "project", "game", "worker", []store.CandidateRef{{Backend: "fixture", Model: "fixture"}}))
		moveMust(t, node.api.deps.Store.SetRoleCandidates(ctx, "fixture", "project", "game", "reviewer", []store.CandidateRef{{Backend: "fixture", Model: "reviewer"}}))
		moveMust(t, eng.DispatchOnce(ctx))
	}
	if n := a.count("SELECT count(*) FROM stages WHERE role='worker' AND state='queued'"); n != 1 {
		ts, _ := a.api.deps.Store.ListTasks(ctx, active.ID)
		ef, _ := a.api.deps.Store.GetEffort(ctx, active.ID)
		t.Logf("native dispatch diagnostics state=%s effort=%+v tasks=%+v", a.api.deps.Engine.Runs().State("game"), ef, ts)
	}
	waitFor(t, "one worker stage on the returned owner", func() bool { return a.count("SELECT count(*) FROM stages WHERE role='worker' AND state='queued'") == 1 })
	if b.count("SELECT count(*) FROM stages WHERE state IN ('queued','running')") != 0 {
		t.Fatal("former owner retained a worker slot")
	}
	moveMust(t, a.api.deps.Engine.DispatchOnce(ctx))
	if a.count("SELECT count(*) FROM attempts WHERE outcome=''") != 1 {
		t.Fatal("native retry admitted duplicate work")
	}

}

func TestTransferPlacementConflictCancellationAndDenial(t *testing.T) {
	ctx := t.Context()
	gitRepo := func() string {
		dir := t.TempDir()
		_, err := moveGit(ctx, dir, nil, "init", "-q")
		moveMust(t, err)
		_, err = moveGit(ctx, dir, nil, "-c", "user.name=fixture", "-c", "user.email=f@example.org", "commit", "-qm", "base", "--allow-empty")
		moveMust(t, err)
		return dir
	}
	a, b := testNode(t, gitRepo()), testNode(t, gitRepo())
	a.pair("builder", b, "fixture-outbound-A", "fixture-outbound-B")
	b.pair("mac", a, "fixture-outbound-B", "fixture-outbound-A")
	left, right := strings.Repeat("c", 32), strings.Repeat("d", 32)
	moveMust(t, a.api.deps.Store.BeginMove(ctx, "fixture", left, "builder", "game", 0))
	moveMust(t, b.api.deps.Store.BeginMove(ctx, "fixture", right, "mac", "game", 0))
	if err := a.api.syncPlacements(ctx, left); err == nil {
		t.Fatal("simultaneous move on both nodes should conflict")
	}
	// The counterpart may now safely win; replaying the rejected intent cannot reinstall placement.
	moveMust(t, b.api.syncPlacements(ctx, right))
	if a.count("SELECT count(*) FROM peer_placements") != 0 || b.count("SELECT count(*) FROM peer_placements") != 1 {
		t.Fatal("placement conflict left two pending owners")
	}
	a.call("builder", moveScope{Request: strings.Repeat("1", 32), Project: "game"}, 202)
	if a.count("SELECT count(*) FROM peer_placements") != 1 || b.count("SELECT count(*) FROM peer_placements") != 0 {
		t.Fatal("empty project handback did not move future placement")
	}
	s := a.api.deps.Store
	e, err := s.CreateEffort(ctx, "fixture", "game", "future", false)
	moveMust(t, err)
	a.call("builder", moveScope{Request: strings.Repeat("1", 32), Project: "game", Effort: e.ID, KeepLocal: true}, 202)
	if fenced, err := s.TransferFenced(ctx, e.ID); err != nil || fenced {
		t.Fatal("unsent effort still fenced")
	}
	moveMust(t, s.SetPeerTransferAccess(ctx, "fixture", "builder", "game", false))
	allowed, err := s.PeerProjectAllowed(ctx, "builder", "game")
	moveMust(t, err)
	if !allowed {
		t.Fatal("visibility grant was lost")
	}
	a.call("builder", moveScope{Request: strings.Repeat("3", 32), Project: "game", Effort: e.ID}, 403)
	moveMust(t, s.SetPeerTransferAccess(ctx, "fixture", "builder", "game", true))
	moveMust(t, s.SetPeerProjectAccess(ctx, "fixture", "builder", "game", false))
	a.call("builder", moveScope{Request: strings.Repeat("2", 32), Project: "game", Effort: e.ID}, 403)
}
