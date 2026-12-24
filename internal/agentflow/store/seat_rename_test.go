package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// renameFixture is a freebuff seat the way the Seats UI makes one: a backend and a seat that
// share one name, the backend's model, a role-list entry, a seat profile, and a model rest.
func renameFixture(t *testing.T, name string) *Store {
	t.Helper()
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", Backend{Name: name, APIType: "freebuff_seat", Slots: 1, Models: []BackendModel{{Model: name}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSeat(ctx, "t", Seat{Callsign: name, Provider: "freebuff", Workdir: "/w", Backend: name, Profile: name, Session: name, DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRoleCandidates(ctx, "t", "global", "", "worker", []CandidateRef{{Backend: name, Model: name}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_profiles": `{"` + name + `":{"tmux_session":"` + name + `"}}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO model_rest (backend, model, until, reason, streak, since) VALUES (?, ?, 1, 'r', 1, 1)`, name, name); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRenameSeatMovesEveryNameTheSeatCarried(t *testing.T) {
	s := renameFixture(t, "fb-3")
	if err := s.RenameSeat(ctx, "t", "fb-3", "fb-3a", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSeat(ctx, "fb-3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old seat = %v, want ErrNotFound", err)
	}
	got, err := s.GetSeat(ctx, "fb-3a")
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != "fb-3a" || got.Profile != "fb-3a" || got.Session != "fb-3a" {
		t.Fatalf("seat names not moved: %+v", got)
	}
	if _, err := s.GetBackend(ctx, "fb-3"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old backend = %v, want ErrNotFound", err)
	}
	b, err := s.GetBackend(ctx, "fb-3a")
	if err != nil || len(b.Models) != 1 || b.Models[0].Model != "fb-3a" {
		t.Fatalf("backend not moved: %+v, %v", b, err)
	}
	snap, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var seen int
	for _, c := range snap.Candidates {
		if c.Backend == "fb-3" || c.Model == "fb-3" {
			t.Fatalf("role list still names the old seat: %+v", c)
		}
		if c.Backend == "fb-3a" && c.Model == "fb-3a" && c.Role == "worker" {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("role list entry for the new name seen %d times, want 1", seen)
	}
	set, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var profiles map[string]json.RawMessage
	if err := json.Unmarshal([]byte(set.SeatProfiles), &profiles); err != nil {
		t.Fatal(err)
	}
	if _, old := profiles["fb-3"]; old {
		t.Fatalf("profile still under the old name: %s", set.SeatProfiles)
	}
	if _, ok := profiles["fb-3a"]; !ok {
		t.Fatalf("profile not under the new name: %s", set.SeatProfiles)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM model_rest WHERE backend = 'fb-3a' AND model = 'fb-3a'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("model rest not moved: %d, %v", n, err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM model_rest WHERE backend = 'fb-3' OR model = 'fb-3'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old model rest left: %d, %v", n, err)
	}
}

func TestRenameSeatKeepsAProfileTheSeatDoesNotOwnByName(t *testing.T) {
	// A seat whose profile is not named after it (a shared profile) keeps that profile.
	s, _ := openTemp(t)
	if err := s.CreateBackend(ctx, "t", Backend{Name: "b", APIType: "freebuff_seat", Slots: 1, Models: []BackendModel{{Model: "shared"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSeat(ctx, "t", Seat{Callsign: "cs", Provider: "freebuff", Workdir: "/w", Backend: "b", Profile: "shared", Session: "sess", DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameSeat(ctx, "t", "cs", "cs2", nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSeat(ctx, "cs2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Backend != "b" || got.Profile != "shared" || got.Session != "sess" {
		t.Fatalf("names the seat did not carry were changed: %+v", got)
	}
	if _, err := s.GetBackend(ctx, "b"); err != nil {
		t.Fatalf("backend b must stay: %v", err)
	}
}

func TestRenameSeatEditsTheProfileThroughTheCallback(t *testing.T) {
	s := renameFixture(t, "fb-3")
	edit := func(p map[string]any) {
		p["home"] = "fb-3"
		p["tmux_session"] = "fb-3a"
	}
	if err := s.RenameSeat(ctx, "t", "fb-3", "fb-3a", edit); err != nil {
		t.Fatal(err)
	}
	set, _ := s.GetSettings(ctx)
	if !strings.Contains(set.SeatProfiles, `"home":"fb-3"`) || !strings.Contains(set.SeatProfiles, `"tmux_session":"fb-3a"`) {
		t.Fatalf("profile not edited: %s", set.SeatProfiles)
	}
}

func TestRenameSeatRefusals(t *testing.T) {
	s := renameFixture(t, "fb-3")
	if err := s.CreateSeat(ctx, "t", Seat{Callsign: "fb-4", Provider: "freebuff", Workdir: "/w", Backend: "fb-4", Profile: "fb-4", Session: "fb-4", DesiredState: "stopped"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, from, to string
		want           error
	}{
		{"unknown seat", "nope", "x", ErrNotFound},
		{"name taken by a seat", "fb-3", "fb-4", ErrConflict},
		{"same name", "fb-3", "fb-3", ErrConflict},
	} {
		if err := s.RenameSeat(ctx, "t", c.from, c.to, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	for _, bad := range []string{"", "  ", "a b", "a/b", "../x", "a..b"} {
		var inv *FieldError
		if err := s.RenameSeat(ctx, "t", "fb-3", bad, nil); !errors.As(err, &inv) {
			t.Errorf("name %q: %v, want an invalid-name error", bad, err)
		}
	}
	// the backend name is taken even though no seat has it
	if err := s.CreateBackend(ctx, "t", Backend{Name: "taken", APIType: "freebuff_seat", Slots: 1, Models: []BackendModel{{Model: "taken"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameSeat(ctx, "t", "fb-3", "taken", nil); !errors.Is(err, ErrConflict) {
		t.Errorf("backend name taken: %v, want ErrConflict", err)
	}
	// nothing changed along the way
	if _, err := s.GetSeat(ctx, "fb-3"); err != nil {
		t.Fatalf("a refused rename changed the seat: %v", err)
	}
}

func TestRenameSeatIsRefusedWhileAStageUsesTheSeat(t *testing.T) {
	s := renameFixture(t, "fb-3")
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO stages (effort, role, backend, model, state) VALUES (1, 'worker', 'fb-3', 'fb-3', 'running')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameSeat(ctx, "t", "fb-3", "fb-3a", nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("rename during a stage = %v, want ErrConflict", err)
	}
	if _, err := s.GetSeat(ctx, "fb-3"); err != nil {
		t.Fatalf("seat moved anyway: %v", err)
	}
}

func TestRenameSeatKeepsStageHistoryUnderTheNewName(t *testing.T) {
	s := renameFixture(t, "fb-3")
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO stages (effort, role, backend, model, state) VALUES (1, 'worker', 'fb-3', 'fb-3', 'done')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameSeat(ctx, "t", "fb-3", "fb-3a", nil); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM stages WHERE backend = 'fb-3a' AND model = 'fb-3a'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("history not moved: %d, %v", n, err)
	}
}
