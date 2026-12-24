package store

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func TestAppendRoleCandidateInheritance(t *testing.T) {
	s, _ := openTemp(t)
	for _, b := range []string{"old", "local", "new"} {
		if err := s.CreateBackend(ctx, "owner", goodBackend(b)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateProject(ctx, "owner", Project{Slug: "p", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ref := CandidateRef{"new", "free-model"}
	set := func(scope, slug, role string, refs ...CandidateRef) {
		t.Helper()
		if err := s.SetRoleCandidates(ctx, "owner", scope, slug, role, refs); err != nil {
			t.Fatal(err)
		}
	}
	local := CandidateRef{"local", "free-model"}
	old := CandidateRef{"old", "free-model"}
	set("global", "", "worker", old, local)
	set("global", "", "planner", ref)
	set("global", "", "plan_reviewer", old)
	set("project", "p", "plan_reviewer", local)
	if err := s.RetireBackend(ctx, "owner", "old"); err != nil {
		t.Fatal(err)
	}
	got, err := s.AppendRoleCandidate(ctx, "owner", "p", ref, []string{"worker", "planner", "plan_reviewer", "reviewer"}, false)
	if err != nil || !slices.Equal(got.Added, []string{"worker", "plan_reviewer", "reviewer"}) || !slices.Equal(got.Present, []string{"planner"}) {
		t.Fatalf("result %+v, %v", got, err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows := func(scope, role string) []CandidateRef {
		var refs []CandidateRef
		for _, r := range snap.Candidates {
			if r.Role == role && r.Scope == scope {
				refs = append(refs, CandidateRef{r.Backend, r.Model})
			}
		}
		return refs
	}
	for _, tc := range []struct {
		scope, role string
		want        []CandidateRef
	}{
		{"project", "worker", []CandidateRef{old, local, ref}},
		{"project", "planner", nil},
		{"project", "plan_reviewer", []CandidateRef{local, ref}},
		{"project", "reviewer", []CandidateRef{ref}},
		{"global", "worker", []CandidateRef{old, local}},
	} {
		if got := rows(tc.scope, tc.role); !slices.Equal(got, tc.want) {
			t.Errorf("%s/%s: %+v, want %+v", tc.scope, tc.role, got, tc.want)
		}
	}
	events := countRows(t, s, "events")
	again, err := s.AppendRoleCandidate(ctx, "owner", "p", ref, []string{"worker", "planner", "plan_reviewer", "reviewer"}, false)
	if err != nil || len(again.Present) != 4 || len(again.Added) != 0 || countRows(t, s, "events") != events {
		t.Fatalf("retry %+v, %v", again, err)
	}
}

func TestAppendRoleCandidateEligibilityAndRollback(t *testing.T) {
	s, _ := openTemp(t)
	b := goodBackend("provider")
	b.Models = []BackendModel{{Model: "anthropic/claude-sonnet", Paid: true, Tier: 3}, {Model: "text-only", Tools: "no"}, {Model: "too-large", TooBig: true}}
	b.Hosted = true
	if err := s.CreateBackend(ctx, "t", b); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProject(ctx, "owner", Project{Slug: "local", RepoPath: mkRepo(t), ModelScope: "local"}); err != nil {
		t.Fatal(err)
	}
	ref := CandidateRef{"provider", b.Models[0].Model}
	for _, tc := range []struct {
		project string
		ref     CandidateRef
		roles   []string
		paid    bool
		field   string
	}{
		{"", ref, nil, true, "roles"}, {"", ref, []string{"worker", "invalid"}, true, "roles"}, {"", ref, []string{"worker", "worker"}, true, "roles"},
		{"", ref, roles, false, "paid_opt_in"}, {"local", ref, roles, true, "backend"}, {"", CandidateRef{"provider", "ghost"}, roles, true, "model"},
		{"", CandidateRef{"provider", "text-only"}, roles, true, "model"}, {"", CandidateRef{"provider", "too-large"}, roles, true, "model"},
	} {
		_, err := s.AppendRoleCandidate(ctx, "t", tc.project, tc.ref, tc.roles, tc.paid)
		wantField(t, err, tc.field)
	}
	if _, err := s.AppendRoleCandidate(ctx, "t", "ghost", ref, roles, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing project: %v", err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_reviewer BEFORE INSERT ON role_candidates WHEN NEW.role='reviewer' BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	events := countRows(t, s, "events")
	if _, err := s.AppendRoleCandidate(ctx, "t", "", ref, roles, true); err == nil || countRows(t, s, "role_candidates") != 0 || countRows(t, s, "events") != events {
		t.Fatalf("partial write: %v", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_reviewer"); err != nil {
		t.Fatal(err)
	}
	got, err := s.AppendRoleCandidate(ctx, "t", "", ref, roles, true)
	if err != nil || !reflect.DeepEqual(got.Skipped, []string{"planner", "plan_reviewer"}) || !reflect.DeepEqual(got.Added, []string{"worker", "reviewer", "merger", "coordinator"}) {
		t.Fatalf("roles: %+v, %v", got, err)
	}
	if err := s.RetireBackend(ctx, "owner", "provider"); err != nil {
		t.Fatal(err)
	}
	_, err = s.AppendRoleCandidate(ctx, "t", "", ref, roles, true)
	wantField(t, err, "backend")
}

func TestConcurrentRoleAppend(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", goodBackend("local")); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			models := []string{"free-model", "pricey-model"}
			if _, err := s.AppendRoleCandidate(ctx, "owner", "", CandidateRef{"local", models[i%2]}, roles, true); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if got := countRows(t, s, "role_candidates"); got != 2*len(roles) {
		t.Fatalf("candidates: %d", got)
	}
}
