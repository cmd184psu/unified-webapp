package api

import (
	"context"
	"testing"
)

func TestEveryFreebuffHomeGetsABeamAndASolarSeat(t *testing.T) {
	f := homesFlow(t)
	ctx := context.Background()
	for range 2 {
		if err := f.api.AddModelSeats(ctx); err != nil {
			t.Fatal(err)
		}
	}
	like, err := f.st.GetSeat(ctx, "fb-1a")
	if err != nil {
		t.Fatal(err)
	}
	for name, model := range map[string]string{"fb-1-beam": "Beam 1.0", "fb-1-solar": "Solar Pro 4"} {
		s, err := f.st.GetSeat(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if home := f.api.managedSeatManager().homeFor(ctx, name); home != "home-1" || s.DesiredState != like.DesiredState {
			t.Errorf("%s is %s in %q, want %s in home-1", name, s.DesiredState, home, like.DesiredState)
		}
		view, err := f.api.homes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := modelOfSeat(view, name); got != model {
			t.Errorf("the page shows %s on %q, want %q", name, got, model)
		}
	}
}

func modelOfSeat(view HomesView, callsign string) string {
	for _, h := range view.Homes {
		for _, s := range h.Seats {
			if s.Callsign == callsign {
				return s.Model
			}
		}
	}
	return ""
}
