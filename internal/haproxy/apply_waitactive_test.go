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