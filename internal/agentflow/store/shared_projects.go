package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// projectRolesKey carries, among what the nodes share, who does what in each project that chose for itself (M17). It
// is no setting of its own: every project keeps its choice under projectSourcesPrefix.
const projectRolesKey = "project_roles"

// shareProjectRoles puts in what each project chose for itself. A project that took its choice back is sent with an
// empty one, so that the others take theirs back too. One that this node does not know is not sent.
func (s *Store) shareProjectRoles(snap Snapshot, settings map[string]string) error {
	all := map[string]map[string][]string{}
	for slug := range snap.ownSources {
		all[slug] = snap.GivenSources(slug)
	}
	for _, c := range snap.Candidates {
		if c.Scope == "project" && all[c.ProjectID] == nil {
			all[c.ProjectID] = snap.GivenSources(c.ProjectID)
		}
	}
	raw, err := json.Marshal(all)
	settings[projectRolesKey] = string(raw)
	return err
}

// useProjectRoles takes over what another node's projects chose. A list of backends that a project still had here goes:
// it would count before the choice and nobody would see it on the other nodes.
func (s *Store) useProjectRoles(ctx context.Context, actor, raw string) error {
	var theirs map[string]map[string][]string
	if err := json.Unmarshal([]byte(raw), &theirs); err != nil {
		return Invalid(projectRolesKey, "must be a JSON object of roles by project")
	}
	change := projectRolesChange{ctx: ctx, actor: actor, theirs: theirs}
	return s.WithTx(ctx, change.write)
}

// projectRolesChange is what another node sent, on its way into the database.
type projectRolesChange struct {
	ctx    context.Context
	actor  string
	theirs map[string]map[string][]string
}

func (c projectRolesChange) write(tx *sql.Tx) error {
	ctx, actor := c.ctx, c.actor
	for slug, roles := range c.theirs {
		if _, err := tx.ExecContext(ctx, `DELETE FROM role_candidates WHERE scope = 'project' AND project_id = ?`, slug); err != nil {
			return err
		}
		raw, err := json.Marshal(roles)
		if err != nil {
			return err
		}
		if err := putSetting(ctx, tx, projectSourcesPrefix+slug, string(raw)); err != nil {
			return err
		}
		if _, err := AppendEvent(tx, actor, "role_sources.shared", "project", slug, roles); err != nil {
			return err
		}
	}
	return nil
}

// rememberOwnChoice notes that a project has chosen, also when it chose to go back to the general choice.
func rememberOwnChoice(ctx context.Context, tx *sql.Tx, slug string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO settings (key, value) VALUES (?, '{}')`, projectSourcesPrefix+strings.TrimSpace(slug))
	return err
}

func putSetting(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}
