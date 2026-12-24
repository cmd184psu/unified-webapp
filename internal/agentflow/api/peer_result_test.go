package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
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
	"cmd184psu/unified-webapp/internal/taskmaster/worker"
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
	peerTestMust(t, e.st.CreateProject(t.Context(), "fixture", store.Project{Slug: slug, RepoPath: repo, ModelScope: "any", FeedbackCmds: feedback}))
	return approveResultFixture(t, e.st, slug)
}

func approveResultFixture(t *testing.T, s *store.Store, slug string) (model.Effort, model.Task, string) {
	t.Helper()
	ctx := t.Context()
	ef, err := s.CreateEffort(ctx, "fixture", slug, "Result fixture", false)
	peerTestMust(t, err)
	q, err := s.SaveQueue(ctx, "fixture", ef.ID, []model.TaskDef{{Key: "A", Phase: "P1", Title: "Current work", Prompt: "Edit a file", Acceptance: []string{"reviewed"}, FilesTouched: []string{"game.txt"}}})
	peerTestMust(t, err)
	_, err = s.ApproveQueue(ctx, "fixture", ef.ID, q.Hash)
	peerTestMust(t, err)
	tasks, err := s.ListTasks(ctx, ef.ID)
	peerTestMust(t, err)
	return ef, tasks[0], q.Hash
}

