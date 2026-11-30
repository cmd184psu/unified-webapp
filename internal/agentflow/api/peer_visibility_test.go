package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

func seedVisibilityProject(t *testing.T, e *env, slug, title string) int64 {
	t.Helper()
	ctx := t.Context()
	repo := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("fixture git init: %v: %s", err, out)
	}
	if err := e.st.CreateProject(ctx, "fixture", store.Project{Slug: slug, RepoPath: repo, ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ef, err := e.st.CreateEffort(ctx, "fixture", slug, title, false)
	if err != nil {
		t.Fatal(err)
	}
	status := model.EffortQueueDraft
	if _, err := e.st.UpdateEffort(ctx, "fixture", ef.ID, store.EffortPatch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	q, err := e.st.SaveQueue(ctx, "fixture", ef.ID, []model.TaskDef{{
		Key: "T001", Title: "Implement task", Prompt: "Fixture prompt",
		Acceptance: []string{"Ready for verification"}, FilesTouched: []string{"fixture.go"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ApproveQueue(ctx, "fixture", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	status = model.EffortQueueAppr
	if _, err := e.st.UpdateEffort(ctx, "fixture", ef.ID, store.EffortPatch{Status: &status}); err != nil {
		t.Fatal(err)
	}
	return ef.ID
}

func visibilityFinishTask(t *testing.T, e *env, effort int64, outcome string) {
	t.Helper()
	ctx := t.Context()
	tasks, err := e.st.ListTasks(ctx, effort)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("fixture tasks: %v, %v", tasks, err)
	}
	attempt, err := e.st.StartAttempt(ctx, tasks[0].ID, model.AttemptNormal, t.TempDir(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.FinishAttempt(ctx, attempt.ID, outcome, "", "fixture-review"); err != nil {
		t.Fatal(err)
	}
}

func visibilityNodeName(t *testing.T, e *env, name string) {
	t.Helper()
	if err := e.st.UpdateSettings(t.Context(), "fixture", map[string]string{"node_name": name}); err != nil {
		t.Fatal(err)
	}
}

func readVisibilityBoard(t *testing.T, s *httptest.Server) peerBoardView {
	t.Helper()
	r, err := s.Client().Get(s.URL + "/api/peer-board")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var view peerBoardView
	if r.StatusCode != http.StatusOK {
		t.Fatalf("board status %d", r.StatusCode)
	}
	if err := json.NewDecoder(r.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestPeerVisibilityTwoNode(t *testing.T) {
	mac, builder, macServer, builderServer, macKey, builderKey := pairPeers(t)
	visibilityNodeName(t, mac, "Mac")
	visibilityNodeName(t, builder, "Builder")
	seedVisibilityProject(t, mac, "shared", "Mac effort")
	effort := seedVisibilityProject(t, builder, "shared", "Builder effort")
	seedVisibilityProject(t, builder, "private-project", "Private effort")
	tasks, err := builder.st.ListTasks(t.Context(), effort)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("fixture tasks: %v, %v", tasks, err)
	}
	if err := builder.st.SetWaitingReason(t.Context(), tasks[0].ID, "fixture-internal-reason"); err != nil {
		t.Fatal(err)
	}
	getStatus := func(target *httptest.Server, key string) peerclient.PeerStatus {
		t.Helper()
		resp, body := peerStatus(t, target, key)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("peer status %d", resp.StatusCode)
		}
		for _, secret := range []string{macKey, builderKey, "private-project", "Private effort", "Fixture prompt", "repo_path", "fixture.go", "fixture-internal-reason"} {
			if bytes.Contains(body, []byte(secret)) {
				t.Fatalf("status contains a field outside the projection")
			}
		}
		var status peerclient.PeerStatus
		if err := json.Unmarshal(body, &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	initial := getStatus(builderServer, macKey)
	if initial.Visibility == nil {
		t.Fatal("peer visibility projection missing")
	}
	host := initial.Visibility.Host
	if host.SampledAt == 0 || host.Cores < 1 || host.DiskFree == nil || host.Executing == nil || *host.Executing != 0 {
		t.Fatalf("expected timestamped node measurements: %+v", host)
	}
	if local := readVisibilityBoard(t, builderServer).Local.Visibility.Host; local.SampledAt != host.SampledAt {
		t.Fatalf("local and remote routes resampled a single node: %d vs %d", local.SampledAt, host.SampledAt)
	}
	if initial.Visibility == nil || len(initial.Visibility.Projects) != 0 || len(initial.Projects) != 0 || len(initial.Delegable) != 0 {
		t.Fatal("pairing alone disclosed a project")
	}
	mac.ok(http.MethodPut, "/api/peers/builder/projects/shared", map[string]bool{"allowed": true}, http.StatusNoContent)
	builder.ok(http.MethodPut, "/api/peers/laptop/projects/shared", map[string]bool{"allowed": true}, http.StatusNoContent)
	builder.ok(http.MethodGet, "/api/peers/laptop/projects", nil, http.StatusOK)
	scoped := getStatus(builderServer, macKey)
	if b := scoped.Visibility.Projects[0].Efforts[0].Blockers; len(b) != 1 || b[0].Kind != "waiting" || b[0].Task != "T001" {
		t.Fatalf("waiting reason was not projected as a safe blocker: %v", b)
	}

	// Even on the direct module mux, a native transport key cannot get the
	// operator's full list, event stream, board, or grant management.
	for _, path := range []string{"/api/projects", "/api/peer-board", "/api/events", "/api/peers/laptop/projects"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+macKey)
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Method: "apikey", Subject: "peer:laptop"}))
		rec := httptest.NewRecorder()
		builder.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("native key on %s = %d, want 403", path, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPut, "/api/peers/laptop/projects/private-project", bytes.NewBufferString(`{"allowed":true}`))
	req.Header.Set("X-API-Key", macKey)
	rec := httptest.NewRecorder()
	builder.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("native key grant = %d, want 403", rec.Code)
	}

	secondKey, err := genKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := builder.st.UpsertPeer(t.Context(), store.Peer{Name: "second", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := builder.st.StoreInboundKey(t.Context(), "second", sha256Hex(secondKey)); err != nil {
		t.Fatal(err)
	}
	if other := getStatus(builderServer, secondKey); len(other.Visibility.Projects) != 0 {
		t.Fatal("second peer inherited the first peer's grant")
	}

	mac.api.PollPeersOnce(t.Context())
	builder.api.PollPeersOnce(t.Context())
	before := readVisibilityBoard(t, macServer)
	reverse := readVisibilityBoard(t, builderServer)
	if len(before.Peers) != 1 || before.Peers[0].Name != "Builder" || len(before.Peers[0].Visibility.Projects) != 1 {
		t.Fatalf("Mac board did not receive the scoped Builder snapshot: %+v", before)
	}
	if len(reverse.Peers) != 2 || reverse.Peers[0].Name != "Mac" || len(reverse.Peers[0].Visibility.Projects) != 1 {
		t.Fatalf("Builder board did not receive the scoped Mac snapshot: %+v", reverse)
	}
	if progress := before.Peers[0].Visibility.Projects[0].Efforts[0].Progress; progress["total"] != 1 || progress["passed"] != 0 {
		t.Fatalf("initial task progress: %v", progress)
	}

	visibilityFinishTask(t, builder, effort, model.OutcomePassed)
	mac.api.PollPeersOnce(t.Context())
	after := readVisibilityBoard(t, macServer).Peers[0]
	if after.Visibility.Projects[0].Efforts[0].Progress["passed"] != 1 {
		t.Fatalf("Builder task completion did not converge on Mac")
	}

	builder.ok(http.MethodPut, "/api/peers/laptop/projects/shared", map[string]bool{"allowed": false}, http.StatusNoContent)
	mac.api.PollPeersOnce(t.Context())
	if len(readVisibilityBoard(t, macServer).Peers[0].Visibility.Projects) != 0 {
		t.Fatal("revoked project remains visible")
	}
	builder.ok(http.MethodPut, "/api/peers/laptop/projects/shared", map[string]bool{"allowed": true}, http.StatusNoContent)
	mac.api.PollPeersOnce(t.Context())
	if err := builder.st.DeleteInboundKey(t.Context(), "laptop"); err != nil {
		t.Fatal(err)
	}
	mac.api.PollPeersOnce(t.Context())
	if readVisibilityBoard(t, macServer).Peers[0].Visibility != nil {
		t.Fatal("unauthorized peer retained the prior snapshot")
	}
	if err := builder.st.StoreInboundKey(t.Context(), "laptop", sha256Hex(macKey)); err != nil {
		t.Fatal(err)
	}
	mac.api.PollPeersOnce(t.Context())
	builderServer.Close()
	mac.api.PollPeersOnce(t.Context())
	stale := readVisibilityBoard(t, macServer).Peers[0]
	if !stale.Stale || stale.LastOK == 0 || len(stale.Visibility.Projects) != 1 {
		t.Fatalf("offline peer did not retain a dated stale snapshot: %+v", stale)
	}
}

func TestPeerVisibilityRejectsLegacyStatusAndUntrustedErrors(t *testing.T) {
	e := newEnv(t, envOpt{})
	enablePeers(t, e)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			http.Error(w, "remote-secret-body", http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"protocol":1,"node":"legacy","projects":[{"slug":"private-legacy"}],"delegable":["private-legacy"]}`)
	}))
	defer remote.Close()
	p := store.Peer{Name: "old", BaseURL: remote.URL, Enabled: true}
	if err := e.st.UpsertPeer(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := e.api.writePeerKey(p.Name, "fixture-key"); err != nil {
		t.Fatal(err)
	}
	if body := e.ok(http.MethodGet, "/api/peers/old/status", nil, http.StatusOK); bytes.Contains(body, []byte("private-legacy")) {
		t.Fatal("operator status proxied the legacy peer's unscoped projects")
	}
	e.api.PollPeersOnce(t.Context())
	if body := e.ok(http.MethodGet, "/api/peer-board", nil, http.StatusOK); bytes.Contains(body, []byte("private-legacy")) {
		t.Fatal("board cached the legacy peer's unscoped projects")
	}
	if err := e.api.writePeerKey(p.Name, "wrong-key"); err != nil {
		t.Fatal(err)
	}
	e.api.PollPeersOnce(t.Context())
	for _, path := range []string{"/api/peer-board", "/api/peers", "/api/peers/old/status"} {
		if body := e.ok(http.MethodGet, path, nil, http.StatusOK); bytes.Contains(body, []byte("remote-secret-body")) {
			t.Fatalf("untrusted status error was reflected at %s", path)
		}
	}
}
