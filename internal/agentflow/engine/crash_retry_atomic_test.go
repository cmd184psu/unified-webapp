package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A failed strike write must leave the original crash as the newest stage,
// so the next reconcile can retry it with the original budget.
func TestCrashRetryAdmissionRollsBackWhenStrikeFails(t *testing.T) {
	for _, role := range []string{"worker", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			ctx := context.Background()
			c := newChainRun(t, nil, chainDefs()[:1])
			c.eng.deps.Clock = func() time.Time { return time.Now().Add(time.Hour) }
			p, err := c.st.GetProject(ctx, c.slug)
			if err != nil {
				t.Fatal(err)
			}
			ef, err := c.st.GetEffort(ctx, c.effort)
			if err != nil {
				t.Fatal(err)
			}
			att, err := c.st.StartAttempt(ctx, c.tasks[0].ID, model.AttemptNormal, "", "m1")
			if err != nil {
				t.Fatal(err)
			}
			st, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: role, Backend: "gpu", Model: "m2"})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.st.FinishStage(ctx, st.ID, OutcomeInfraCrash, "exit 2", nil); err != nil {
				t.Fatal(err)
			}
			last, err := c.st.GetStage(ctx, st.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.st.DB().ExecContext(ctx, `CREATE TRIGGER fail_charge BEFORE INSERT ON infra_retries BEGIN SELECT RAISE(ABORT,'retry write interrupted'); END`); err != nil {
				t.Fatal(err)
			}
			ch := &chain{proj: p, eff: ef, task: c.tasks[0], att: att, stages: []model.Stage{last}}
			if _, err := c.eng.handleInfra(ctx, ch, last); err == nil || !strings.Contains(err.Error(), "retry write interrupted") {
				t.Fatalf("expected injected error, got %v", err)
			}
			stages, err := c.st.ListAttemptStages(ctx, att.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(stages) != 1 || stages[0].ID != last.ID {
				t.Fatalf("admitted a retry despite a failed strike write: %+v", stages)
			}
			if _, err := c.st.DB().ExecContext(ctx, "DROP TRIGGER fail_charge"); err != nil {
				t.Fatal(err)
			}
			if admitted, err := c.eng.handleInfra(ctx, ch, last); err != nil || !admitted {
				t.Fatalf("retry after restoring writes: admitted=%t err=%v", admitted, err)
			}
			inputs, err := c.st.TaskInputs(ctx, c.effort)
			if err != nil || len(inputs) != 1 || len(inputs[0].InfraIDs) != 1 {
				t.Fatalf("retry accounting after recovery: %+v err=%v", inputs, err)
			}
			stages, err = c.st.ListAttemptStages(ctx, att.ID)
			if err != nil || len(stages) != 2 || stages[1].Role != role {
				t.Fatalf("expected one %s successor, got %+v err=%v", role, stages, err)
			}
			if _, err := c.eng.handleInfra(ctx, ch, last); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("stale retry admission: %v", err)
			}
		})
	}
}

func TestCrashRetryAssignmentCommitsWithSuccessor(t *testing.T) {
	ctx := context.Background()
	c := newChainRun(t, nil, chainDefs()[:1])
	att, err := c.st.StartAttempt(ctx, c.tasks[0].ID, model.AttemptNormal, "", "m1")
	if err != nil {
		t.Fatal(err)
	}
	last, err := c.st.CreateStage(ctx, store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.st.FinishStage(ctx, last.ID, OutcomeInfraCrash, "exit 2", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.st.SetWaitingReason(ctx, c.tasks[0].ID, "pool unavailable"); err != nil {
		t.Fatal(err)
	}
	sp := store.StageSpec{Attempt: att.ID, Role: "worker", Backend: "gpu", Model: "m2", ModelRetryOf: last.ID, ChargeInfraRetry: true}
	if _, err := c.st.DB().ExecContext(ctx, "CREATE TRIGGER fail_assignment BEFORE UPDATE OF worker_model ON attempts BEGIN SELECT RAISE(ABORT, 'assignment interrupted'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.CreateStage(ctx, sp); err == nil || !strings.Contains(err.Error(), "assignment interrupted") {
		t.Fatalf("retry admitted despite assignment failure: %v", err)
	}
	stages, err := c.st.ListAttemptStages(ctx, att.ID)
	if err != nil || len(stages) != 1 || c.task0().WaitingReason == "" {
		t.Fatalf("partial assignment state: %+v, %v", stages, err)
	}
	if _, err := c.st.DB().ExecContext(ctx, "DROP TRIGGER fail_assignment"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.st.CreateStage(ctx, sp); err != nil {
		t.Fatal(err)
	}
	if got := c.attempts(0)[0].WorkerModel; got != "m2" || c.task0().WaitingReason != "" {
		t.Fatalf("admitted with worker=%s reason=%q", got, c.task0().WaitingReason)
	}
}
