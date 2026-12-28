package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ProvisionGrokHomes gives a node its four Grok homes, each with two seats. Calling it again only brings the profiles of
// the seats up to date.
func (a *API) ProvisionGrokHomes(ctx context.Context, node string) error {
	sm := a.managedSeatManager()
	if sm == nil || sm.Store == nil {
		return fmt.Errorf("provision Grok homes: no seat manager configured")
	}
	for _, home := range providerHomes {
		for _, side := range []string{"a", "b"} {
			callsign := "grok-" + home + "-" + side
			if _, err := sm.Store.GetSeat(ctx, callsign); err == nil {
				if err := sm.saveGrokProfile(ctx, home, callsign); err != nil {
					return err
				}
				continue
			} else if !errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("provision Grok home %s: %w", home, err)
			}
			if err := sm.seatHomeCreateGrokSeat(ctx, node, home, callsign); err != nil {
				return err
			}
		}
	}
	return nil
}

// saveGrokProfile gives a Grok seat the built-in profile, in its home.
func (m *SeatManager) saveGrokProfile(ctx context.Context, home, callsign string) error {
	p := seat.Grok()
	p.Home = home
	p.TmuxSession = callsign
	p.QueueFile = filepath.Join(m.QueueDir, callsign+".md")
	if err := m.seatHomeSaveProfile(ctx, callsign, p); err != nil {
		return fmt.Errorf("provision Grok home %s: save profile %s: %w", home, callsign, err)
	}
	return nil
}

// seatHomeCreateGrokSeat creates one Grok seat, its profile and its backend. The seat runs as a
// queue seat in the callsign session of its home, like the Freebuff homes.
func (m *SeatManager) seatHomeCreateGrokSeat(ctx context.Context, node, home, callsign string) error {
	if err := m.saveGrokProfile(ctx, home, callsign); err != nil {
		return err
	}
	s := store.Seat{
		Callsign:     callsign,
		Node:         node,
		Provider:     "grok",
		Command:      []string{"grok"},
		Backend:      "b-" + callsign,
		Profile:      callsign,
		DesiredState: "running",
	}
	if _, err := m.Create(ctx, node, s); err != nil {
		return fmt.Errorf("provision Grok home %s: create seat %s: %w", home, callsign, err)
	}
	return nil
}

// createHome makes the seats of a home that has come to this node. The owner signs in there once (M4).
func (m *SeatManager) createHome(ctx context.Context, home string, callsigns []string) error {
	if err := os.MkdirAll(m.QueueDir, 0o700); err != nil {
		return err
	}
	for _, callsign := range callsigns {
		if err := m.saveHomeProfile(ctx, home, callsign); err != nil {
			return err
		}
		seat := store.Seat{Callsign: callsign, Provider: "freebuff", DesiredState: "running"}
		if _, err := m.Create(ctx, "local", seat); err != nil {
			return err
		}
	}
	return nil
}

// saveHomeProfile gives a seat the usual profile, in its home.
func (m *SeatManager) saveHomeProfile(ctx context.Context, home, callsign string) error {
	p := defaultQueueProfile(callsign, filepath.Join(m.QueueDir, callsign+".md"))
	p.Home = home
	return m.seatHomeSaveProfile(ctx, callsign, p)
}

// seatHomeSaveProfile writes a seat's profile under its callsign, unless it is there already.
func (m *SeatManager) seatHomeSaveProfile(ctx context.Context, callsign string, p seat.Profile) error {
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	profiles := map[string]json.RawMessage{}
	if strings.TrimSpace(set.SeatProfiles) != "" {
		if err := json.Unmarshal([]byte(set.SeatProfiles), &profiles); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if bytes.Equal(profiles[callsign], raw) {
		return nil
	}
	profiles[callsign] = raw
	all, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	return m.Store.UpdateSettings(ctx, m.actor(), map[string]string{"seat_profiles": string(all)})
}

// closeTerminal ends a seat's terminal, if it has one.
func (m *SeatManager) closeTerminal(ctx context.Context, s store.Seat) error {
	if strings.TrimSpace(s.Session) == "" {
		return nil
	}
	mx, err := m.mux(ctx)
	if err != nil {
		return err
	}
	return mx.Kill(ctx, s.Session)
}

// homeIsAway says whether a seat may not be opened because its home is on another node.
func (m *SeatManager) homeIsAway(ctx context.Context, s store.Seat) bool {
	away, err := m.Store.SeatsAway(ctx)
	return err != nil || away[s.Backend] != ""
}
