package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCanceledStateAndIssueDates(t *testing.T) {
	completedAt := -1
	canceledAt := -1
	for i, state := range AllStates {
		switch state {
		case StateCompleted:
			completedAt = i
		case StateCanceled:
			canceledAt = i
		}
	}
	if completedAt < 0 {
		t.Fatalf("AllStates does not contain %q", StateCompleted)
	}
	if canceledAt < 0 {
		t.Fatalf("AllStates does not contain %q", StateCanceled)
	}
	if canceledAt != completedAt+1 {
		t.Fatalf("AllStates order: completed at %d, canceled at %d, want canceled directly after completed", completedAt, canceledAt)
	}

	data, err := json.Marshal(Issue{})
	if err != nil {
		t.Fatalf("marshal Issue: %v", err)
	}
	for _, key := range []string{`"completedAt"`, `"canceledAt"`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("marshaled Issue does not contain key %s: %s", key, data)
		}
	}
}

func TestBurnDownModelsJSON(t *testing.T) {
	falseTeam := Team{ID: "t1", Name: "Core", SkipWeekends: false}
	data, err := json.Marshal(falseTeam)
	if err != nil {
		t.Fatalf("marshal Team: %v", err)
	}
	if !strings.Contains(string(data), `"skipWeekends":false`) {
		t.Fatalf("Team JSON missing skipWeekends false: %s", data)
	}

	trueTeam := Team{ID: "t1", Name: "Core", SkipWeekends: true}
	data, err = json.Marshal(trueTeam)
	if err != nil {
		t.Fatalf("marshal Team: %v", err)
	}
	if !strings.Contains(string(data), `"skipWeekends":true`) {
		t.Fatalf("Team JSON missing skipWeekends true: %s", data)
	}

	chart := BurnDownChart{
		ID:             7,
		Name:           "Sprint",
		TeamID:         "t1",
		IncludeTagIDs:  []string{},
		IncludeMode:    "all",
		ExcludeTagIDs:  []string{},
		StoryID:        nil,
		EpicID:         nil,
		SeedDate:       "2026-01-01",
		StartDate:      "2026-01-01",
		DueDate:        "2026-01-14",
		ParkTagIDs:     []string{},
		GateTagID:      "",
		GateSplitTagID: "",
		GateHoldTagID:  "",
		Churn:          []BurnDownChurn{},
		Lines:          []string{},
	}
	data, err = json.Marshal(chart)
	if err != nil {
		t.Fatalf("marshal BurnDownChart: %v", err)
	}
	chartKeys := []string{
		`"id"`, `"name"`, `"teamId"`, `"includeTagIds"`, `"includeMode"`,
		`"excludeTagIds"`, `"storyId"`, `"epicId"`, `"seedDate"`, `"startDate"`,
		`"dueDate"`, `"parkTagIds"`, `"gateTagId"`, `"gateSplitTagId"`,
		`"gateHoldTagId"`, `"churn"`, `"lines"`,
	}
	for _, key := range chartKeys {
		if !strings.Contains(string(data), key) {
			t.Fatalf("BurnDownChart JSON missing key %s: %s", key, data)
		}
	}
	for _, list := range []string{`"includeTagIds":[]`, `"excludeTagIds":[]`, `"parkTagIds":[]`, `"churn":[]`, `"lines":[]`} {
		if !strings.Contains(string(data), list) {
			t.Fatalf("BurnDownChart JSON list is not an array %s: %s", list, data)
		}
	}

	day := BurnDownDayResult{
		ChartID:  7,
		AsOf:     "2026-01-05",
		Counts:   map[string]int{"open": 3},
		Ideal:    nil,
		Churn:    []BurnDownChurnCount{},
		Created:  []BurnDownIssueRef{},
		Closed:   []BurnDownIssueRef{},
		Reopened: []BurnDownIssueRef{},
	}
	data, err = json.Marshal(day)
	if err != nil {
		t.Fatalf("marshal BurnDownDayResult: %v", err)
	}
	dayKeys := []string{
		`"chartId"`, `"asof"`, `"counts"`, `"ideal":null`, `"churn":[]`,
		`"created":[]`, `"closed":[]`, `"reopened":[]`,
	}
	for _, key := range dayKeys {
		if !strings.Contains(string(data), key) {
			t.Fatalf("BurnDownDayResult JSON missing key %s: %s", key, data)
		}
	}

	point := BurnDownPoint{
		Date:   "2026-01-05",
		Counts: map[string]int{"open": 3},
		Ideal:  nil,
	}
	data, err = json.Marshal(point)
	if err != nil {
		t.Fatalf("marshal BurnDownPoint: %v", err)
	}
	for _, key := range []string{`"date"`, `"counts"`, `"ideal":null`} {
		if !strings.Contains(string(data), key) {
			t.Fatalf("BurnDownPoint JSON missing key %s: %s", key, data)
		}
	}

	ideal := 4.5
	withIdeal := BurnDownPoint{Date: "2026-01-05", Counts: map[string]int{}, Ideal: &ideal}
	data, err = json.Marshal(withIdeal)
	if err != nil {
		t.Fatalf("marshal BurnDownPoint: %v", err)
	}
	if !strings.Contains(string(data), `"ideal":4.5`) {
		t.Fatalf("BurnDownPoint JSON missing ideal value: %s", data)
	}
}
