package engine

import (
	"reflect"
	"testing"
)

func TestCleanPlanKeepsActionOrder(t *testing.T) {
	var order []int
	actions := []CleanAction{
		{Kind: CleanRemovePath, Guard: func() bool { return true }, Do: func() { order = append(order, 0) }},
		{Kind: CleanDeleteBranch, Guard: func() bool { return true }, Do: func() { order = append(order, 1) }},
		{Kind: CleanPostSummary, Guard: func() bool { return true }, Do: func() { order = append(order, 2) }},
	}
	plan := CleanPlan{EffortID: 7, Actions: actions}
	if err := plan.Run(); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	want := []int{0, 1, 2}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("execution order = %v, want %v", order, want)
	}
	// The recorded order matches the declared Actions order.
	recordedKinds := make([]CleanActionKind, 0, len(order))
	for _, i := range order {
		recordedKinds = append(recordedKinds, actions[i].Kind)
	}
	declaredKinds := make([]CleanActionKind, 0, len(actions))
	for _, a := range actions {
		declaredKinds = append(declaredKinds, a.Kind)
	}
	if !reflect.DeepEqual(recordedKinds, declaredKinds) {
		t.Fatalf("recorded kinds = %v, want %v", recordedKinds, declaredKinds)
	}
}

func TestCleanPlanFailingGuardStopsRun(t *testing.T) {
	var ran []int
	actions := []CleanAction{
		{Kind: CleanRemovePath, Guard: func() bool { return true }, Do: func() { ran = append(ran, 0) }},
		{Kind: CleanRemoveWorktree, Guard: func() bool { return false }, Do: func() { ran = append(ran, 1) }},
		{Kind: CleanPostSummary, Guard: func() bool { return true }, Do: func() { ran = append(ran, 2) }},
	}
	plan := CleanPlan{EffortID: 7, Actions: actions}
	if err := plan.Run(); err == nil {
		t.Fatal("expected error from failing guard")
	}
	if !reflect.DeepEqual(ran, []int{0}) {
		t.Fatalf("ran = %v, want [0]", ran)
	}
	for _, r := range ran {
		if r == 2 {
			t.Fatal("action 2 ran despite failing guard")
		}
	}
}
