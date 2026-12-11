package store

import (
	"testing"
	"time"
)

func TestSeatRestStoresAndClears(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Unix(1_800_000_000, 0).In(time.Local)
	for i := 0; i < 3; i++ {
		r, err := s.RestSeat(ctx, "b", "m", "refused", now)
		if err != nil {
			t.Fatal(err)
		}
		if r.Strike != i+1 {
			t.Fatalf("strike %d: got %d", i+1, r.Strike)
		}
		if r.Until == 0 {
			t.Fatal("until not set")
		}
	}
	rs, err := s.SeatRests(ctx)
	if err != nil || len(rs) != 1 || rs[0].Strike != 3 {
		t.Fatalf("rests = %+v, %v", rs, err)
	}
	// Next day starts a new streak.
	nextDay := now.Add(24 * time.Hour)
	r, err := s.RestSeat(ctx, "b", "m", "refused", nextDay)
	if err != nil || r.Strike != 1 {
		t.Fatalf("next day strike = %+v, %v", r, err)
	}
	if ok, err := s.ClearSeatRest(ctx, "b", "m"); err != nil || !ok {
		t.Fatalf("clear = %v, %v", ok, err)
	}
	if ok, _ := s.ClearSeatRest(ctx, "b", "m"); ok {
		t.Fatal("second clear found a rest")
	}
}

func TestSeatRestUntilMidnight(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	r, err := s.RestSeat(ctx, "b", "m", "refused", 3, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := time.UnixMilli(r.Until); !got.Equal(midnightLocalNext(now)) {
		t.Fatalf("until = %v, want %v", got, midnightLocalNext(now))
	}
	if r.Strike != 3 {
		t.Fatalf("strike = %d, want 3", r.Strike)
	}
}

func TestSeatRestEscalatesWithDuration(t *testing.T) {
	s, _ := openTemp(t)
	now := time.Unix(1_800_000_000, 0)
	base, max := 5 * time.Minute, 20 * time.Minute
	want := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 20 * time.Minute}
	for i, w := range want {
		r, err := s.RestSeat(ctx, "b", "m", "refused", base, max, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := time.UnixMilli(r.Until).Sub(now); got != w || r.Strike != i+1 {
			t.Fatalf("failure %d: rest %v strike %d, want %v strike %d", i+1, got, r.Strike, w, i+1)
		}
	}
}
