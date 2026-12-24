package haproxy

import (
	"context"
	"testing"
)

// dropOnReload cancels the caller's context when HAProxy is asked to reload, and fails a reload
// that sees the cancellation, the way a killed `launchctl kickstart` does when the browser
// connection through the proxy being restarted goes away.
type dropOnReload struct {
	*fakeDriver
	drop context.CancelFunc
}

func (d *dropOnReload) Reload(ctx context.Context) error {
	d.drop()
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.fakeDriver.Reload(ctx)
}

func (d *dropOnReload) Restart(ctx context.Context) error {
	d.drop()
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.fakeDriver.Restart(ctx)
}

// An apply whose own reload drops the editor's connection must still finish, verify and report success
// instead of rolling back (or failing to roll back) a change that went in.
func TestApplySurvivesTheClientDroppingDuringReload(t *testing.T) {
	inner := newFakeDriver()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drv := &dropOnReload{fakeDriver: inner, drop: cancel}
	v := &fakeVerifier{}
	ap, models, _, _ := newTestApplier(t, drv, ApplyOptions{BackupKeep: 5, Verifier: v})
	syncLive(t, ap, inner)
	addEnabledService(t, models)

	res, err := ap.Apply(ctx)
	if err != nil || !res.Applied || res.Outcome != OutcomeApplied {
		t.Fatalf("apply after the client dropped: %+v, %v", res, err)
	}
	if v.calls != 1 {
		t.Fatalf("the new process must be verified once, verified %d times", v.calls)
	}
	cs := calls(inner)
	if firstIndex(cs, "reload") < 0 || lastPrefixIndex(cs, "write "+inner.ConfigPath()) != firstIndex(cs, "write "+inner.ConfigPath()) {
		t.Fatalf("one install and one reload expected, no rollback write: %v", cs)
	}
}

func TestServiceActionsSurviveTheClientDropping(t *testing.T) {
	for name, act := range map[string]func(*Applier, context.Context) error{
		"reload":  (*Applier).Reload,
		"restart": (*Applier).Restart,
	} {
		t.Run(name, func(t *testing.T) {
			inner := newFakeDriver()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ap, _, _, _ := newTestApplier(t, &dropOnReload{fakeDriver: inner, drop: cancel}, ApplyOptions{Verifier: &fakeVerifier{}})
			if err := act(ap, ctx); err != nil {
				t.Fatalf("%s after the client dropped: %v", name, err)
			}
		})
	}
}
