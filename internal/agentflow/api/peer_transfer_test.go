// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"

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

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

type transferNode struct {
	t         *testing.T
	dir, repo string
	mu        sync.RWMutex
	api       *API
	server    *httptest.Server
	lose      atomic.Bool
}

func moveMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func testNode(t *testing.T, repo string) *transferNode {
	n := &transferNode{t: t, dir: t.TempDir(), repo: repo}
	n.restart()
	n.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.mu.RLock()
		defer n.mu.RUnlock()
		if r.Header.Get("Authorization") == "Bearer fixture-agent" {
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Method: "apikey", Subject: "agent"}))
		}
		mux := http.NewServeMux()
		n.api.registerPeers(mux)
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
	t.Cleanup(func() { n.server.Close(); n.api.deps.Store.Close() })
	s := n.api.deps.Store
	moveMust(t, s.UpdateSettings(t.Context(), "fixture", map[string]string{"peers_enabled": "on"}))
	moveMust(t, s.CreateProject(t.Context(), "fixture", store.Project{Slug: "game", RepoPath: repo, ModelScope: "local"}))
	return n
}
func (n *transferNode) restart() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.api != nil {
		n.api.deps.Store.Close()
	}
	s, err := store.Open(filepath.Join(n.dir, "agentflow.db"))
	moveMust(n.t, err)
	git, err := gitsvc.New(n.dir)
	moveMust(n.t, err)
	n.api = New(Deps{Store: s, Git: git, DataDir: n.dir})
}
func (n *transferNode) pair(name string, other *transferNode, out, in string) {
	t := n.t
	s := n.api.deps.Store
	moveMust(t, s.UpsertPeer(t.Context(), store.Peer{Name: name, BaseURL: other.server.URL, Enabled: true}))
	moveMust(t, n.api.writePeerKey(name, out))
	moveMust(t, s.StoreInboundKey(t.Context(), name, sha256Hex(in)))
	moveMust(t, s.SetPeerProjectAccess(t.Context(), "fixture", name, "game", true))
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
	localTasks, err := s.ListTasks(ctx, active.ID)
	moveMust(t, err)
	task := localTasks[0].ID
	a.sql("INSERT INTO decision_inbox(effort,task,ruling_id,proposed_by,proposed_text,status,created) VALUES(?,?,'R1','fixture','keep the gate','confirmed',1)", active.ID, task)
	att, err := s.StartAttempt(ctx, task, "normal", "", "worker")
	moveMust(t, err)
	b.api.transferOS = "linux"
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
	a.restart()
	b.restart()
	b.lose.Store(false)
	a.api.recoverMoves(ctx)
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
	// A future effort follows placement and waits if the destination is busy.
	future, err := a.api.deps.Store.CreateEffort(ctx, "fixture", "game", "future", false)
	moveMust(t, err)
	if fenced, err := a.api.deps.Store.TransferFenced(ctx, future.ID); err != nil || !fenced {
		t.Fatalf("future placement: %v %v", fenced, err)
	}
	a.sql("UPDATE efforts SET status='ready' WHERE id=?", future.ID)
	back := b.call("mac", moveScope{Request: strings.Repeat("b", 32), Project: "game", Effort: remote}, 202)
	if len(back) != 1 || back[0].Status != "running" || back[0].RemoteEffort != active.ID {
		t.Fatalf("handback: %+v", back)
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
}
