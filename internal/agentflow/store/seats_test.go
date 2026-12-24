package store

import (
	"errors"
	"testing"
)

func TestSeatsCRUD(t *testing.T) {
	s, _ := openTemp(t)
	seat := Seat{
		Callsign:     "cs",
		Provider:     "prov",
		Command:      []string{"a", "b"},
		Workdir:      "/w",
		Backend:      "backend",
		Profile:      "prof",
		Session:      "sess",
		DesiredState: "running",
	}
	if err := s.CreateSeat(ctx, "t", seat); err != nil {
		t.Fatal(err)
	}
	// duplicate is conflict
	if err := s.CreateSeat(ctx, "t", seat); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate create = %v, want ErrConflict", err)
	}
	got, err := s.GetSeat(ctx, "cs")
	if err != nil {
		t.Fatal(err)
	}
	if got.Callsign != "cs" || got.Node != "local" || got.Provider != "prov" ||
		got.Workdir != "/w" || got.Backend != "backend" || got.Profile != "prof" ||
		got.Session != "sess" || got.DesiredState != "running" {
		t.Fatalf("get mismatch: %+v", got)
	}
	if len(got.Command) != 2 || got.Command[0] != "a" || got.Command[1] != "b" {
		t.Fatalf("command = %v", got.Command)
	}

	seats, err := s.ListSeats(ctx)
	if err != nil || len(seats) != 1 {
		t.Fatalf("list = %v, %v", seats, err)
	}

	updated := got
	updated.Provider = "prov2"
	updated.DesiredState = "stopped"
	updated.Command = []string{"x"}
	if err := s.UpdateSeat(ctx, "t", updated); err != nil {
		t.Fatal(err)
	}
	got2, err := s.GetSeat(ctx, "cs")
	if err != nil {
		t.Fatal(err)
	}
	if got2.Provider != "prov2" || got2.DesiredState != "stopped" || len(got2.Command) != 1 || got2.Command[0] != "x" {
		t.Fatalf("update mismatch: %+v", got2)
	}

	if err := s.DeleteSeat(ctx, "t", "cs"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSeat(ctx, "cs"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete get = %v, want ErrNotFound", err)
	}
	if err := s.DeleteSeat(ctx, "t", "cs"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
	// unknown get
	if _, err := s.GetSeat(ctx, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown get = %v", err)
	}
}

func TestDeleteSeatConflict(t *testing.T) {
	s, _ := openTemp(t)
	seat := Seat{
		Callsign:     "cs",
		Provider:     "prov",
		Workdir:      "/w",
		Backend:      "backend",
		Profile:      "prof",
		Session:      "sess",
		DesiredState: "running",
	}
	if err := s.CreateSeat(ctx, "t", seat); err != nil {
		t.Fatal(err)
	}

	// open running stage using the seat's backend
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO stages (effort, role, backend, model, state) VALUES (1, 'worker', 'backend', 'm', 'running')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeat(ctx, "t", "cs"); !errors.Is(err, ErrConflict) {
		t.Fatalf("open stage conflict = %v, want ErrConflict", err)
	}
	// clear the stage
	if _, err := s.db.Exec(`DELETE FROM stages`); err != nil {
		t.Fatal(err)
	}

	// fed seat task naming the seat
	task, err := s.CreateSeatTask(ctx, SeatTask{Title: "task", EligibleSeats: []string{"cs"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkFed(ctx, task.ID, "cs", 1); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeat(ctx, "t", "cs"); !errors.Is(err, ErrConflict) {
		t.Fatalf("fed task conflict = %v, want ErrConflict", err)
	}

	// delete allowed once conflicts cleared
	if _, err := s.db.Exec(`UPDATE seat_tasks SET state = 'done' WHERE id = ?`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeat(ctx, "t", "cs"); err != nil {
		t.Fatalf("delete = %v", err)
	}
}
