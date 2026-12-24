package engine

import (
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// A check that only waited (for an account, a seat or a restart) was not tried in vain: it is not given up.
func TestWaitingIsNoFailedRun(t *testing.T) {
	waits := []string{OutcomeInfraRateLimit, OutcomeInfraUsageTapped, OutcomeInfraCredential, OutcomeInfraSeatBusy, OutcomeInfraSeatInUse, OutcomeInfraCancel, OutcomeInfraLost, OutcomeInfraRerouted}
	var stages []model.Stage
	for _, o := range waits {
		stages = append(stages, model.Stage{Outcome: o})
	}
	if n := infraRun(stages); n != 0 {
		t.Errorf("failed runs = %d, want 0", n)
	}
	if n := infraRun(append(stages, model.Stage{Outcome: OutcomeInfraCrash}, model.Stage{Outcome: OutcomeInfraTimeout})); n != 2 {
		t.Errorf("failed runs = %d, want 2", n)
	}
}
