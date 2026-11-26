package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestPeerResultReplayAndDependency(t *testing.T) {
	s, path := openTemp(t)
	newProject(t, s, "peer-project")
	ef, err := s.CreateEffort(ctx, "owner", "peer-project", "remote work", false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.SaveQueue(ctx, "owner", ef.ID, []model.TaskDef{
		{Key: "REMOTE", Phase: "P1", Title: "remote task", Prompt: "remote work", Acceptance: []string{"verified"}},
		{Key: "LOCAL", Phase: "P1", Title: "local task", Prompt: "local work", Acceptance: []string{"verified"}, DependsOn: []string{"REMOTE"}},
		{Key: "LINKED", Phase: "P1", Title: "independently linked task", Prompt: "linked work", Acceptance: []string{"verified"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApproveQueue(ctx, "owner", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, task := range tasks {
		ids[task.Key] = task.ID
	}
	b := PeerResultBinding{
		Delegation: strings.Repeat("1", 32), Peer: "builder", Project: "peer-project", Effort: ef.ID,
		RemoteEffort: 77, BaseCommit: strings.Repeat("a", 40), QueueHash: q.Hash,
	}
	now := time.Now()
	if err := s.BindPeerResult(ctx, b, []int64{ids["REMOTE"]}, []int64{ids["LINKED"]}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.BindPeerResult(ctx, b, []int64{ids["REMOTE"]}, []int64{ids["LINKED"]}, now); err != nil {
		t.Fatal(err)
	}
	wrong := b
	wrong.Peer = "different-peer"
	if err := s.BindPeerResult(ctx, wrong, []int64{ids["REMOTE"]}, []int64{ids["LINKED"]}, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("rebound saved identity: %v", err)
	}
	ensureStates := func(st *Store, remote, local model.Status) {
		t.Helper()
		out, err := st.TaskStatuses(ctx, ef.ID, model.Limits{})
		if err != nil || out["REMOTE"] != remote || out["LOCAL"] != local || out["LINKED"] != local {
			t.Fatalf("statuses: %+v, %v", out, err)
		}
	}
	ensureStates(s, model.StatusBlocked, model.StatusBlocked)
	ev := PeerResultEvidenceID{Commit: strings.Repeat("b", 40), BundleHash: strings.Repeat("c", 64), EvidenceHash: strings.Repeat("d", 64)}
	if err := s.RecordPeerResult(ctx, b, ev, PeerResultFinished, now); err != nil {
		t.Fatal(err)
	}
	if err := s.BlockPeerResult(ctx, b.Delegation, PeerResultEvidence, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPeerResult(ctx, b, ev, PeerResultReviewed, now); err != nil {
		t.Fatal(err)
	}
	if r, err := s.GetPeerResult(ctx, b.Delegation); err != nil || r.Blocker != PeerResultEvidence || r.Commit != ev.Commit {
		t.Fatalf("missing evidence receipt: %+v %v", r, err)
	}
	if err := s.BlockPeerResult(ctx, b.Delegation, PeerResultEvidence, now); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{PeerResultFinished, PeerResultReviewed, PeerResultReceived} {
		if err := s.RecordPeerResult(ctx, b, ev, state, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.BlockPeerResult(ctx, b.Delegation, PeerResultConflict, now); err != nil {
		t.Fatal(err)
	}
	if err := s.BlockPeerResult(ctx, b.Delegation, PeerResultConflict, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPeerResult(ctx, b, ev, PeerResultReceived, now); err != nil {
		t.Fatal(err)
	}
	ensureStates(s, model.StatusBlocked, model.StatusBlocked)
	if _, err := s.StartAttempt(ctx, ids["LINKED"], model.AttemptNormal, "", "model"); !errors.Is(err, ErrConflict) {
		t.Fatalf("early dependent admission: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.RetryPeerResult(ctx, b.Delegation, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryPeerResult(ctx, b.Delegation, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate retry: %v", err)
	}
	merged := strings.Repeat("e", 40)
	if err := s.CompletePeerResult(ctx, b.Delegation, merged, now); err != nil {
		t.Fatal(err)
	}
	if err := s.CompletePeerResult(ctx, b.Delegation, merged, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordPeerResult(ctx, b, ev, PeerResultReceived, now); err != nil {
		t.Fatal(err)
	}
	ensureStates(s, model.StatusPassed, model.StatusReady)
	a, err := s.StartAttempt(ctx, ids["LINKED"], model.AttemptNormal, "", "model")
	if err != nil || a.N != 1 {
		t.Fatalf("dependent admission: %+v, %v", a, err)
	}
	if _, err := s.StartAttempt(ctx, ids["LINKED"], model.AttemptNormal, "", "model"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate dependent admission: %v", err)
	}
	var blocks, successes int
	if err := s.db.QueryRow("SELECT count(*) FILTER(WHERE action='peer.result.blocked'), count(*) FILTER(WHERE action='peer.result.integrated') FROM events").Scan(&blocks, &successes); err != nil || blocks != 2 || successes != 1 {
		t.Fatalf("events: %d blocked, %d integrated, %v", blocks, successes, err)
	}
}
