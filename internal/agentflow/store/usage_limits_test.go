package store

import (
	"testing"
	"time"
)

// R22: one open note per account; hearing it again only updates the reset, and coming back closes the note
// and ends the rest of every model of the account.
func TestUsageLimits(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", Backend{Name: "claude", APIType: "claude", Slots: 1, Models: []BackendModel{{Model: "a"}, {Model: "b"}}}); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Truncate(time.Millisecond)
	if err := s.NoteUsedUp(ctx, UsageLimit{Backend: "claude", Model: "a", Said: "limit"}, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteUsedUp(ctx, UsageLimit{Backend: "claude", Model: "b", Said: "again", Resets: t0.Add(time.Hour).UnixMilli()}, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	open, err := s.OpenUsageLimits(ctx)
	if err != nil || len(open) != 1 {
		t.Fatalf("open = %+v (%v), want one", open, err)
	}
	l := open[0]
	if l.Said != "limit" || l.UsedUp != t0.UnixMilli() || l.Resets != t0.Add(time.Hour).UnixMilli() || l.Checked != t0.Add(time.Minute).UnixMilli() {
		t.Errorf("open note = %+v", l)
	}
	if err := s.RestBackendUntil(ctx, "claude", RestUsedUp, t0.Add(time.Hour), t0); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false} {
		if was, err := s.EndUsageLimit(ctx, "claude", t0.Add(30*time.Minute)); err != nil || was != want {
			t.Errorf("end %d = %v (%v), want %v", i, was, err, want)
		}
	}
	if rests, err := s.ModelRests(ctx); err != nil || len(rests) != 0 {
		t.Errorf("rests = %+v (%v)", rests, err)
	}
	all, err := s.UsageLimits(ctx, "claude")
	if err != nil || len(all) != 1 || all[0].Back != t0.Add(30*time.Minute).UnixMilli() {
		t.Errorf("notes = %+v (%v)", all, err)
	}
}
