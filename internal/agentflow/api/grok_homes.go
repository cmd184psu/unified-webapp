package api

import (
	"context"
	"errors"
	"fmt"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// mostGrokSeats are the letters of the seats that a Grok home can have.
var mostGrokSeats = []string{"a", "b", "c", "d", "e", "f"}

// ProvisionGrokHomes gives a node its four Grok homes, each with as many seats as the settings say. Calling it again
// brings the profiles of the seats up to date, adds the seats that are missing and removes those that are too many.
func (a *API) ProvisionGrokHomes(ctx context.Context, node string) error {
	sm := a.managedSeatManager()
	if sm == nil || sm.Store == nil {
		return fmt.Errorf("provision Grok homes: no seat manager configured")
	}
	set, err := sm.Store.GetSettings(ctx)
	if err != nil {
		return fmt.Errorf("provision Grok homes: %w", err)
	}
	a.grokHomes.Lock()
	defer a.grokHomes.Unlock()
	for _, home := range providerHomes {
		if err := sm.fitGrokHome(ctx, node, home, set.Tuned(store.TuneGrokSeats)); err != nil {
			return fmt.Errorf("provision Grok home %s: %w", home, err)
		}
	}
	return nil
}

// fitGrokHome gives one Grok home the wanted number of seats.
func (m *SeatManager) fitGrokHome(ctx context.Context, node, home string, wanted int) error {
	off, err := m.grokHomeIsOff(ctx, home)
	if err != nil {
		return err
	}
	for i, letter := range mostGrokSeats {
		callsign := "grok-" + home + "-" + letter
		_, err := m.Store.GetSeat(ctx, callsign)
		there := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		switch {
		case i < wanted && there:
			err = m.saveGrokProfile(ctx, home, callsign)
		case i < wanted:
			err = m.addGrokSeat(ctx, node, home, callsign, off)
		case there:
			err = m.dropGrokSeat(ctx, node, callsign)
		default:
			err = nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// grokHomeIsOff says that the home has seats and the owner has switched all of them off.
func (m *SeatManager) grokHomeIsOff(ctx context.Context, home string) (bool, error) {
	off := false
	for _, letter := range mostGrokSeats {
		s, err := m.Store.GetSeat(ctx, "grok-"+home+"-"+letter)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		b, err := m.Store.GetBackend(ctx, s.Backend)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return false, err
		}
		if err == nil && !b.Retired {
			return false, nil
		}
		off = true
	}
	return off, nil
}

// addGrokSeat makes a seat that is on or off like the rest of its home: one seat that is on switches the home on.
func (m *SeatManager) addGrokSeat(ctx context.Context, node, home, callsign string, off bool) error {
	if off {
		if err := m.seatHomeCreateGrokSeat(ctx, node, home, callsign, "stopped"); err != nil {
			return err
		}
		return m.Store.RetireBackend(ctx, m.actor(), "b-"+callsign)
	}
	if err := m.seatHomeCreateGrokSeat(ctx, node, home, callsign, "running"); err != nil {
		return err
	}
	return m.Store.EnableBackend(ctx, m.actor(), "b-"+callsign)
}

// dropGrokSeat removes a seat that is too many. One that is working stays until the next time.
func (m *SeatManager) dropGrokSeat(ctx context.Context, node, callsign string) error {
	if err := m.Delete(ctx, node, callsign); err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	return nil
}
