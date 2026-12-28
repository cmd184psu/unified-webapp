package model

import (
	"slices"
	"strings"
	"testing"
)

func smallPlan() []PlannedFile {
	return []PlannedFile{
		{TaskDef: TaskDef{Key: "T1", Title: "Loans", Prompt: "Write loans.", Cluster: "shop", FilesTouched: []string{"loans.go"}, Acceptance: []string{"R1"}}, Uses: []string{"T3"}},
		{TaskDef: TaskDef{Key: "T2", Title: "Due", Prompt: "Write due.", Cluster: "shop", FilesTouched: []string{"due.go"}, Acceptance: []string{"R2"}}},
		{TaskDef: TaskDef{Key: "T3", FilesTouched: []string{"log.go"}, DependsOn: []string{"T4"}}, Uses: []string{"T4"}},
		{TaskDef: TaskDef{Key: "T4", FilesTouched: []string{"time.go"}}},
	}
}

func TestWriterOf(t *testing.T) {
	if got := writerOf(TaskDef{Key: "T1"}, "shop"); got.Key != "T1" || got.Cluster != "shop" || got.Part != PartWrite {
		t.Errorf("got %+v", got)
	}
}

func TestNamedGroups(t *testing.T) {
	got := namedGroups(smallPlan())
	if got["T1"] != "shop" || got["T2"] != "shop" || got["T3"] != "check-t3" {
		t.Errorf("got %v", got)
	}
}

func TestGroupNames(t *testing.T) {
	got := groupNames(smallPlan(), map[string]string{"T1": "shop", "T2": "shop", "T4": "check-t4"})
	if !slices.Equal(got, []string{"shop", "check-t4"}) {
		t.Errorf("got %q, want each group once, in the order of the plan", got)
	}
}

func TestUsedBy(t *testing.T) {
	got := usedBy(smallPlan())
	if !slices.Equal(got["T1"], []string{"T3"}) || !slices.Equal(got["T3"], []string{"T4"}) || len(got["T4"]) != 0 {
		t.Errorf("got %v", got)
	}
}

func TestNeeded(t *testing.T) {
	uses := map[string][]string{"T1": {"T3"}, "T3": {"T4"}, "T4": {"T1"}}
	if got := needed([]string{"T1"}, uses); !slices.Equal(got, []string{"T1", "T3", "T4"}) {
		t.Errorf("got %q, want the files used through another one too, each once", got)
	}
}

func TestCheckOf(t *testing.T) {
	plan := smallPlan()
	got := checkOf("shop", plan, namedGroups(plan), usedBy(plan))
	if got.Key != "shop" || got.Part != PartCheck || !slices.Equal(got.FilesTouched, []string{"loans.go", "due.go"}) || !slices.Equal(got.Acceptance, []string{"R1", "R2"}) {
		t.Errorf("got %+v", got)
	}
	if !slices.Equal(got.DependsOn, []string{"T1", "T2", "T3", "T4"}) || !strings.Contains(got.Prompt, "### due.go: Due\n\nWrite due.") {
		t.Errorf("waits for %q, reads %q", got.DependsOn, got.Prompt)
	}
}
