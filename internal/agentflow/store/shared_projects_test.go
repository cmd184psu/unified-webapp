package store

import (
	"strings"
	"testing"
)

func withProject(t *testing.T, s *Store, slug string) {
	t.Helper()
	must(t, s.CreateProject(t.Context(), "t", Project{Slug: slug, RepoPath: mkRepo(t), ModelScope: "local"}))
}

// sent gives box what mac shares.
func sent(t *testing.T, mac, box *Store) {
	t.Helper()
	all, err := mac.SharedSettings(t.Context())
	must(t, err)
	_, err = box.SetSharedSettings(t.Context(), "node mac", all)
	must(t, err)
}

func projectSources(t *testing.T, s *Store, role, slug string) string {
	t.Helper()
	snap, err := s.Snapshot(t.Context())
	must(t, err)
	return strings.Join(snap.ProjectSources(role, slug), ", ")
}

// rockymac, 28 December: the owner had chosen the plan reviewer on the Mac, and an old list of the project on
// rockymac, which nobody saw on the Mac, let another model review its plans.
func TestAnOldListOfAProjectGivesWay(t *testing.T) {
	mac, box := rolePools(t), rolePools(t)
	ctx := t.Context()
	withProject(t, mac, "web")
	withProject(t, box, "web")
	must(t, mac.SetRoleSources(ctx, "t", "plan_reviewer", []string{SeatPool}))
	must(t, box.SetRoleCandidates(ctx, "t", "project", "web", "plan_reviewer", []CandidateRef{{"key1", "beam"}}))
	must(t, mac.SetProjectRoleSources(ctx, "t", "web", "plan_reviewer", nil))
	sent(t, mac, box)
	if got := projectSources(t, box, "plan_reviewer", "web"); got != SeatPool {
		t.Errorf("the other node still lets %q review the plans", got)
	}
}

func TestAProjectsOwnRolesAreShared(t *testing.T) {
	mac, box := rolePools(t), rolePools(t)
	ctx := t.Context()
	withProject(t, mac, "web")
	withProject(t, box, "local")
	must(t, box.SetProjectRoleSources(ctx, "t", "local", "worker", []string{SeatPool}))
	must(t, mac.SetProjectRoleSources(ctx, "t", "web", "worker", []string{"beam"}))
	sent(t, mac, box)
	withProject(t, box, "web")
	if got := projectSources(t, box, "worker", "web"); got != "beam" {
		t.Errorf("web has %q on the other node", got)
	}
	if got := projectSources(t, box, "worker", "local"); got != SeatPool {
		t.Errorf("a project that only this node has lost its own choice: %q", got)
	}
	must(t, box.DeleteProject(ctx, "t", "web"))
	sent(t, box, mac)
	if got := projectSources(t, mac, "worker", "web"); got != "beam" {
		t.Errorf("web was removed on the other node, and here its choice is gone too: %q", got)
	}
}

func TestProjectRolesComeToRest(t *testing.T) {
	mac, box := rolePools(t), rolePools(t)
	withProject(t, mac, "web")
	must(t, mac.SetProjectRoleSources(t.Context(), "t", "web", "worker", []string{"beam"}))
	sent(t, mac, box)
	all, err := mac.SharedSettings(t.Context())
	must(t, err)
	if changed, err := box.SetSharedSettings(t.Context(), "node mac", all); err != nil || changed {
		t.Errorf("the second time changed something: %v, %v", changed, err)
	}
}

func TestUseProjectRolesRefusesWhatItCannotRead(t *testing.T) {
	if err := rolePools(t).useProjectRoles(t.Context(), "t", "[1]"); err == nil {
		t.Error("a list that cannot be read was taken over")
	}
}

func TestShareProjectRoles(t *testing.T) {
	s := rolePools(t)
	withProject(t, s, "old")
	withProject(t, s, "plain")
	must(t, s.SetRoleCandidates(t.Context(), "t", "project", "old", "worker", []CandidateRef{{"key1", "beam"}}))
	snap, err := s.Snapshot(t.Context())
	must(t, err)
	settings := map[string]string{}
	must(t, s.shareProjectRoles(snap, settings))
	if got := settings[projectRolesKey]; got != `{"old":{"worker":["beam"]}}` {
		t.Errorf("shared %s, want the old list and nothing of a project that never chose", got)
	}
}

// A project that goes back to the general choice has chosen too: rememberOwnChoice keeps that, so that it is sent.
func TestRememberOwnChoice(t *testing.T) {
	s := rolePools(t)
	withProject(t, s, "web")
	must(t, s.ClearProjectRoleCandidates(t.Context(), "t", "web", "worker"))
	all, err := s.RawSettings(t.Context())
	must(t, err)
	if got := all[projectSourcesPrefix+"web"]; got != "{}" {
		t.Errorf("stored %q, want an empty choice", got)
	}
}

func TestPutSetting(t *testing.T) {
	s := rolePools(t)
	for _, value := range []string{"3", "4"} {
		tx, err := s.db.BeginTx(t.Context(), nil)
		must(t, err)
		must(t, putSetting(t.Context(), tx, "max_attempts", value))
		must(t, tx.Commit())
		all, err := s.RawSettings(t.Context())
		must(t, err)
		if all["max_attempts"] != value {
			t.Errorf("stored %q, want %s", all["max_attempts"], value)
		}
	}
}
