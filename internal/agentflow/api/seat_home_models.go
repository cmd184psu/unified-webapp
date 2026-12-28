package api

import (
	"context"
	"errors"
	"regexp"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// A Freebuff home has six seats (H2): four on DeepSeek with a letter, such as fb-4a, one on Beam and one on Solar.

// letteredSeat is the name of a DeepSeek seat; its first part is the name of the home's other seats.
var letteredSeat = regexp.MustCompile(`^(.*\d)[a-z]$`)

// AddModelSeats gives every Freebuff home that is used on this node its Beam and its Solar seat. Calling it again
// changes nothing.
func (a *API) AddModelSeats(ctx context.Context) error {
	seats, err := a.homeSeats(ctx)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	var errs []error
	for _, s := range seats {
		if done[s.home] || s.away != "" {
			continue
		}
		done[s.home] = true
		errs = append(errs, a.addModelSeats(ctx, s.home, seatsOf(seats, s.home)))
	}
	return errors.Join(errs...)
}

// addModelSeats adds the seats that a home does not have yet. They are on or off like its first seat, and use the
// same account.
func (a *API) addModelSeats(ctx context.Context, home string, seats []homeSeat) error {
	have := map[string]bool{}
	for _, s := range seats {
		have[s.Callsign] = true
	}
	for _, s := range seats {
		name := letteredSeat.FindStringSubmatch(s.Callsign)
		if name == nil {
			continue
		}
		for _, model := range []string{"-beam", "-solar"} {
			if have[name[1]+model] {
				continue
			}
			if err := a.addModelSeat(ctx, home, name[1]+model, s.Seat); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

func (a *API) addModelSeat(ctx context.Context, home, callsign string, like store.Seat) error {
	sm := a.managedSeatManager()
	if err := sm.saveHomeProfile(ctx, home, callsign); err != nil {
		return err
	}
	if _, err := sm.Create(ctx, like.Node, store.Seat{Callsign: callsign, Provider: "freebuff", DesiredState: like.DesiredState}); err != nil {
		return err
	}
	old, err := a.deps.Store.GetBackend(ctx, like.Backend)
	if err != nil || old.Account == "" {
		return err
	}
	b, err := a.deps.Store.GetBackend(ctx, callsign)
	if err != nil {
		return err
	}
	b.Account = old.Account
	return a.deps.Store.UpdateBackend(ctx, "system", b)
}
