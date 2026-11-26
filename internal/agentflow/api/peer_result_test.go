package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/runner"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func peerResultTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func peerTestMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fixtureResultEffort(t *testing.T, e *env, slug, repo string, feedback []string) (model.Effort, model.Task, string) {
	t.Helper()
	ctx := t.Context()
	peerTestMust(t, e.st.CreateProject(ctx, "fixture", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any", FeedbackCmds: feedback}))
	ef, err := e.st.CreateEffort(ctx, "fixture", slug, "Result fixture", false)
	peerTestMust(t, err)
	q, err := e.st.SaveQueue(ctx, "fixture", ef.ID, []model.TaskDef{{Key: "A", Phase: "P1", Title: "Current work", Prompt: "Edit a file", Acceptance: []string{"reviewed"}, FilesTouched: []string{"game.txt"}}})
	peerTestMust(t, err)
	_, err = e.st.ApproveQueue(ctx, "fixture", ef.ID, q.Hash)
	peerTestMust(t, err)
	tasks, err := e.st.ListTasks(ctx, ef.ID)
	peerTestMust(t, err)
	return ef, tasks[0], q.Hash
}

func fixturePeerGrant(t *testing.T, e *env, name, url, project string, allowed bool) {
	t.Helper()
	peerTestMust(t, e.st.UpsertPeer(t.Context(), store.Peer{Name: name, BaseURL: url, Enabled: true}))
	grant := any(e.st).(interface {
		SetPeerProjectAccess(context.Context, string, string, string, bool) error
	})
	peerTestMust(t, grant.SetPeerProjectAccess(t.Context(), "fixture", name, project, allowed))
}

func fixturePeerCredential(t *testing.T, sender, receiver *env, recipient, senderName, key string) {
	t.Helper()
	peerTestMust(t, sender.api.writePeerKey(recipient, key))
	sum := sha256.Sum256([]byte(key))
	peerTestMust(t, receiver.st.StoreInboundKey(t.Context(), senderName, hex.EncodeToString(sum[:])))
}

func peerResultObserved(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("native result did not reach the expected state")
}

// Run this fixture on the combined branch, with the real visibility grant,
// transfer fence and result schema installed.
func TestPeerResultTwoNodeNativeReplay(t *testing.T) {
	for _, tc := range []string{"clean", "conflict", "rejected verification"} {
		t.Run(tc, func(t *testing.T) {
			owner := newEnv(t, envOpt{engineGit: true, fastPoll: true})
			if !owner.st.PeerResultPollReady() {
				t.Skip("requires the visibility and transfer lanes")
			}
			remote := newEnv(t, envOpt{})
			enablePeers(t, owner)
			enablePeers(t, remote)
			ctx := t.Context()
			peerTestMust(t, owner.st.UpdateSettings(ctx, "fixture", map[string]string{"min_free_space_gb": "1"}))
			var offline atomic.Bool
			remoteServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if offline.Load() {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				remote.mux.ServeHTTP(w, r)
			}))
			defer remoteServer.Close()
			ownerServer := httptest.NewServer(owner.mux)
			defer ownerServer.Close()
			ownerRepo := t.TempDir()
			peerResultTestGit(t, ownerRepo, "init", "-qb", "main")
			peerTestMust(t, os.WriteFile(filepath.Join(ownerRepo, "game.txt"), []byte("base\n"), 0o600))
			peerResultTestGit(t, ownerRepo, "add", "game.txt")
			peerResultTestGit(t, ownerRepo, "commit", "-qm", "trusted base")
			base := peerResultTestGit(t, ownerRepo, "rev-parse", "HEAD")
			remoteRepo := filepath.Join(t.TempDir(), "remote")
			followRepo := filepath.Join(t.TempDir(), "follow")
			peerResultTestGit(t, ownerRepo, "clone", "--no-local", "--", ownerRepo, remoteRepo)
			peerResultTestGit(t, ownerRepo, "clone", "--no-local", "--", ownerRepo, followRepo)
			var checks []string
			if tc == "rejected verification" {
				checks = []string{"sh -c 'echo owner-rejected; exit 9'"}
			}
			local, _, queue := fixtureResultEffort(t, owner, "game", ownerRepo, checks)
			shadow, produced, remoteQueue := fixtureResultEffort(t, remote, "game", remoteRepo, nil)
			if queue != remoteQueue {
				t.Fatal("checkpoint queue hashes differ")
			}
			follow, dependent, _ := fixtureResultEffort(t, owner, "follow", followRepo, nil)
			owner.fake.Fallback(runner.Step{Block: true})
			peerTestMust(t, owner.eng.AddBackend(ctx, "fixture", store.Backend{Name: "local", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
				Models: []store.BackendModel{{Model: "writer"}, {Model: "reviewer"}}}))
			peerTestMust(t, owner.st.SetRoleCandidates(ctx, "fixture", "global", "", "worker", []store.CandidateRef{{Backend: "local", Model: "writer"}}))
			peerTestMust(t, owner.st.SetRoleCandidates(ctx, "fixture", "global", "", "reviewer", []store.CandidateRef{{Backend: "local", Model: "reviewer"}}))
			fixturePeerGrant(t, owner, "builder", remoteServer.URL, "game", true)
			fixturePeerGrant(t, remote, "mac", ownerServer.URL, "game", true)
			fixturePeerCredential(t, owner, remote, "builder", "mac", "fixture-outbound-result-key")
			fixturePeerCredential(t, remote, owner, "mac", "builder", "fixture-inbound-receipt-key")
			const id = "11111111111111111111111111111111"
			localBranch, err := owner.api.deps.Git.EnsureIntegrationBranch(ctx, ownerRepo, "effort-1", base, "")
			peerTestMust(t, err)
			localWT, err := owner.api.deps.Git.AddIntegrationWorktree(ctx, ownerRepo, "game", "effort-1", localBranch)
			peerTestMust(t, err)
			_, err = owner.st.UpdateEffort(ctx, "fixture", local.ID, store.EffortPatch{BaseCommit: &base, IntegrationBranch: &localBranch})
			peerTestMust(t, err)
			_, err = owner.st.DB().ExecContext(ctx, "UPDATE efforts SET execution_peer='builder' WHERE id=?", local.ID)
			peerTestMust(t, err)
			_, err = owner.st.DB().ExecContext(ctx, `INSERT INTO delegations
				(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,created)
				VALUES (?,'builder','game',?,?,?,?,'out','running','fixture',1)`, id, local.ID, local.ID, shadow.ID, base)
			peerTestMust(t, err)
			_, err = remote.st.DB().ExecContext(ctx, `INSERT INTO delegations
				(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,created)
				VALUES (?,'mac','game',?,?,?,?,'in','running','fixture',1)`, id, shadow.ID, local.ID, shadow.ID, base)
			peerTestMust(t, err)
			for range 2 {
				owner.ok(http.MethodPost, fmt.Sprintf("/api/projects/follow/efforts/%d/peer-result/dependencies", follow.ID),
					map[string]string{"delegation": id, "task": dependent.Key}, http.StatusNoContent)
			}
			peerTestMust(t, owner.eng.Runs().Start(ctx, "fixture", "follow"))
			offline.Store(true)
			peerTestMust(t, os.WriteFile(filepath.Join(remoteRepo, "game.txt"), []byte("reviewed current result\n"), 0o600))
			peerResultTestGit(t, remoteRepo, "add", "game.txt")
			peerResultTestGit(t, remoteRepo, "commit", "-qm", "reviewed result")
			resultCommit := peerResultTestGit(t, remoteRepo, "rev-parse", "HEAD")
			remoteBranch := "agentflow/fixture-shadow"
			peerResultTestGit(t, remoteRepo, "branch", remoteBranch, resultCommit)
			complete := model.EffortComplete
			_, err = remote.st.UpdateEffort(ctx, "fixture", shadow.ID, store.EffortPatch{BaseCommit: &base, IntegrationBranch: &remoteBranch})
			peerTestMust(t, err)
			attempt, err := remote.st.StartAttempt(ctx, produced.ID, model.AttemptNormal, "", "writer")
			peerTestMust(t, err)
			for _, role := range []string{"verify", "reviewer", "merge"} {
				st, err := remote.st.CreateStage(ctx, store.StageSpec{Attempt: attempt.ID, Role: role, Model: "reviewer"})
				peerTestMust(t, err)
				parsed, _ := json.Marshal(map[string]any{"kind": "merged", "commit": resultCommit, "report": map[string]any{"pass": true}})
				peerTestMust(t, remote.st.FinishStage(ctx, st.ID, "pass", "fixture", parsed))
			}
			peerTestMust(t, remote.st.FinishAttempt(ctx, attempt.ID, model.OutcomePassed, "", "reviewer"))
			_, err = remote.st.UpdateEffort(ctx, "fixture", shadow.ID, store.EffortPatch{Status: &complete})
			peerTestMust(t, err)
			peerTestMust(t, os.WriteFile(filepath.Join(localWT.Path, "kept.txt"), []byte("owner diverged\n"), 0o600))
			if tc == "conflict" {
				peerTestMust(t, os.WriteFile(filepath.Join(localWT.Path, "game.txt"), []byte("conflicting edit\n"), 0o600))
			}
			peerResultTestGit(t, localWT.Path, "add", "-A")
			peerResultTestGit(t, localWT.Path, "commit", "-qm", "owner moved during disconnect")
			before := peerResultTestGit(t, localWT.Path, "rev-parse", "HEAD")
			owner.api.PollPeerResults(ctx)
			if r, err := owner.st.GetPeerResult(ctx, id); err != nil || r.State != store.PeerResultWaiting {
				t.Fatalf("offline receipt: %+v %v", r, err)
			}
			offline.Store(false)
			d, err := owner.st.PeerResultDelegation(ctx, id)
			peerTestMust(t, err)
			for range 2 {
				peerTestMust(t, owner.api.pullPeerResult(ctx, d))
			}
			peerTestMust(t, owner.eng.Advance(ctx))
			want := store.PeerResultIntegrated
			if tc != "clean" {
				want = store.PeerResultBlocked
			}
			peerResultObserved(t, func() bool { r, _ := owner.st.GetPeerResult(ctx, id); return r.State == want })
			if tc != "clean" {
				a, err := owner.st.ListAttempts(ctx, dependent.ID)
				peerTestMust(t, err)
				if len(a) != 0 || peerResultTestGit(t, localWT.Path, "rev-parse", "HEAD") != before {
					t.Fatal("blocker published work or opened dependent")
				}
				remote.api.PollPeerResults(ctx)
				here, err := owner.st.EffortPeerResult(ctx, local.ID)
				peerTestMust(t, err)
				there, err := remote.st.EffortPeerResult(ctx, shadow.ID)
				peerTestMust(t, err)
				wantBlocker := store.PeerResultConflict
				if tc == "rejected verification" {
					wantBlocker = store.PeerResultVerify
				}
				if !reflect.DeepEqual(here, there) || here.Blocker != wantBlocker {
					t.Fatalf("blocker did not converge to %s: %+v %+v", wantBlocker, here, there)
				}
				for _, node := range []*env{owner, remote} {
					p, err := node.api.visibilityProject(ctx, "game")
					peerTestMust(t, err)
					if len(p.Efforts) != 1 || p.Efforts[0].ResultState != store.PeerResultBlocked ||
						!slices.ContainsFunc(p.Efforts[0].Blockers, func(b peerclient.VisibilityBlock) bool { return b.Kind == wantBlocker }) {
						t.Fatalf("board result blocker: %+v", p)
					}
					items, err := node.eng.Attention(ctx)
					peerTestMust(t, err)
					count := 0
					for _, item := range items {
						if item.Kind == "peer_result_blocked" {
							count++
						}
					}
					if count != 1 {
						t.Fatalf("expected one actionable blocker at each node, got %d", count)
					}
				}
			}
			if tc == "rejected verification" {
				return
			}
			if tc == "conflict" {
				peerTestMust(t, os.WriteFile(filepath.Join(localWT.Path, "game.txt"), []byte("base\n"), 0o600))
				peerResultTestGit(t, localWT.Path, "add", "game.txt")
				peerResultTestGit(t, localWT.Path, "commit", "-qm", "owner resolves conflicting path")
				peerTestMust(t, owner.st.RetryPeerResult(ctx, id, time.Now()))
				peerTestMust(t, owner.eng.Advance(ctx))
			}
			peerResultObserved(t, func() bool { r, _ := owner.st.GetPeerResult(ctx, id); return r.State == store.PeerResultIntegrated })
			peerTestMust(t, owner.api.pullPeerResult(ctx, d))
			peerTestMust(t, owner.eng.Advance(ctx))
			peerResultObserved(t, func() bool { a, _ := owner.st.ListAttempts(ctx, dependent.ID); return len(a) == 1 })
			r, err := owner.st.GetPeerResult(ctx, id)
			peerTestMust(t, err)
			if r.Commit != resultCommit || r.IntegratedCommit == "" || peerResultTestGit(t, localWT.Path, "show", "HEAD:kept.txt") != "owner diverged" {
				t.Fatalf("wrong integration: %+v", r)
			}
			remote.api.PollPeerResults(ctx)
			there, err := remote.st.EffortPeerResult(ctx, shadow.ID)
			peerTestMust(t, err)
			if there.State != store.PeerResultIntegrated || there.Commit != r.IntegratedCommit {
				t.Fatalf("remote mirror: %+v", there)
			}
			if peerResultTestGit(t, ownerRepo, "rev-parse", "HEAD") != base {
				t.Fatal("peer integration bypassed the local promotion boundary")
			}
			req := httptest.NewRequest(http.MethodGet, "/api/peer/results/"+id+"/manifest", nil)
			denied := httptest.NewRecorder()
			remote.mux.ServeHTTP(denied, req)
			if denied.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated request returned %d", denied.Code)
			}
			req.Header.Set("Authorization", "Bearer fixture-outbound-result-key")
			fixturePeerGrant(t, remote, "mac", ownerServer.URL, "game", false)
			rec := httptest.NewRecorder()
			remote.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("revoked project grant returned %d", rec.Code)
			}
		})
	}
}
