package haproxy

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestWaitActiveReturnsImmediately(t *testing.T) {
	drv := newFakeDriver()
	if err := waitActive(context.Background(), drv, 0, 0); err != nil {
		t.Fatalf("expected immediate success, got %v", err)
	}
}

func TestWaitActivePollsUntilActive(t *testing.T) {
	inner := newFakeDriver()
	drv := &waitActiveLoadedThenActive{fakeDriver: inner}
	if err := waitActive(context.Background(), drv, time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("expected eventual success, got %v", err)
	}
	if drv.calls != 4 {
		t.Fatalf("expected 4 Status calls, got %d", drv.calls)
	}
}

func TestWaitActiveTimeoutNamesLastDetailAndDuration(t *testing.T) {
	drv := newFakeDriver() // never active -> "fake: inactive"
	drv.Active = false
	err := waitActive(context.Background(), drv, 50*time.Millisecond, 10*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "fake: inactive") {
		t.Errorf("expected last detail in message, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "waited") {
		t.Errorf("expected waited duration in message, got %q", err.Error())
	}
}

func TestStatusVerifierUsesWaitActive(t *testing.T) {
	drv := newFakeDriver()
	drv.Active = false
	sv := statusVerifier{driver: drv, Timeout: 10 * time.Millisecond, Interval: 1 * time.Millisecond}
	if err := sv.Verify(context.Background()); err == nil {
		t.Fatal("expected timeout error")
	} else if !strings.Contains(err.Error(), "haproxy is not active") {
		t.Errorf("unexpected error: %v", err)
	}
}

// TestApplyNeverActiveRollsBackAndNamesLastDetailAndDuration is the Apply-level
// counterpart of TestWaitActiveTimeoutNamesLastDetailAndDuration: a never-active
// fake driver must make Apply roll back after the timeout, and the rollback
// message must name the last detail and the time waited.
func TestApplyNeverActiveRollsBackAndNamesLastDetailAndDuration(t *testing.T) {
	drv := newFakeDriver()
	drv.Active = false
	ap, models, _, _ := newTestApplier(t, drv, ApplyOptions{
		BackupKeep: 5,
		Verifier:   statusVerifier{driver: drv, Timeout: 50 * time.Millisecond, Interval: 10 * time.Millisecond},
	})
	syncLive(t, ap, drv)
	addEnabledService(t, models)

	start := time.Now()
	res, err := ap.Apply(context.Background())
	if err != nil {
		t.Fatalf("a cleanly rolled-back apply must return a nil error, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("apply took too long: %v", time.Since(start))
	}
	if !res.RolledBack || res.Outcome != OutcomeRolledBack {
		t.Fatalf("expected RolledBack=true/OutcomeRolledBack, got %+v", res)
	}
	if !strings.Contains(res.Message, "fake: inactive") {
		t.Errorf("expected last detail in rollback message, got %q", res.Message)
	}
	if !strings.Contains(res.Message, "waited") {
		t.Errorf("expected waited duration in rollback message, got %q", res.Message)
	}
}
