package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
)

// ClusterSelf reads the list of homes and when this node did its last round, the zero time for never.
func (s *Store) ClusterSelf(ctx context.Context) ([]cluster.Home, time.Time, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name,node,changed,now,forced,holder,given,pinned FROM cluster_homes ORDER BY name")
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	homes := []cluster.Home{}
	for rows.Next() {
		var h cluster.Home
		if err := rows.Scan(&h.Name, &h.Node, &h.Changed, &h.Now, &h.Forced, &h.Holder, &h.Given, &h.Pinned); err != nil {
			return nil, time.Time{}, err
		}
		homes = append(homes, h)
	}
	if err := rows.Err(); err != nil {
		return nil, time.Time{}, err
	}
	var at int64
	err = s.db.QueryRowContext(ctx, "SELECT at FROM cluster_round").Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return homes, time.Time{}, nil
	}
	return homes, time.UnixMilli(at), err
}

// SaveClusterSelf keeps the list of homes after a round.
func (s *Store) SaveClusterSelf(ctx context.Context, self cluster.Self, at time.Time) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM cluster_homes"); err != nil {
			return err
		}
		for _, h := range self.Homes {
			if _, err := tx.ExecContext(ctx, "INSERT INTO cluster_homes(name,node,changed,now,forced,holder,given,pinned) VALUES(?,?,?,?,?,?,?,?)",
				h.Name, h.Node, h.Changed, h.Now, h.Forced, h.Holder, h.Given, h.Pinned); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO cluster_round(one,at) VALUES(1,?) ON CONFLICT(one) DO UPDATE SET at=excluded.at", at.UnixMilli())
		return err
	})
}

// SaveClusterReport keeps what a paired node said about itself. It may call itself otherwise than it is
// called here.
func (s *Store) SaveClusterReport(ctx context.Context, peer string, said cluster.Node, at time.Time) error {
	raw, err := json.Marshal(said)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE peers SET report_json=?, reported=? WHERE name=?", string(raw), at.UnixMilli(), peer)
	return err
}

// ClusterNodes are the paired nodes as last heard, those the owner has switched off included. One that has not
// reported yet was heard when it was paired, and works in no home.
func (s *Store) ClusterNodes(ctx context.Context) ([]cluster.Node, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT name,paired_at,report_json,reported FROM peers ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []cluster.Node{}
	for rows.Next() {
		var name, raw string
		var paired, reported int64
		if err := rows.Scan(&name, &paired, &raw, &reported); err != nil {
			return nil, err
		}
		n := cluster.Node{Name: name, Heard: time.Unix(paired, 0)}
		if reported > 0 {
			if err := json.Unmarshal([]byte(raw), &n); err != nil {
				return nil, err
			}
			n.Heard = time.UnixMilli(reported)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// ChecksElsewhere is how many checks the other nodes that answer run at once for this one.
func (s *Store) ChecksElsewhere(ctx context.Context, now time.Time) (int, error) {
	set, err := s.GetSettings(ctx)
	if err != nil || !set.PeersEnabled {
		return 0, err
	}
	nodes, err := s.ClusterNodes(ctx)
	if err != nil {
		return 0, err
	}
	sum := 0
	for _, n := range nodes {
		if !n.Draining && now.Sub(n.Heard) <= set.ClusterWaits.Silence {
			sum += n.Checks
		}
	}
	return sum, nil
}

// ClusterReported says whether a paired node has ever reported.
func (s *Store) ClusterReported(ctx context.Context, peer string) (bool, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, "SELECT reported FROM peers WHERE name=?", peer).Scan(&at)
	return at > 0, err
}

// ClusterNodeName is what a paired node calls itself; until it has reported, the name it has here.
func (s *Store) ClusterNodeName(ctx context.Context, peer string) (string, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, "SELECT report_json FROM peers WHERE name=?", peer).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // a node that was removed is still called by its name
		return "", err
	}
	n := cluster.Node{Name: peer}
	if raw == "" {
		return n.Name, nil
	}
	err = json.Unmarshal([]byte(raw), &n)
	return n.Name, err
}

// LentTo counts the builds that a paired node is working on for this one.
func (s *Store) LentTo(ctx context.Context, peer string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM efforts WHERE execution_peer=? AND status NOT IN ('complete','abandoned') AND NOT "+goneHome, peer).Scan(&n)
	return n, err
}

// SeatState is why a seat of a home that belongs on another node is not used here.
type SeatState string

const (
	SeatLeaving SeatState = "leaving" // its last job may still be running
	SeatAway    SeatState = "away"    // it is closed
)

// SeatLeaves marks a seat whose home belongs on another node, and remembers whether it was switched on.
// A seat that is marked already keeps its mark.
func (s *Store) SeatLeaves(ctx context.Context, backend string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO cluster_away(backend,state,was_on)
		SELECT name,'leaving',1-retired FROM backends WHERE name=? ON CONFLICT(backend) DO NOTHING`, backend)
	return err
}

// SeatIsAway says that a leaving seat is closed.
func (s *Store) SeatIsAway(ctx context.Context, backend string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE cluster_away SET state='away' WHERE backend=?", backend)
	return err
}

// DropAdoptedSeat removes a second seat of a backend, and the mark that kept the backend away with the wrong home.
func (s *Store) DropAdoptedSeat(ctx context.Context, actor string, seat Seat) error {
	if err := s.DeleteSeat(ctx, actor, seat.Callsign); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM cluster_away WHERE backend=?", seat.Backend)
	return err
}

// SeatWasOn follows the switch of a seat that is away, so that it comes back as it is there: one that is on opens its
// terminal, also when it was stopped here before.
func (s *Store) SeatWasOn(ctx context.Context, backend string, on bool) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE cluster_away SET was_on=? WHERE backend=? AND state='away'", on, backend); err != nil || !on {
		return err
	}
	return s.SeatRuns(ctx, backend)
}

// SeatRuns has the terminal of a seat opened, and kept open, when its home is switched on here.
func (s *Store) SeatRuns(ctx context.Context, backend string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE seats SET desired_state='running' WHERE backend=? AND desired_state<>'running'", backend)
	return err
}

// SeatReturns takes the mark away and switches the seat on again if it was on when it left.
func (s *Store) SeatReturns(ctx context.Context, backend string) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE backends SET retired=0, updated=?
			WHERE name IN (SELECT backend FROM cluster_away WHERE backend=? AND was_on=1)`, time.Now().UnixMilli(), backend); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM cluster_away WHERE backend=?", backend)
		return err
	})
}

// SeatsAway are the marked seats by backend.
func (s *Store) SeatsAway(ctx context.Context) (map[string]SeatState, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT backend,state FROM cluster_away")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]SeatState{}
	for rows.Next() {
		var backend string
		var state SeatState
		if err := rows.Scan(&backend, &state); err != nil {
			return nil, err
		}
		out[backend] = state
	}
	return out, rows.Err()
}

// refuseAway keeps a seat switched off while its home belongs on another node.
func refuseAway(ctx context.Context, q querier, backend string) error {
	var n int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM cluster_away WHERE backend=?", backend).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return Invalid("retired", backend+" cannot be switched on here: its home is on another node")
	}
	return nil
}
