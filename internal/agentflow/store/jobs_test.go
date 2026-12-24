package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestJobRowsRoundTripAndList(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "agentflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.SaveJob(ctx, JobRow{ID: "ja", State: "running", Started: 1, Body: []byte(`{"id":"ja"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJob(ctx, JobRow{ID: "ja", State: "done", Started: 1, Finished: 2, Body: []byte(`{"id":"ja","x":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJob(ctx, JobRow{ID: "jb", State: "running", Started: 5, Body: []byte(`{"id":"jb"}`)}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetJobRow(ctx, "ja")
	if err != nil || got.State != "done" || got.Finished != 2 || string(got.Body) != `{"id":"ja","x":1}` {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, err := s.GetJobRow(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}
	list, err := s.ListJobRows(ctx, 10)
	if err != nil || len(list) != 2 || list[0].ID != "jb" {
		t.Fatalf("list %+v err %v", list, err)
	}
}
