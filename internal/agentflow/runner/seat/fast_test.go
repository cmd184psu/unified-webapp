package seat

import (
	"context"
	"strings"
	"testing"
)

// startsJobOn runs one job on a seat that shows the model named by shows, and gives the banner it has when
// the job is handed over.
func startsJobOn(t *testing.T, shows string, fast bool) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, fm := menuSeat(t)
	prof := a.Profiles(ctx)["q"]
	prof.Fast = shows == "Fast"
	if _, err := EnsureModel(ctx, fm, ownerSession, prof, "deepseek"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fm.Banner(), "Flash "+shows) {
		t.Fatalf("the seat shows %q, want %s to begin with", fm.Banner(), shows)
	}
	prof.Fast = fast
	a.Profiles = func(context.Context) map[string]Profile { return map[string]Profile{"q": prof} }
	fm.inputs = nil
	req := queueReq(t, "worker")
	req.Family = "deepseek"
	ch := runAsync(a, ctx, req)
	waitFor(t, "the job's opening line", func() bool { return strings.Contains(strings.Join(fm.Inputs(), "|"), "TASK-") })
	cancel()
	get(t, ch)
	return fm.Banner()
}

// The owner chooses for a home whether its seats work on the fast model or on the one that costs less.
func TestAJobRunsOnTheModelItsHomeIsSetTo(t *testing.T) {
	if got := startsJobOn(t, "Fast", false); !strings.Contains(got, "DeepSeek V4.1 Flash Efficient") {
		t.Errorf("a home that is not fast works on %q", got)
	}
	if got := startsJobOn(t, "Efficient", true); !strings.Contains(got, "DeepSeek V4.1 Flash Fast") {
		t.Errorf("a fast home works on %q", got)
	}
}

// Both are the same family, so a seat on either is known for what it is.
func TestTheFastAndTheCheapModelAreOneFamily(t *testing.T) {
	for _, entry := range []string{"DeepSeek V4.1 Flash Efficient", "DeepSeek V4.1 Flash Fast"} {
		if got := ApprovedFamily(Freebuff(), entry+" · /work · /model to change"); got != "deepseek" {
			t.Errorf("%s is of the family %q", entry, got)
		}
	}
}

// A model that has no fast form is the same for every home.
func TestAModelWithoutAFastFormStaysTheSame(t *testing.T) {
	prof := Freebuff()
	prof.Fast = true
	if got, ok := approvedModelEntry(prof, "beam"); !ok || got != "Beam 1.0" {
		t.Errorf("Beam on a fast home = %q, %v", got, ok)
	}
}
