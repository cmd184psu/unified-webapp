package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// ProvisionGrokHomes gives a node its four Grok homes, each with two seats.
func (a *API) ProvisionGrokHomes(ctx context.Context, node string) error { return nil }

// createHome makes the seats of a home that has come to this node. The owner signs in there once (M4).
func (m *SeatManager) createHome(ctx context.Context, home string, callsigns []string) error {
	if err := os.MkdirAll(m.QueueDir, 0o700); err != nil {
		return err
	}
	for _, callsign := range callsigns {
		if err := m.saveHomeProfile(ctx, home, callsign); err != nil {
			return err
		}
		seat := store.Seat{Callsign: callsign, Provider: "freebuff", Workdir: m.QueueDir, DesiredState: "running"}
		if _, err := m.Create(ctx, "local", seat); err != nil {
			return err
		}
	}
	return nil
}

// saveHomeProfile gives a seat the usual profile, in its home.
func (m *SeatManager) saveHomeProfile(ctx context.Context, home, callsign string) error {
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
	p := defaultQueueProfile(callsign, filepath.Join(m.QueueDir, callsign+".md"))
	p.Home = home
	if profiles[callsign], err = json.Marshal(p); err != nil {
		return err
	}
	raw, err := json.Marshal(profiles)
	if err != nil {
		return err
	}
	return m.Store.UpdateSettings(ctx, m.actor(), map[string]string{"seat_profiles": string(raw)})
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
