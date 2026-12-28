package store

import (
	"testing"
	"time"
)

func TestLintModeDefault(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.LintMode != LintEnforce {
		t.Fatalf("default LintMode = %q, want %q", got.LintMode, LintEnforce)
	}
}

type lintModeCase struct {
	value string
	ok    bool
}

func TestLintModeValidation(t *testing.T) {
	s, _ := openTemp(t)
	cases := []lintModeCase{
		{"off", true},
		{"warn", true},
		{"enforce", true},
		{"", true},
		{"maybe", false},
		{"WARN", false},
	}
	for _, c := range cases {
		runLintModeCase(t, s, c)
	}
}

func runLintModeCase(t *testing.T, s *Store, c lintModeCase) {
	err := s.UpdateSettings(ctx, "t", map[string]string{"lint_mode": c.value})
	if c.ok {
		if err != nil {
			t.Fatalf("value %q rejected: %v", c.value, err)
		}
		got, _ := s.GetSettings(ctx)
		want := c.value
		if want == "" {
			want = LintEnforce
		}
		if got.LintMode != want {
			t.Fatalf("LintMode = %q, want %q", got.LintMode, want)
		}
		return
	}
	wantField(t, err, "lint_mode")
}

func TestLintModeNotOverridable(t *testing.T) {
	s, _ := openTemp(t)
	repo := mkRepo(t)
	err := s.CreateProject(ctx, "t", Project{Slug: "p", RepoPath: repo, ModelScope: "local",
		Limits: map[string]string{"lint_mode": "off"}})
	wantField(t, err, "limits.lint_mode")
}

func TestSeatInUseRestDefaultAndParse(t *testing.T) {
	s, _ := openTemp(t)
	got, err := s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.SeatInUseRest != 10*time.Minute {
		t.Fatalf("default SeatInUseRest = %v, want %v", got.SeatInUseRest, 10*time.Minute)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_in_use_rest": "5m"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.SeatInUseRest != 5*time.Minute {
		t.Fatalf("SeatInUseRest = %v, want %v", got.SeatInUseRest, 5*time.Minute)
	}
	if err := s.UpdateSettings(ctx, "t", map[string]string{"seat_in_use_rest": "bogus"}); err == nil {
		t.Fatal("expected error for invalid duration")
	} else {
		wantField(t, err, "seat_in_use_rest")
	}
}
