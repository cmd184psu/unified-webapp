package store

import (
	"context"
	"strings"
	"testing"
)

// rolePools is a store with two homes of two seats, one seat that is not running, and a model on two keys.
func rolePools(t *testing.T) *Store {
	t.Helper()
	s, _ := openTemp(t)
	ctx := context.Background()
	profiles := `{"1a":{"home":"h1"},"1b":{"home":"h1"},"2a":{"home":"h2"},"2b":{"home":"h2"},"3a":{"home":"h3"}}`
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": profiles}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1a", "1b", "2a", "2b", "3a"} {
		state := "running"
		if name == "3a" {
			state = "stopped"
		}
		if err := s.CreateBackend(ctx, "t", Backend{Name: name, APIType: "freebuff_seat", Slots: 1, Models: []BackendModel{{Model: name}}}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateSeat(ctx, "t", Seat{Callsign: name, Provider: "freebuff", Backend: name, Profile: name, Session: name, Workdir: "/", Node: "local", DesiredState: state}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"key1", "key2", "paid"} {
		b := Backend{Name: name, Host: "https://api.example.com", APIType: "openai_compatible", Slots: 1, Hosted: true, Paid: name == "paid", Models: []BackendModel{{Model: "beam"}}}
		if err := s.CreateBackend(ctx, "t", b); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func candidateNames(t *testing.T, s *Store, role string) string {
	t.Helper()
	return projectCandidateNames(t, s, role, "")
}

func projectCandidateNames(t *testing.T, s *Store, role, slug string) string {
	t.Helper()
	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range snap.CandidatesFor(role, slug) {
		names = append(names, c.Backend)
	}
	return strings.Join(names, " ")
}

func TestARoleNamesThePoolAndModelsNotSeats(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	if err := s.SetRoleSources(ctx, "t", "worker", []string{SeatPool, "beam"}); err != nil {
		t.Fatal(err)
	}
	// One seat of each home comes first, so that no home carries the work alone; the paid provider is left out.
	if got := candidateNames(t, s, "worker"); got != "1a 2a 1b 2b key1 key2" {
		t.Errorf("worker = %q", got)
	}
	if err := s.RetireBackend(ctx, "t", "2a"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateBackend(ctx, "t", Backend{Name: "key3", Host: "https://api.example.com", APIType: "openai_compatible", Slots: 1, Hosted: true, Models: []BackendModel{{Model: "beam"}}}); err != nil {
		t.Fatal(err)
	}
	if got := candidateNames(t, s, "worker"); got != "1a 2b 1b key1 key2 key3" {
		t.Errorf("after a seat was switched off and a key added: %q", got)
	}
}

func TestAListSetByHandReplacesTheSources(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	if err := s.SetRoleSources(ctx, "t", "worker", []string{SeatPool}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRoleCandidates(ctx, "t", "global", "", "worker", []CandidateRef{{"key1", "beam"}}); err != nil {
		t.Fatal(err)
	}
	if got := candidateNames(t, s, "worker"); got != "key1" {
		t.Errorf("worker = %q, want the list that was set last", got)
	}
}

func TestRoleSourcesRefuseWhatNobodyServes(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	for _, bad := range [][]string{nil, {"beam", "beam"}, {"no-such-model"}} {
		if err := s.SetRoleSources(ctx, "t", "worker", bad); err == nil {
			t.Errorf("sources %q were accepted", bad)
		}
	}
	if err := s.SetRoleSources(ctx, "t", "critic", []string{"beam"}); err == nil {
		t.Error("an unknown role was accepted")
	}
}

// A role that has only its old list of backends keeps it, and its sources are read from that list.
func TestAnOldListIsReadAsSources(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	if err := s.SetRoleCandidates(ctx, "t", "global", "", "reviewer", []CandidateRef{{"key2", "beam"}, {"key1", "beam"}, {"1a", "1a"}, {"1b", "1b"}}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(snap.RoleSources("reviewer"), " "); got != "beam "+SeatPool {
		t.Errorf("sources = %q", got)
	}
	if got := candidateNames(t, s, "reviewer"); got != "key2 key1 1a 1b" {
		t.Errorf("reviewer = %q, want the list as it was", got)
	}
}

// A project may choose for itself, in the same words: models and the pool, never one seat.
func TestAProjectChoosesModelsAndThePoolToo(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	for _, slug := range []string{"own", "other"} {
		if err := s.CreateProject(ctx, "t", Project{Slug: slug, RepoPath: mkRepo(t), ModelScope: "any"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetRoleSources(ctx, "t", "worker", []string{SeatPool}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRoleCandidates(ctx, "t", "project", "own", "worker", []CandidateRef{{"1a", "1a"}}); err != nil {
		t.Fatal(err)
	}
	wantSources(t, s, "own", "worker", SeatPool, true)
	if err := s.SetProjectRoleSources(ctx, "t", "own", "worker", []string{"beam", SeatPool}); err != nil {
		t.Fatal(err)
	}
	wantSources(t, s, "own", "worker", "beam "+SeatPool, true)
	wantSources(t, s, "other", "worker", SeatPool, false)
	if got := projectCandidateNames(t, s, "worker", "own"); got != "key1 key2 1a 2a 1b 2b" {
		t.Errorf("own = %q", got)
	}
	if err := s.SetProjectRoleSources(ctx, "t", "own", "worker", nil); err != nil {
		t.Fatal(err)
	}
	wantSources(t, s, "own", "worker", SeatPool, false)
	if err := s.SetProjectRoleSources(ctx, "t", "own", "worker", []string{"1a"}); err == nil {
		t.Error("a single seat was accepted")
	}
	if err := s.SetProjectRoleSources(ctx, "t", "nobody", "worker", []string{"beam"}); err == nil {
		t.Error("an unknown project was accepted")
	}
}

// A project that is added again under the name of one that was removed starts without its choices.
func TestARemovedProjectLeavesNoChoiceBehind(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	again := Project{Slug: "own", RepoPath: mkRepo(t), ModelScope: "any"}
	if err := s.CreateProject(ctx, "t", again); err != nil {
		t.Fatal(err)
	}
	if err := s.SetProjectRoleSources(ctx, "t", "own", "worker", []string{"beam"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteProject(ctx, "t", "own"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateProject(ctx, "t", again); err != nil {
		t.Fatal(err)
	}
	if snap, err := s.Snapshot(ctx); err != nil || snap.HasOwnSources("worker", "own") {
		t.Errorf("the old choice is still there (%v)", err)
	}
}

func wantSources(t *testing.T, s *Store, slug, role, want string, own bool) {
	t.Helper()
	snap, err := s.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(snap.ProjectSources(role, slug), " "); got != want {
		t.Errorf("%s: %s is given to %q, want %q", slug, role, got, want)
	}
	if got := snap.HasOwnSources(role, slug); got != own {
		t.Errorf("%s: own choice for %s = %v, want %v", slug, role, got, own)
	}
}

// A paid provider is a choice of its own: the model's plain name never leads to it (R18).
func TestAPaidModelIsUsedOnlyWhenItIsNamedAsPaid(t *testing.T) {
	s := rolePools(t)
	ctx := context.Background()
	if err := s.SetRoleSources(ctx, "t", "worker", []string{"beam", "beam" + PaidSuffix}); err != nil {
		t.Fatal(err)
	}
	if got := candidateNames(t, s, "worker"); got != "key1 key2 paid" {
		t.Errorf("worker = %q", got)
	}
	if err := s.SetRoleCandidates(ctx, "t", "global", "", "worker", []CandidateRef{{"paid", "beam"}}); err != nil {
		t.Fatal(err)
	}
	wantSources(t, s, "", "worker", "beam"+PaidSuffix, false)
}
