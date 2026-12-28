package api

import (
	"context"
	"errors"
)

// seatedBackends are the backends that a seat works for. Of two seats with one backend the adopted one goes: AF once
// took the backends of Grok seats for Freebuff seats without a record, and put them in the Freebuff homes.
func (m *SeatManager) seatedBackends(ctx context.Context) (map[string]bool, error) {
	seats, err := m.Store.ListSeats(ctx)
	if err != nil {
		return nil, err
	}
	users := map[string]int{}
	for _, s := range seats {
		users[s.Backend]++
	}
	seated := map[string]bool{}
	var errs []error
	for _, s := range seats {
		seated[s.Backend] = true
		if users[s.Backend] > 1 && s.Callsign == s.Backend {
			errs = append(errs, m.Store.DropAdoptedSeat(ctx, m.actor(), s))
		}
	}
	return seated, errors.Join(errs...)
}
