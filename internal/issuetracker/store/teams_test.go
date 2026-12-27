package store

import (
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestTeamSkipWeekendsReadAndUpdate(t *testing.T) {
	t.Parallel()
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	if team.SkipWeekends {
		t.Fatalf("new team SkipWeekends = true, want false")
	}

	updated, err := st.UpdateTeam(team.ID, nil, nil, nil, boolPtr(true))
	if err != nil {
		t.Fatal(err)
	}
	if !updated.SkipWeekends {
		t.Fatalf("updated SkipWeekends = false, want true")
	}
	got, err := st.getTeam(team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.SkipWeekends {
		t.Fatalf("getTeam SkipWeekends = false, want true")
	}
	teams, err := st.ListTeams()
	if err != nil {
		t.Fatal(err)
	}
	if len(teams) != 1 || !teams[0].SkipWeekends {
		t.Fatalf("ListTeams = %+v, want one team with SkipWeekends true", teams)
	}

	kept, err := st.UpdateTeam(team.ID, nil, strPtr("Platform"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !kept.SkipWeekends {
		t.Fatalf("SkipWeekends after update without it = false, want true")
	}

	cleared, err := st.UpdateTeam(team.ID, nil, nil, nil, boolPtr(false))
	if err != nil {
		t.Fatal(err)
	}
	if cleared.SkipWeekends {
		t.Fatalf("cleared SkipWeekends = true, want false")
	}
}
