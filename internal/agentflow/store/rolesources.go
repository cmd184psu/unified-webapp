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

// PaidSuffix marks a model that costs money. It is a choice of its own: a model's plain name never leads to a
// provider that has to be paid (R18).
const PaidSuffix = " (paid)"

const (
	roleSourcesKey = "role_sources"
	// projectSourcesPrefix and a project's name is the key of what that project chose for itself.
	projectSourcesPrefix = "project_role_sources:"
	seatAPIType          = "freebuff_seat"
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
	if len(sources) == 0 {
		return Invalid("sources", "must not be empty")
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
	if err := snap.checkSources(role, sources); err != nil {
		return err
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

// checkSources refuses a list that names something twice, or that no provider serves.
func (sn Snapshot) checkSources(role string, sources []string) error {
	if !validRole(role) {
		return Invalid("role", "unknown role")
	}
	for i, source := range sources {
		if slices.Contains(sources[:i], source) {
			return Invalid("sources", fmt.Sprintf("%s is listed twice", source))
		}
		if len(sn.Serving(source)) == 0 {
			return Invalid("sources", fmt.Sprintf("no provider that is switched on serves %s", source))
		}
	}
	return nil
}

// SetProjectRoleSources gives a role to other models in one project. Without sources the project goes back to
// the general choice.
func (s *Store) SetProjectRoleSources(ctx context.Context, actor, slug, role string, sources []string) error {
	snap, err := s.Snapshot(ctx)
	if err != nil {
		return err
	}
	if err := snap.checkSources(role, sources); err != nil {
		return err
	}
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := requireProject(ctx, tx, slug); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM role_candidates WHERE scope = 'project' AND project_id = ? AND role = ?`, slug, role); err != nil {
			return err
		}
		if err := writeSources(ctx, tx, projectSourcesPrefix+slug, role, sources); err != nil {
			return err
		}
		_, err := AppendEvent(tx, actor, "role_sources.set", "project", slug, map[string]any{"role": role, "sources": sources})
		return err
	})
}

// dropRoleSources lets a list of backends that was set by hand stand.
func dropRoleSources(ctx context.Context, tx *sql.Tx, scope, slug, role string) error {
	key := roleSourcesKey
	if scope == "project" {
		key = projectSourcesPrefix + slug
	}
	return writeSources(ctx, tx, key, role, nil)
}

// writeSources changes what one role is given to in the setting key; without sources the role is taken out.
func writeSources(ctx context.Context, tx *sql.Tx, key, role string, sources []string) error {
	m, err := readKV(ctx, tx, `SELECT key, value FROM settings WHERE key = ?`, key)
	if err != nil {
		return err
	}
	all, err := parseRoleSources(m[key])
	if err != nil {
		return err
	}
	if len(sources) == 0 && all[role] == nil {
		return nil
	}
	delete(all, role)
	if len(sources) > 0 {
		all[role] = sources
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, string(raw))
	return err
}

// loadOwnSources reads what each project chose for itself, by project and role.
func loadOwnSources(ctx context.Context, q querier) (map[string]map[string][]string, error) {
	m, err := readKV(ctx, q, `SELECT key, value FROM settings WHERE substr(key, 1, ?) = ?`, len(projectSourcesPrefix), projectSourcesPrefix)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string][]string{}
	for key, value := range m {
		if out[strings.TrimPrefix(key, projectSourcesPrefix)], err = parseRoleSources(value); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RoleSources is what a role is given to where a project does not choose for itself.
func (sn Snapshot) RoleSources(role string) []string { return sn.ProjectSources(role, "") }

// HasOwnSources says whether a project chose for itself who does a role.
func (sn Snapshot) HasOwnSources(role, slug string) bool {
	return len(sn.ownSources[slug][role]) > 0 || slices.ContainsFunc(sn.Candidates, listOf{"project", slug, role}.matches)
}

// ProjectSources is what a role is given to in a project ("" is the general choice). For a role that still has
// a list of backends it is read from that.
func (sn Snapshot) ProjectSources(role, slug string) []string {
	if sources := sn.ownSources[slug][role]; len(sources) > 0 {
		return sources
	}
	if sources := sn.Settings.RoleSources[role]; len(sources) > 0 && !sn.HasOwnSources(role, slug) {
		return sources
	}
	return sn.sourcesOf(sn.CandidatesFor(role, slug))
}

// GivenSources is what each role is given to in a project's own choice, or in the general one ("" for the project).
// A role that still has a list of backends is read from that, with the providers that are off just now.
func (sn Snapshot) GivenSources(slug string) map[string][]string {
	scope, given := "project", sn.ownSources[slug]
	if slug == "" {
		scope, given = "global", sn.Settings.RoleSources
	}
	out, old := map[string][]string{}, map[string][]Candidate{}
	for role, sources := range given {
		out[role] = sources
	}
	for _, c := range sn.Candidates {
		if c.Scope == scope && c.ProjectID == slug && len(given[c.Role]) == 0 {
			old[c.Role] = append(old[c.Role], c)
		}
	}
	for role, list := range old {
		out[role] = sn.sourcesOf(list)
	}
	return out
}

// sourcesOf says what a list of backends stands for: models, and the pool for its seats.
func (sn Snapshot) sourcesOf(list []Candidate) []string {
	var out []string
	for _, c := range list {
		source := c.Model
		if sn.IsSeat(c.Backend) {
			source = SeatPool
		} else if c.Paid {
			source += PaidSuffix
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

// Serving lists the backends that can do work for a source, in the order AF asks them.
func (sn Snapshot) Serving(source string) []CandidateRef {
	if source == SeatPool {
		return sn.poolSeats()
	}
	var out []CandidateRef
	for _, b := range sn.Backends {
		if b.Retired || b.APIType == seatAPIType {
			continue
		}
		for _, m := range b.Models {
			if SourceName(b, m) == source && m.Tools != "no" {
				out = append(out, CandidateRef{Backend: b.Name, Model: m.Model})
			}
		}
	}
	return out
}

// SourceName is what a role is given to when a provider's model does its work.
func SourceName(b Backend, m BackendModel) string {
	if b.Paid || m.Paid {
		return m.Model + PaidSuffix
	}
	return m.Model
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
		sn.serveFrom(listOf{"global", "", role}, sources)
	}
	for slug, own := range sn.ownSources {
		for role, sources := range own {
			sn.serveFrom(listOf{"project", slug, role}, sources)
		}
	}
}

// serveFrom fills one list with the backends that serve sources now.
func (sn *Snapshot) serveFrom(list listOf, sources []string) {
	sn.Candidates = slices.DeleteFunc(sn.Candidates, list.matches)
	position := 0
	for _, source := range sources {
		for _, ref := range sn.Serving(source) {
			sn.Candidates = append(sn.Candidates, Candidate{Scope: list.scope, ProjectID: list.slug, Role: list.role, Position: position, Backend: ref.Backend, Model: ref.Model, Paid: strings.HasSuffix(source, PaidSuffix)})
			position++
		}
	}
}

// listOf names the list of one role: the general one, or a project's own.
type listOf struct{ scope, slug, role string }

func (l listOf) matches(c Candidate) bool {
	return c.Scope == l.scope && c.ProjectID == l.slug && c.Role == l.role
}
