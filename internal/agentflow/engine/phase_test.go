package engine

import (
	"context"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func turnsWantRunPhaseBuilding(t *testing.T, f *turnsFix, effort int64) {
	t.Helper()
	ctx := context.Background()
	ef, err := f.st.GetEffort(ctx, effort)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.eng.runPhase(ctx, ef)
	if err != nil {
		t.Fatal(err)
	}
	if got != PhaseBuilding {
		t.Errorf("runPhase(%d) = %q, want %q: both builds run beside each other", effort, got, PhaseBuilding)
	}
}

// Two builds that run beside each other are both shown as building, not only the first one.
func TestRunPhaseShowsEachBuildBesideAnotherAsBuilding(t *testing.T) {
	f := newTurnsFix(t)
	first := f.addEffort(t, "First", turnsFRD("R1", "a.txt holds a greeting"))
	second := f.addEffort(t, "Second", turnsFRD("R1", "b.txt holds a greeting"))
	workFirst := f.scriptHeldBuild(first, writeAt("a.txt", "work a\n"))
	workSecond := f.scriptHeldBuild(second, writeAt("b.txt", "work b\n"))
	f.scriptPlan(first, turnsPlan("R1", "a.txt"))
	f.scriptPlan(second, turnsPlan("R1", "b.txt"))
	f.turnsStart(t)
	f.planEffort(t, first)
	workFirst.wait(t, "the first build to start")
	f.planEffort(t, second)
	turnsRequireInFront(t, f, second, first)
	workSecond.wait(t, "the second build to start beside the first")
	turnsWantRunPhaseBuilding(t, f, first)
	turnsWantRunPhaseBuilding(t, f, second)
	workFirst.open()
	workSecond.open()
	f.waitStatusOf(t, first, model.EffortComplete)
	f.waitStatusOf(t, second, model.EffortComplete)
}
