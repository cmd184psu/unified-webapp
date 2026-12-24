package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// A role is given to models, and to the seats of Freebuff as one pool. The owner never names a single seat
// or key (R2, R4): AF finds out which backends serve what was named each time it reads the configuration, so
// a new key counts at once and a home that is switched off drops out.

// SeatPool stands for every seat AF may use.
const SeatPool = "seat pool"

const (
	roleSourcesKey = "role_sources"
	seatAPIType    = "freebuff_seat"
)

// parseRoleSources reads what each role was given to, first choice first.
func parseRoleSources(v string) (map[string][]string, error) {
	out := map[string][]string{}
	if v == "" {
		return out, nil
	}
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil, Invalid(roleSourcesKey, "must be a JSON object of lists by role")
	}
	return out, nil
}

// SetRoleSources gives a role to the models named, or to SeatPool, first choice first.
func (s *Store) SetRoleSources(ctx context.Context, actor, role string, sources []string) error {
	if !validRole(role) {
		return Invalid("role", "unknown role")
	}
	if len(sources) == 0 {
		return Invalid("sources", "must not be empty")
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
	for i, source := range sources {
		if slices.Contains(sources[:i], source) {
			return Invalid("sources", fmt.Sprintf("%s is listed twice", source))
		}
		if len(snap.Serving(source)) == 0 {
			return Invalid("sources", fmt.Sprintf("no provider that is switched on serves %s", source))
		}
	}
	next := map[string][]string{role: sources}
	for other, list := range snap.Settings.RoleSources {
		if other != role {
			next[other] = list
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return s.UpdateSettings(ctx, actor, map[string]string{roleSourcesKey: string(raw)})
}

// dropRoleSources lets a list of backends that was set by hand stand.
func dropRoleSources(ctx context.Context, tx *sql.Tx, role string) error {
	m, err := readKV(ctx, tx, `SELECT key, value FROM settings`)
	if err != nil {
		return err
	}
	all, err := parseRoleSources(m[roleSourcesKey])
	if err != nil || all[role] == nil {
		return err
	}
	delete(all, role)
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, string(raw), roleSourcesKey)
	return err
}

// RoleSources is what a role is given to. For a role that still has a list of backends it is read from that.
func (sn Snapshot) RoleSources(role string) []string {
	if sources := sn.Settings.RoleSources[role]; len(sources) > 0 {
		return sources
	}
	var out []string
	for _, c := range sn.CandidatesFor(role, "") {
		source := c.Model
		if sn.IsSeat(c.Backend) {
			source = SeatPool
		}
		if !slices.Contains(out, source) {
			out = append(out, source)
		}
	}
	return out
}

// IsSeat says a backend is a terminal seat.
func (sn Snapshot) IsSeat(backend string) bool {
	for _, b := range sn.Backends {
		if b.Name == backend {
			return b.APIType == seatAPIType
		}
	}
	return false
}

// Serving lists the backends that can do work for a source, in the order AF asks them. A paid one is never
// chosen this way (R18).
func (sn Snapshot) Serving(source string) []CandidateRef {
	if source == SeatPool {
		return sn.poolSeats()
	}
	var out []CandidateRef
	for _, b := range sn.Backends {
		if b.Retired || b.Paid || b.APIType == seatAPIType {
			continue
		}
		for _, m := range b.Models {
			if m.Model == source && !m.Paid && m.Tools != "no" {
				out = append(out, CandidateRef{Backend: b.Name, Model: m.Model})
			}
		}
	}
	return out
}

// poolSeats are the running seats of the homes that are switched on: the first seat of every home, then the
// second of every home, so that no account carries the work alone.
func (sn Snapshot) poolSeats() []CandidateRef {
	live := map[string]Backend{}
	for _, b := range sn.Backends {
		if !b.Retired && len(b.Models) > 0 {
			live[b.Name] = b
		}
	}
	homes := seatHomes(sn.Settings.SeatProfiles)
	var names []string
	byHome := map[string][]CandidateRef{}
	for _, seat := range sn.Seats {
		b, ok := live[seat.Backend]
		if !ok || seat.DesiredState != "running" {
			continue
		}
		home := homes[seat.Profile]
		if home == "" {
			home = seat.Callsign
		}
		if byHome[home] == nil {
			names = append(names, home)
		}
		byHome[home] = append(byHome[home], CandidateRef{Backend: b.Name, Model: b.Models[0].Model})
	}
	slices.Sort(names)
	return oneFromEach(names, byHome)
}

func oneFromEach(names []string, lists map[string][]CandidateRef) []CandidateRef {
	var out []CandidateRef
	for i := 0; ; i++ {
		before := len(out)
		for _, name := range names {
			if i < len(lists[name]) {
				out = append(out, lists[name][i])
			}
		}
		if len(out) == before {
			return out
		}
	}
}

// seatHomes is the home of each seat profile.
func seatHomes(profiles string) map[string]string {
	var byName map[string]struct {
		Home string `json:"home"`
	}
	out := map[string]string{}
	if json.Unmarshal([]byte(profiles), &byName) != nil {
		return out
	}
	for name, p := range byName {
		out[name] = strings.TrimSpace(p.Home)
	}
	return out
}

// applyRoleSources puts the backends that serve a role's sources in place of its stored list.
func (sn *Snapshot) applyRoleSources() {
	for role, sources := range sn.Settings.RoleSources {
		sn.Candidates = slices.DeleteFunc(sn.Candidates, globalFor(role).matches)
		position := 0
		for _, source := range sources {
			for _, ref := range sn.Serving(source) {
				sn.Candidates = append(sn.Candidates, Candidate{Scope: "global", Role: role, Position: position, Backend: ref.Backend, Model: ref.Model})
				position++
			}
		}
	}
}

// globalFor names a role, to find its entries that hold for every project.
type globalFor string

func (r globalFor) matches(c Candidate) bool { return c.Scope == "global" && c.Role == string(r) }
