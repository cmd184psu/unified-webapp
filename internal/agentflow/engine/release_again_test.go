package engine

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
	"cmd184psu/unified-webapp/internal/taskmaster/golane"
)

// failsFirstRelease finds a fault in the first release it checks and none after that.
type failsFirstRelease struct {
	testReleaseExecutor
	checked *atomic.Int64
}

func (x failsFirstRelease) Execute(ctx context.Context, rc golane.RunContext, st model.Stage, p StagePayload) (StageResult, error) {
	if isReleaseVerify(st) && x.checked.Add(1) == 1 {
		return releaseVerificationResult(verify.VerifyReport{Checks: []verify.Check{{Name: "make pages", Details: []string{"FAIL colors.js"}}}})
	}
	return x.testReleaseExecutor.Execute(ctx, rc, st, p)
}

// The owner reads what fails, and can have it checked again when the cause is gone.
func TestWorkThatIsHeldBackIsCheckedAgain(t *testing.T) {
	ctx := context.Background()
	c := releasedRun(t)
	c.eng.deps.Verify = failsFirstRelease{testReleaseExecutor{eng: c.eng}, &atomic.Int64{}}
	if err := c.eng.CheckReleaseAgain(ctx, "owner", c.effort); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("work that nothing holds back was checked again: %v", err)
	}
	c.run()
	var message string
	waitFor(t, "the notice", func() bool {
		needs, err := c.eng.OwnerNeeds(ctx)
		if err != nil || len(needs) != 1 || needs[0].Kind != NeedRelease {
			return false
		}
		message = needs[0].Message
		return true
	})
	if !strings.Contains(message, "make pages FAIL colors.js") || strings.Contains(message, "stage") {
		t.Errorf("the notice does not say what fails: %q", message)
	}
	if err := c.eng.CheckReleaseAgain(ctx, "owner", c.effort); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the release", func() bool {
		r, err := c.eng.ReleaseStatus(ctx, c.effort)
		return err == nil && r != nil && r.State == "merged"
	})
	if needs, err := c.eng.OwnerNeeds(ctx); err != nil || len(needs) != 0 {
		t.Errorf("released work still needs the owner: %v, %v", needs, err)
	}
}

func TestTheNoticeSaysWhyNothingWasReleased(t *testing.T) {
	noChecks := mergeReport{Report: &verify.VerifyReport{Checks: []verify.Check{{Name: releaseNotChecked, Details: []string{"there are no checks to run"}}}}}
	gaps := schema.AcceptanceOut{Verdict: "gaps", Gaps: []schema.Gap{{Requirement: "R1", Problem: "the page does the sums itself"}}}
	for want, got := range map[string]string{
		"could not run. there are no checks to run": releaseFault(model.Stage{}, noChecks),
		"could not run. the disk is full":           releaseFault(model.Stage{RawOutput: "the disk is full"}, mergeReport{}),
		"R1: the page does the sums itself":         finalCheckFault(model.Stage{}, gaps),
		"no usable answer. hello":                   finalCheckFault(model.Stage{RawOutput: "hello"}, schema.AcceptanceOut{}),
	} {
		if !strings.Contains(got, want) || !strings.HasPrefix(got, notReleased) {
			t.Errorf("%q does not say %q", got, want)
		}
	}
}
