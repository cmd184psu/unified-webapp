package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Rename gives a stopped seat on this node a new callsign. The seat's backend, model, session,
// profile entry and role-list entries follow (store.RenameSeat). Its login stays: the seat's
// home is named for its callsign, so the profile pins the old name as its home, unless the
// profile already names one. The profile's session and queue file follow the new name, and the
// queue file is moved on disk. The seat is left stopped; the caller starts it.
func (m *SeatManager) Rename(ctx context.Context, node, from, to string) (ManagedSeat, error) {
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	if m.nodeDefault(node) != "local" {
		return ManagedSeat{}, store.Invalid("node", "a seat is renamed on its own node; rename works on the local node only")
	}
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	s, err := m.Store.GetSeat(ctx, from)
	if err != nil {
		return ManagedSeat{}, err
	}
	mx, _ := m.mux(ctx)
	live := false
	if mx != nil && strings.TrimSpace(s.Session) != "" {
		live, _ = mx.Has(ctx, s.Session)
	}
	if s.DesiredState == "running" || live {
		return ManagedSeat{}, fmt.Errorf("seat %q is running: stop the seat first: %w", from, store.ErrConflict)
	}
	oldHome := m.homeFor(ctx, from)
	oldQueue := m.profileFor(ctx, s.Profile).QueueFile
	var queueFrom, queueTo string
	if s.Profile == from && oldQueue != "" && filepath.Base(oldQueue) == from+".md" {
		queueFrom, queueTo = oldQueue, filepath.Join(filepath.Dir(oldQueue), to+".md")
		if _, err := os.Stat(queueTo); err == nil {
			return ManagedSeat{}, fmt.Errorf("queue file %s already exists: %w", queueTo, store.ErrConflict)
		}
	}
	edit := func(p map[string]any) {
		if h, _ := p["home"].(string); strings.TrimSpace(h) == "" {
			p["home"] = oldHome
		}
		if sess, _ := p["tmux_session"].(string); sess != "" && sess == s.Session {
			p["tmux_session"] = to
		}
		if queueTo != "" {
			if q, _ := p["queue_file"].(string); q == queueFrom {
				p["queue_file"] = queueTo
			}
		}
	}
	if err := m.Store.RenameSeat(ctx, m.actor(), from, to, edit); err != nil {
		return ManagedSeat{}, err
	}
	if queueFrom != "" {
		if err := os.Rename(queueFrom, queueTo); err != nil && !os.IsNotExist(err) {
			return ManagedSeat{}, fmt.Errorf("seat renamed, but its queue file %s could not move to %s: %w", queueFrom, queueTo, err)
		}
	}
	if m.SyncLanes != nil {
		_ = m.SyncLanes(ctx)
	}
	got, err := m.Store.GetSeat(ctx, to)
	if err != nil {
		return ManagedSeat{}, err
	}
	return m.seatState(ctx, got, mx), nil
}

// renameManagedSeat is POST /api/seats/managed/{callsign}/rename with {"to": "<new callsign>"}.
func (a *API) renameManagedSeat(w http.ResponseWriter, r *http.Request) {
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, fmt.Errorf("no seat manager configured"))
		return
	}
	var body struct {
		To   string `json:"to"`
		Node string `json:"node"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if strings.TrimSpace(body.To) == "" {
		writeErr(w, store.Invalid("to", "the new callsign is required"))
		return
	}
	node := strings.TrimSpace(body.Node)
	if node == "" {
		node = strings.TrimSpace(r.URL.Query().Get("node"))
	}
	got, err := sm.Rename(r.Context(), node, r.PathValue("callsign"), body.To)
	if err != nil {
		writeErr(w, err)
		return
	}
	a.emit("seat.rename", map[string]any{"from": r.PathValue("callsign"), "to": got.Callsign})
	writeJSON(w, http.StatusOK, got)
}