func TestPeerTransferResultAutomaticRecovery(t *testing.T) {
	worker.SetPollIntervalForTest(20 * time.Millisecond)
	t.Cleanup(func() { worker.SetPollIntervalForTest(5 * time.Second) })
	ctx := t.Context()
	ownerRepo, remoteRepo, followRepo := t.TempDir(), t.TempDir(), t.TempDir()
	peerResultTestGit(t, ownerRepo, "init", "-qb", "main")
	peerResultTestGit(t, ownerRepo, "commit", "--allow-empty", "-qm", "trusted base")
	base := peerResultTestGit(t, ownerRepo, "rev-parse", "HEAD")
	for _, repo := range []string{remoteRepo, followRepo} {
		peerResultTestGit(t, repo, "clone", "--no-local", "--", ownerRepo, ".")
	}

	var staleReceipt atomic.Pointer[[]byte]
	var replays, droppedBundles atomic.Int64
	var dropBundle atomic.Bool
	owner := openTransferNode(t, ownerRepo, true, func(w http.ResponseWriter, r *http.Request) bool {
		if stale := staleReceipt.Load(); stale != nil && strings.HasSuffix(r.URL.Path, "/receipt") {
			w.Header().Set("Content-Type", "application/json")
			if _, err := w.Write(*stale); err == nil {
				replays.Add(1)
			}
			return true
		}
		return false
	})
	remote := openTransferNode(t, remoteRepo, false, func(w http.ResponseWriter, r *http.Request) bool {
		if dropBundle.Load() && strings.HasSuffix(r.URL.Path, "/bundle") {
			droppedBundles.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	const ownerKey, remoteKey = "fixture-owner-key", "fixture-remote-key"
	owner.pair("builder", remote, ownerKey, remoteKey)
	remote.pair("mac", owner, remoteKey, ownerKey)
	s, rs := owner.api.deps.Store, remote.api.deps.Store
	peerTestMust(t, s.UpdateSettings(ctx, "fixture", map[string]string{"peer_poll_seconds": "1", "min_free_space_gb": "1"}))
	peerTestMust(t, rs.UpdateSettings(ctx, "fixture", map[string]string{"peer_poll_seconds": "1"}))
	peerTestMust(t, s.CreateProject(ctx, "fixture", store.Project{Slug: "follow", RepoPath: followRepo, ModelScope: "local"}))
	follow, dependent, _ := approveResultFixture(t, s, "follow")
	source, assigned, _ := approveResultFixture(t, s, "game")
	eng := owner.api.deps.Engine
	peerTestMust(t, eng.AddBackend(ctx, "fixture", store.Backend{Name: "local", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "writer"}, {Model: "reviewer"}}}))
	peerTestMust(t, s.SetRoleCandidates(ctx, "fixture", "global", "", "worker", []store.CandidateRef{{Backend: "local", Model: "writer"}}))
	peerTestMust(t, s.SetRoleCandidates(ctx, "fixture", "global", "", "reviewer", []store.CandidateRef{{Backend: "local", Model: "reviewer"}}))

	effortName := fmt.Sprintf("effort-%d", source.ID)
	git := owner.api.deps.Git
	branch, err := git.EnsureIntegrationBranch(ctx, ownerRepo, effortName, base, "")
	peerTestMust(t, err)
	_, err = git.AddIntegrationWorktree(ctx, ownerRepo, "game", effortName, branch)
	peerTestMust(t, err)
	_, err = s.UpdateEffort(ctx, "fixture", source.ID, store.EffortPatch{BaseCommit: &base, IntegrationBranch: &branch})
	peerTestMust(t, err)

	scope := moveScope{Request: strings.Repeat("8", 32), Project: "game", Effort: source.ID}
	rows := owner.call("builder", scope, http.StatusAccepted)
	if len(rows) != 1 || rows[0].Status != "running" || rows[0].RemoteEffort == source.ID || rows[0].RemoteEffort <= 0 {
		t.Fatalf("transfer did not bind distinct source and destination efforts: %+v", rows)
	}
	move := rows[0]
	if replay := owner.call("builder", scope, http.StatusAccepted); len(replay) != 1 || replay[0].ID != move.ID || replay[0].RemoteEffort != move.RemoteEffort {
		t.Fatalf("duplicate transfer changed ownership: %+v", replay)
	}
	if _, err := s.StartAttempt(ctx, assigned.ID, model.AttemptNormal, "", "writer"); err == nil {
		t.Fatal("source admitted an attempt after transfer")
	}
	shadow, err := rs.GetEffort(ctx, move.RemoteEffort)
	peerTestMust(t, err)
	produced, err := rs.ListTasks(ctx, shadow.ID)
	peerTestMust(t, err)
	if len(produced) != 1 || produced[0].Key != assigned.Key {
		t.Fatalf("wrong checkpoint tasks: %+v", produced)
	}

	link := fmt.Sprintf("/api/projects/follow/efforts/%d/peer-result/dependencies", follow.ID)
	body := fmt.Sprintf(`{"delegation":%q,"task":%q}`, move.ID, dependent.Key)
	for range 2 {
		peerWorkflowRequest(t, owner, http.MethodPost, link, "fixture-agent", body, http.StatusNoContent)
	}
	peerWorkflowRequest(t, owner, http.MethodPost, "/api/projects/follow/run/start", "fixture-agent", "", http.StatusOK)

	// Inspect the local operator's task and the explicitly shared peer projection.
	peerTestMust(t, s.SetPeerProjectAccess(ctx, "fixture", "builder", "follow", true))
	localTask := func() TaskDetail {
		raw := peerWorkflowRequest(t, owner, http.MethodGet, fmt.Sprintf("/api/projects/follow/efforts/%d/tasks/%s", follow.ID, dependent.Key), "fixture-agent", "", http.StatusOK)
		var v TaskDetail
		peerTestMust(t, json.Unmarshal(raw, &v))
		return v
	}
	sharedEffort := func(n *transferNode, key, slug string, id int64) peerclient.VisibilityEffort {
		raw := peerWorkflowRequest(t, n, http.MethodGet, "/api/peer/status", key, "", http.StatusOK)
		var st peerclient.PeerStatus
		peerTestMust(t, json.Unmarshal(raw, &st))
		for _, p := range st.Visibility.Projects {
			if p.Slug == slug {
				for _, e := range p.Efforts {
					if e.ID == id {
						return e
					}
				}
			}
		}
		t.Fatalf("missing authorized effort %s/%d", slug, id)
		return peerclient.VisibilityEffort{}
	}
	waitingOnPeer := func(e peerclient.VisibilityEffort) bool {
		return slices.ContainsFunc(e.Blockers, func(b peerclient.VisibilityBlock) bool {
			return b.Task == dependent.Key && b.Kind == "awaiting_peer_result"
		})
	}
	before := localTask()
	sharedBefore := sharedEffort(owner, remoteKey, "follow", follow.ID)
	t.Logf("before remote completion: local=%s reason=%q shared=%v", before.Status, before.WaitingReason, sharedBefore.Blockers)
	if !strings.Contains(before.WaitingReason, "builder") || !strings.Contains(before.WaitingReason, "game") || !waitingOnPeer(sharedBefore) {
		t.Error("local or shared board omitted the outstanding peer dependency")
	}
	// Seed the producer's completed stage evidence. Transfer, export,
	// receipt, Git integration and dependent dispatch use native paths.
	attempt, err := rs.StartAttempt(ctx, produced[0].ID, model.AttemptNormal, "", "writer")
	peerTestMust(t, err)
	remoteWT, err := remote.api.deps.Git.AddIntegrationWorktree(ctx, remoteRepo, "game", fmt.Sprintf("effort-%d", shadow.ID), shadow.IntegrationBranch)
	peerTestMust(t, err)
	peerTestMust(t, os.WriteFile(filepath.Join(remoteWT.Path, "game.txt"), []byte("reviewed result\n"), 0o600))
	peerResultTestGit(t, remoteWT.Path, "add", "game.txt")
	peerResultTestGit(t, remoteWT.Path, "commit", "-qm", "reviewed result")
	commit := peerResultTestGit(t, remoteWT.Path, "rev-parse", "HEAD")
	proof := json.RawMessage(fmt.Sprintf(`{"kind":"merged","commit":%q,"report":{"pass":true}}`, commit))
	for _, role := range []string{"verify", "reviewer", "merge"} {
		stage, err := rs.CreateStage(ctx, store.StageSpec{Attempt: attempt.ID, Role: role, Model: "reviewer"})
		peerTestMust(t, err)
		peerTestMust(t, rs.FinishStage(ctx, stage.ID, "pass", "fixture", proof))
	}
	peerTestMust(t, rs.FinishAttempt(ctx, attempt.ID, model.OutcomePassed, "", "reviewer"))
	complete := model.EffortComplete
	_, err = rs.UpdateEffort(ctx, "fixture", shadow.ID, store.EffortPatch{Status: &complete})
	peerTestMust(t, err)
	dropBundle.Store(true)

	startPoller := func(n *transferNode) func() {
		pollCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			n.api.RunPeerPoller(pollCtx)
		}()
		return func() { cancel(); <-done }
	}
	stopOwner := startPoller(owner)
	t.Cleanup(stopOwner)
	peerResultObserved(t, func() bool {
		result, _ := s.GetPeerResult(ctx, move.ID)
		return droppedBundles.Load() > 0 && result.State == store.PeerResultBlocked && result.Blocker == store.PeerResultEvidence
	})
	stale := peerWorkflowRequest(t, owner, http.MethodGet, "/api/peer/results/"+move.ID+"/receipt", remoteKey, "", http.StatusOK)
	var blocked store.PeerResultView
	peerTestMust(t, json.Unmarshal(stale, &blocked))
	if blocked.State != store.PeerResultBlocked || blocked.Blocker != store.PeerResultEvidence {
		t.Fatalf("missing evidence receipt: %s", stale)
	}
	if count := owner.count("SELECT count(*) FROM attempts WHERE task=?", dependent.ID); count != 0 {
		t.Fatalf("dependent dispatched with %d attempts before reviewed artifact delivery", count)
	}

	remote.restart()
	rs = remote.api.deps.Store
	if fenced, err := rs.TransferFenced(ctx, shadow.ID); err != nil || fenced {
		t.Fatalf("restart changed destination ownership: fenced=%v err=%v", fenced, err)
	}
	t.Cleanup(startPoller(remote))
	dropBundle.Store(false)
	var accepted store.PeerResultView
	peerResultObserved(t, func() bool {
		local, _ := s.EffortPeerResult(ctx, source.ID)
		mirror, _ := rs.EffortPeerResult(ctx, shadow.ID)
		accepted = local
		return local.State == store.PeerResultIntegrated && local == mirror &&
			owner.count("SELECT count(*) FROM attempts WHERE task=?", dependent.ID) == 1
	})
	result, err := s.GetPeerResult(ctx, move.ID)
	peerTestMust(t, err)
	if result.Commit != commit || accepted.Commit != peerResultTestGit(t, ownerRepo, "rev-parse", branch) ||
		peerResultTestGit(t, ownerRepo, "show", branch+":game.txt") != "reviewed result" ||
		peerResultTestGit(t, ownerRepo, "rev-parse", "HEAD") != base {
		t.Fatalf("unexpected integration or promotion: %+v", result)
	}

	// The same operator surfaces clear the wait after automatic result integration.
	src, dst := sharedEffort(owner, remoteKey, "game", source.ID), sharedEffort(remote, ownerKey, "game", shadow.ID)
	opened := localTask()
	if src.ResultState != store.PeerResultIntegrated || dst.ResultState != src.ResultState || strings.Contains(opened.WaitingReason, "builder") || waitingOnPeer(sharedEffort(owner, remoteKey, "follow", follow.ID)) {
		t.Fatalf("unexpected post-integration board: owner=%s remote=%s follow=%+v", src.ResultState, dst.ResultState, opened.TaskView)
	}
	t.Logf("after verified integration: owner=%s producer=%s follow=%s attempts=%d", src.ResultState, dst.ResultState, opened.Status, opened.Attempts)
	// A proxy replay of the earlier genuine receipt must not downgrade the
	// completed mirror or cause a second merge or dependent attempt.
	staleReceipt.Store(&stale)
	peerResultObserved(t, func() bool { return replays.Load() >= 2 })
	mirror, err := rs.EffortPeerResult(ctx, shadow.ID)
	peerTestMust(t, err)
	if mirror != accepted ||
		owner.count("SELECT count(*) FROM stages WHERE effort=? AND prompt_path LIKE 'peer-result:%'", source.ID) != 1 ||
		owner.count("SELECT count(*) FROM attempts WHERE task=?", dependent.ID) != 1 {
		t.Fatalf("replayed receipt changed a completed workflow: source=%+v mirror=%+v", accepted, mirror)
	}
	// An integrated result brings the effort home, where it gets its final check and completes, so the
	// project can be closed and deleted.
	peerResultObserved(t, func() bool {
		got, err := s.GetEffort(ctx, source.ID)
		return err == nil && got.Status == model.EffortComplete
	})
	if fenced, err := s.TransferFenced(ctx, source.ID); err != nil || fenced {
		t.Fatalf("integrated result left the source effort fenced: fenced=%v err=%v", fenced, err)
	}
	if got, err := s.GetEffort(ctx, source.ID); err != nil || got.Status != model.EffortComplete {
		t.Fatalf("source effort after integrated result: %+v err=%v", got, err)
	}
}

func peerWorkflowRequest(t *testing.T, n *transferNode, method, path, key, body string, status int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, n.server.URL+path, strings.NewReader(body))
	peerTestMust(t, err)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := n.server.Client().Do(req)
	peerTestMust(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	peerTestMust(t, err)
	if resp.StatusCode != status {
		t.Fatalf("%s %s returned %d, want %d: %s", method, path, resp.StatusCode, status, data)
	}
	return data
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
			if r.Commit != resultCommit || r.IntegratedCommit == "" || peerResultTestGit(t, ownerRepo, "show", localBranch+":kept.txt") != "owner diverged" {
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
			peerTestMust(t, remote.st.UpsertPeer(ctx, store.Peer{Name: "mac", BaseURL: ownerServer.URL}))
			rec := httptest.NewRecorder()
			remote.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("a node that is switched off got %d", rec.Code)
			}
		})
	}
}
