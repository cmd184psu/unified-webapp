package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

const awayID = "11111111111111111111111111111111"

// awayEffort is an effort that another node has built. It has one more task for each outcome of a task that stayed.
func awayEffort(t *testing.T, s *Store, stayed ...string) model.Effort {
	t.Helper()
	newProject(t, s, "lent")
	ef, err := s.CreateEffort(ctx, "owner", "lent", "built elsewhere", false)
	if err != nil {
		t.Fatal(err)
	}
	defs := []model.TaskDef{{Key: "T1", Phase: "P1", Title: "t", Prompt: "p", Acceptance: []string{"a"}}}
	for i := range stayed {
		defs = append(defs, model.TaskDef{Key: fmt.Sprintf("S%d", i), Phase: "P1", Title: "t", Prompt: "p", Acceptance: []string{"a"}})
	}
	q, err := s.SaveQueue(ctx, "owner", ef.ID, defs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApproveQueue(ctx, "owner", ef.ID, q.Hash); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.ListTasks(ctx, ef.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, outcome := range stayed {
		stay(t, s, tasks[i+1], outcome)
	}
	if _, err = s.DB().Exec(`INSERT INTO delegations(id,peer,project,effort,source_effort,remote_effort,base_commit,direction,status,request,predecessor,digest,created)
		VALUES(?,'helper','lent',?,?,7,?,'out','running','r','','d',1)`, awayID, ef.ID, ef.ID, strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB().Exec("UPDATE efforts SET execution_peer='helper' WHERE id=?", ef.ID); err != nil {
		t.Fatal(err)
	}
	b := PeerResultBinding{Delegation: awayID, Peer: "helper", Project: "lent", Effort: ef.ID, RemoteEffort: 7,
		BaseCommit: strings.Repeat("a", 40), QueueHash: q.Hash}
	if err = s.BindPeerResult(ctx, b, []int64{tasks[0].ID}, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	return ef
}

func integrate(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB().Exec("UPDATE peer_results SET state='integrated', integrated_commit=? WHERE delegation=?", strings.Repeat("b", 40), awayID); err != nil {
		t.Fatal(err)
	}
}

func returning(t *testing.T, s *Store) []Delegation {
	t.Helper()
	out, err := s.ReturningEfforts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A task that was finished here before the move is not the other node's to return. One that nobody has done is.
func TestAnEffortComesHomeWithTheTasksThatStayed(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		home    int
	}{{model.OutcomePassed, 1}, {model.OutcomeFailed, 0}} {
		s, _ := openTemp(t)
		awayEffort(t, s, tc.outcome)
		integrate(t, s)
		if got := returning(t, s); len(got) != tc.home {
			t.Errorf("with a task that %s here, %d efforts come home, want %d", tc.outcome, len(got), tc.home)
		}
		s.Close()
	}
}

// stay gives a task that is not lent out the outcome it had before the move.
func stay(t *testing.T, s *Store, task model.Task, outcome string) {
	t.Helper()
	at, err := s.StartAttempt(ctx, task.ID, model.AttemptNormal, "", "writer")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishAttempt(ctx, at.ID, outcome, "", "reader"); err != nil {
		t.Fatal(err)
	}
}

// An effort comes home to be finished once its result is merged, but a project builds one effort at a time.
func TestAnEffortComesHomeWhenItsProjectIsFree(t *testing.T) {
	s, _ := openTemp(t)
	defer s.Close()
	ef := awayEffort(t, s)
	if got := returning(t, s); len(got) != 0 {
		t.Fatalf("came home without its result: %+v", got)
	}
	integrate(t, s)
	other, err := s.CreateEffort(ctx, "owner", "lent", "built here meanwhile", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := returning(t, s); len(got) != 0 {
		t.Fatalf("came home while effort %d is open: %+v", other.ID, got)
	}
	done := model.EffortComplete
	if _, err = s.UpdateEffort(ctx, "owner", other.ID, EffortPatch{Status: &done}); err != nil {
		t.Fatal(err)
	}
	back := returning(t, s)
	if len(back) != 1 || back[0].Effort != ef.ID {
		t.Fatalf("returning: %+v", back)
	}
	for range 2 {
		if err := s.TakeHome(ctx, back[0]); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ActiveEffort(ctx, "lent")
	if err != nil || got.ID != ef.ID || got.Status != model.EffortRunning || got.BaseCommit != back[0].BaseCommit {
		t.Fatalf("at home: %+v %v", got, err)
	}
	if fenced, err := s.TransferFenced(ctx, ef.ID); err != nil || fenced {
		t.Fatalf("still lent out: %t %v", fenced, err)
	}
	status, err := s.TaskStatuses(ctx, ef.ID, model.Limits{})
	if err != nil || status["T1"] != model.StatusPassed {
		t.Fatalf("tasks: %+v %v", status, err)
	}
}
