package engine

import (
	"slices"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

func TestV01RetryAvoidsEveryFailedBackend(t *testing.T) {
	st := func(role, backend, outcome string) model.Stage {
		return model.Stage{Role: role, Backend: backend, Outcome: outcome}
	}
	stages := []model.Stage{
		st("worker", "one", OutcomeInfraTimeout),
		st("worker", "cancelled", OutcomeInfraCancel),
		st("reviewer", "other-role", OutcomeInfraCrash),
		st("worker", "passed", OutcomePass),
		st("worker", "two", OutcomeInfraCrash),
		st("worker", "one", OutcomeInfraCrash),
	}
	got := failedBackends(stages, st("worker", "two", OutcomeInfraCrash))
	if want := []string{"two", "one"}; !slices.Equal(got, want) {
		t.Fatalf("avoid %v, want %v", got, want)
	}
	// The backend of a cancelled last stage is still avoided, so an idle seat that was
	// cancelled is not handed the retry.
	got = failedBackends(stages, st("worker", "cancelled", OutcomeInfraCancel))
	if want := []string{"cancelled", "one", "two"}; !slices.Equal(got, want) {
		t.Fatalf("after a cancel avoid %v, want %v", got, want)
	}
}
