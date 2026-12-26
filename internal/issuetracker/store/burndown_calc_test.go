package store

import (
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func bdStrPtr(v string) *string { return &v }

func bdEvent(issueID, at, kind, from, to string) models.IssueEvent {
	return models.IssueEvent{IssueID: issueID, At: at, Kind: kind, FromValue: from, ToValue: to}
}

func bdIssue(id, ident, teamID, state, kind, created string) models.Issue {
	return models.Issue{
		ID:         id,
		Identifier: ident,
		TeamID:     teamID,
		State:      state,
		Kind:       kind,
		CreatedAt:  created,
	}
}

func bdOpenIssues(prefix, teamID, created string, n int) []models.Issue {
	issues := make([]models.Issue, 0, n)
	for i := 0; i < n; i++ {
		id := prefix + string(rune('a'+i))
		issues = append(issues, bdIssue(id, "T-"+id, teamID, models.StateTodo, "feature", created))
	}
	return issues
}

func assertInScope(t *testing.T, data ChartData, issue models.Issue, day string, want bool) {
	t.Helper()
	if got := IssueInScopeOnDay(data, issue, day); got != want {
		t.Errorf("IssueInScopeOnDay(%s, %s) = %v, want %v", issue.ID, day, got, want)
	}
}

func TestCountingScopeOnDay(t *testing.T) {
	events := []models.IssueEvent{
		bdEvent("i1", "2026-01-01 10:00:00", models.EventTagAdd, "", "a"),
		bdEvent("i1", "2026-01-02 10:00:00", models.EventTagAdd, "", "b"),
		bdEvent("i1", "2026-01-03 10:00:00", models.EventTagRemove, "b", ""),
		bdEvent("i2", "2026-01-01 10:00:00", models.EventTagAdd, "", "a"),
		bdEvent("i2", "2026-01-01 11:00:00", models.EventTagAdd, "", "b"),
		bdEvent("i2", "2026-01-02 10:00:00", models.EventTagAdd, "", "x"),
		bdEvent("i2", "2026-01-03 10:00:00", models.EventTagRemove, "x", ""),
		bdEvent("i5", "2026-01-01 10:00:00", models.EventStory, "", "s1"),
		bdEvent("i5", "2026-01-02 10:00:00", models.EventStory, "s1", "s2"),
		bdEvent("i7", "2026-01-01 10:00:00", models.EventStory, "", "s1"),
		bdEvent("i7", "2026-01-02 10:00:00", models.EventStory, "s1", ""),
		bdEvent("i8", "2026-01-01 10:00:00", models.EventStory, "", "s2"),
		bdEvent("i8", "2026-01-02 10:00:00", models.EventStory, "s2", "s1"),
		bdEvent("i9", "2026-01-01 10:00:00", models.EventStory, "", "s2"),
		bdEvent("i10", "2026-01-01 10:00:00", models.EventStory, "", "s3"),
	}
	issues := []models.Issue{
		bdIssue("i1", "T-1", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i2", "T-2", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i3", "T-3", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i4", "T-4", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i5", "T-5", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i6", "T-6", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i7", "T-7", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i8", "T-8", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i9", "T-9", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("i10", "T-10", "t1", models.StateTodo, "feature", "2026-01-01"),
	}
	stories := []models.Story{
		{ID: "s1", EpicID: bdStrPtr("e1")},
		{ID: "s2", EpicID: bdStrPtr("e2")},
		{ID: "s3"},
	}

	t.Run("include all over time", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", IncludeTagIDs: []string{"a", "b"}, ExcludeTagIDs: []string{"x"}}
		data := ChartData{Chart: chart, Issues: issues, Events: events}
		assertInScope(t, data, issues[0], "2026-01-01", false)
		assertInScope(t, data, issues[0], "2026-01-02", true)
		assertInScope(t, data, issues[0], "2026-01-03", false)
	})

	t.Run("exclude tag over time", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", IncludeTagIDs: []string{"a", "b"}, ExcludeTagIDs: []string{"x"}}
		data := ChartData{Chart: chart, Issues: issues, Events: events}
		assertInScope(t, data, issues[1], "2026-01-01", true)
		assertInScope(t, data, issues[1], "2026-01-02", false)
		assertInScope(t, data, issues[1], "2026-01-03", true)
	})

	t.Run("include any", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", IncludeTagIDs: []string{"a", "b"}, IncludeMode: "any"}
		data := ChartData{Chart: chart, Issues: issues, Events: events}
		assertInScope(t, data, issues[0], "2026-01-01", true)
		assertInScope(t, data, issues[0], "2026-01-03", true)
		assertInScope(t, data, issues[2], "2026-01-03", false)
	})

	t.Run("empty include matches all and team filters", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1"}
		data := ChartData{Chart: chart, Issues: issues, Events: events}
		assertInScope(t, data, issues[2], "2026-01-03", true)
		other := bdIssue("o1", "O-1", "t2", models.StateTodo, "feature", "2026-01-01")
		assertInScope(t, data, other, "2026-01-03", false)
	})

	t.Run("story filter over time", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", StoryID: bdStrPtr("s1")}
		data := ChartData{Chart: chart, Issues: issues, Events: events}
		assertInScope(t, data, issues[4], "2026-01-01", true)
		assertInScope(t, data, issues[4], "2026-01-02", false)
		assertInScope(t, data, issues[5], "2026-01-02", false)
		assertInScope(t, data, issues[6], "2026-01-01", true)
		assertInScope(t, data, issues[6], "2026-01-02", false)
	})

	t.Run("epic filter uses current stories", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", EpicID: bdStrPtr("e1")}
		data := ChartData{Chart: chart, Issues: issues, Events: events, Stories: stories}
		assertInScope(t, data, issues[7], "2026-01-01", false)
		assertInScope(t, data, issues[7], "2026-01-02", true)
		assertInScope(t, data, issues[8], "2026-01-02", false)
		assertInScope(t, data, issues[9], "2026-01-02", false)
	})

	t.Run("story wins over epic", func(t *testing.T) {
		chart := models.BurnDownChart{TeamID: "t1", StoryID: bdStrPtr("s1"), EpicID: bdStrPtr("e2")}
		data := ChartData{Chart: chart, Issues: issues, Events: events, Stories: stories}
		assertInScope(t, data, issues[7], "2026-01-01", false)
		assertInScope(t, data, issues[7], "2026-01-02", true)
	})
}

func TestCountingOpenOnDay(t *testing.T) {
	tests := []struct {
		name  string
		issue models.Issue
		day   string
		want  bool
	}{
		{
			name:  "open issue before creation",
			issue: bdIssue("i", "T-1", "t1", models.StateTodo, "feature", "2026-01-05"),
			day:   "2026-01-04",
			want:  false,
		},
		{
			name:  "open issue on creation day",
			issue: bdIssue("i", "T-1", "t1", models.StateInProgress, "feature", "2026-01-05"),
			day:   "2026-01-05",
			want:  true,
		},
		{
			name: "completed issue open before completion",
			issue: func() models.Issue {
				i := bdIssue("i", "T-1", "t1", models.StateCompleted, "feature", "2026-01-01")
				i.CompletedAt = "2026-01-05 12:00:00"
				return i
			}(),
			day:  "2026-01-04",
			want: true,
		},
		{
			name: "completed issue closed on completion day",
			issue: func() models.Issue {
				i := bdIssue("i", "T-1", "t1", models.StateCompleted, "feature", "2026-01-01")
				i.CompletedAt = "2026-01-05 12:00:00"
				return i
			}(),
			day:  "2026-01-05",
			want: false,
		},
		{
			name: "canceled issue open before cancel day",
			issue: func() models.Issue {
				i := bdIssue("i", "T-1", "t1", models.StateCanceled, "feature", "2026-01-01")
				i.CanceledAt = "2026-01-06 09:00:00"
				return i
			}(),
			day:  "2026-01-04",
			want: true,
		},
		{
			name: "canceled issue closed on cancel day",
			issue: func() models.Issue {
				i := bdIssue("i", "T-1", "t1", models.StateCanceled, "feature", "2026-01-01")
				i.CanceledAt = "2026-01-06 09:00:00"
				return i
			}(),
			day:  "2026-01-06",
			want: false,
		},
		{
			name: "reopened issue counts every day",
			issue: func() models.Issue {
				i := bdIssue("i", "T-1", "t1", models.StateTodo, "feature", "2026-01-01")
				i.CompletedAt = "2026-01-03 09:00:00"
				return i
			}(),
			day:  "2026-01-10",
			want: true,
		},
		{
			name:  "closed issue with neither date never open",
			issue: bdIssue("i", "T-1", "t1", models.StateCompleted, "feature", "2026-01-01"),
			day:   "2026-01-10",
			want:  false,
		},
		{
			name:  "canceled issue with neither date never open",
			issue: bdIssue("i", "T-1", "t1", models.StateCanceled, "feature", "2026-01-01"),
			day:   "2026-01-01",
			want:  false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := IssueOpenOnDay(tc.issue, tc.day); got != tc.want {
				t.Errorf("IssueOpenOnDay(%s) = %v, want %v", tc.day, got, tc.want)
			}
		})
	}
}

func TestCountingDayCounts(t *testing.T) {
	chart := models.BurnDownChart{
		TeamID:         "t1",
		ParkTagIDs:     []string{"park"},
		GateTagID:      "gate",
		GateSplitTagID: "split",
		GateHoldTagID:  "hold",
	}
	issues := []models.Issue{
		bdIssue("p4none", "T-1", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("p4park", "T-2", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("p3none", "T-3", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("p3park", "T-4", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("bugpark", "T-5", "t1", models.StateTodo, "bug", "2026-01-01"),
		bdIssue("gatesplit", "T-6", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("gatehold", "T-7", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("gateonly", "T-8", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("plain", "T-9", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("priochange", "T-10", "t1", models.StateTodo, "feature", "2026-01-01"),
	}
	events := []models.IssueEvent{
		bdEvent("p4none", "2026-01-02 09:00:00", models.EventPriority, "0", "4"),
		bdEvent("p4park", "2026-01-02 09:00:00", models.EventPriority, "0", "4"),
		bdEvent("p4park", "2026-01-11 09:00:00", models.EventTagAdd, "", "park"),
		bdEvent("p3none", "2026-01-02 09:00:00", models.EventPriority, "0", "3"),
		bdEvent("p3park", "2026-01-02 09:00:00", models.EventPriority, "0", "3"),
		bdEvent("p3park", "2026-01-01 09:00:00", models.EventTagAdd, "", "park"),
		bdEvent("bugpark", "2026-01-01 09:00:00", models.EventTagAdd, "", "park"),
		bdEvent("gatesplit", "2026-01-01 09:00:00", models.EventTagAdd, "", "gate"),
		bdEvent("gatesplit", "2026-01-01 09:00:00", models.EventTagAdd, "", "split"),
		bdEvent("gatehold", "2026-01-01 09:00:00", models.EventTagAdd, "", "gate"),
		bdEvent("gatehold", "2026-01-01 09:00:00", models.EventTagAdd, "", "hold"),
		bdEvent("gateonly", "2026-01-01 09:00:00", models.EventTagAdd, "", "gate"),
		bdEvent("priochange", "2026-01-13 09:00:00", models.EventPriority, "0", "4"),
	}
	data := ChartData{Chart: chart, Issues: issues, Events: events}

	allKeys := []string{"open", "urgentRaw", "urgentReal", "highRaw", "highReal", "bugs", "mustFix", "gateActive", "gateParked", "gateSplit"}

	got := AllCountsOnDay(data, "2026-01-10")
	if len(got) != len(allKeys) {
		t.Fatalf("AllCountsOnDay returned %d keys, want %d", len(got), len(allKeys))
	}
	want := map[string]int{
		"open":       10,
		"urgentRaw":  2,
		"urgentReal": 2,
		"highRaw":    2,
		"highReal":   1,
		"bugs":       1,
		"mustFix":    4,
		"gateActive": 1,
		"gateParked": 1,
		"gateSplit":  1,
	}
	for _, key := range allKeys {
		if got[key] != want[key] {
			t.Errorf("2026-01-10 %s = %d, want %d", key, got[key], want[key])
		}
	}

	got = AllCountsOnDay(data, "2026-01-11")
	wantUrgentReal := 1
	wantMustFix := 3
	if got["urgentRaw"] != 2 || got["urgentReal"] != wantUrgentReal {
		t.Errorf("2026-01-11 urgent raw/real = %d/%d, want 2/%d", got["urgentRaw"], got["urgentReal"], wantUrgentReal)
	}
	if got["mustFix"] != wantMustFix {
		t.Errorf("2026-01-11 mustFix = %d, want %d", got["mustFix"], wantMustFix)
	}

	got = AllCountsOnDay(data, "2026-01-12")
	if got["urgentReal"] != 1 || got["mustFix"] != 3 {
		t.Errorf("2026-01-12 urgentReal/mustFix = %d/%d, want 1/3", got["urgentReal"], got["mustFix"])
	}

	got = AllCountsOnDay(data, "2026-01-13")
	if got["urgentRaw"] != 3 || got["urgentReal"] != 2 || got["mustFix"] != 4 {
		t.Errorf("2026-01-13 urgentRaw/urgentReal/mustFix = %d/%d/%d, want 3/2/4", got["urgentRaw"], got["urgentReal"], got["mustFix"])
	}

	zeroChart := models.BurnDownChart{TeamID: "t1"}
	zeroData := ChartData{Chart: zeroChart, Issues: []models.Issue{bdIssue("g1", "T-1", "t1", models.StateTodo, "feature", "2026-01-01")}}
	got = AllCountsOnDay(zeroData, "2026-01-10")
	for _, key := range allKeys {
		wantZero := 0
		if key == "open" {
			wantZero = 1
		}
		if got[key] != wantZero {
			t.Errorf("no gate config %s = %d, want %d", key, got[key], wantZero)
		}
	}
	if _, ok := got["gateActive"]; !ok {
		t.Errorf("missing gateActive key")
	}
}

func TestCountingChurn(t *testing.T) {
	chart := models.BurnDownChart{
		TeamID:   "t1",
		SeedDate: "2026-01-05",
		Churn: []models.BurnDownChurn{
			{TagID: "z", Nature: "out"},
			{TagID: "c", Nature: "unused"},
			{TagID: "a", Nature: "in"},
			{TagID: "b", Nature: "in"},
		},
	}
	issues := []models.Issue{
		bdIssue("iBefore", "T-1", "t1", models.StateTodo, "feature", "2026-01-04"),
		bdIssue("iSeed", "T-2", "t1", models.StateTodo, "feature", "2026-01-05"),
		bdIssue("i3", "T-3", "t1", models.StateTodo, "feature", "2026-01-06"),
		bdIssue("i4", "T-4", "t1", models.StateTodo, "feature", "2026-01-07"),
		bdIssue("i5", "T-5", "t1", models.StateTodo, "feature", "2026-01-08"),
		bdIssue("i6", "T-6", "t1", models.StateTodo, "feature", "2026-01-08"),
		bdIssue("iFuture", "T-7", "t1", models.StateTodo, "feature", "2026-01-10"),
		bdIssue("iOut", "T-8", "t2", models.StateTodo, "feature", "2026-01-06"),
		bdIssue("iRemoved", "T-9", "t1", models.StateTodo, "feature", "2026-01-06"),
	}
	events := []models.IssueEvent{
		bdEvent("iBefore", "2026-01-04 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("iSeed", "2026-01-05 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("i3", "2026-01-06 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("i3", "2026-01-06 09:00:00", models.EventTagAdd, "", "b"),
		bdEvent("i4", "2026-01-07 09:00:00", models.EventTagAdd, "", "b"),
		bdEvent("i5", "2026-01-08 09:00:00", models.EventTagAdd, "", "z"),
		bdEvent("i5", "2026-01-08 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("iFuture", "2026-01-10 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("iOut", "2026-01-06 09:00:00", models.EventTagAdd, "", "a"),
		bdEvent("iRemoved", "2026-01-06 09:00:00", models.EventTagAdd, "", "b"),
		bdEvent("iRemoved", "2026-01-08 09:00:00", models.EventTagRemove, "b", ""),
	}
	data := ChartData{Chart: chart, Issues: issues, Events: events}

	got := ChurnOnDay(data, "2026-01-09")
	want := []models.BurnDownChurnCount{
		{TagID: "z", Nature: "out", Count: 1},
		{TagID: "a", Nature: "in", Count: 1},
		{TagID: "b", Nature: "in", Count: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("ChurnOnDay(01-09) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ChurnOnDay(01-09)[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	got = ChurnOnDay(data, "2026-01-07")
	want = []models.BurnDownChurnCount{
		{TagID: "a", Nature: "in", Count: 1},
		{TagID: "b", Nature: "in", Count: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("ChurnOnDay(01-07) = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("ChurnOnDay(01-07)[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	got = ChurnOnDay(data, "2026-01-05")
	if got == nil || len(got) != 0 {
		t.Errorf("ChurnOnDay(seed day) = %v, want empty non-nil slice", got)
	}

	emptyChart := chart
	emptyChart.SeedDate = ""
	emptyData := ChartData{Chart: emptyChart, Issues: issues, Events: events}
	got = ChurnOnDay(emptyData, "2026-01-09")
	if got == nil || len(got) != 0 {
		t.Errorf("ChurnOnDay(empty seed) = %v, want empty non-nil slice", got)
	}
}

func assertIdeal(t *testing.T, data ChartData, day string, want *float64) {
	t.Helper()
	got := IdealOnDay(data, day)
	if want == nil {
		if got != nil {
			t.Errorf("IdealOnDay(%s) = %v, want nil", day, *got)
		}
		return
	}
	if got == nil {
		t.Errorf("IdealOnDay(%s) = nil, want %v", day, *want)
		return
	}
	if *got != *want {
		t.Errorf("IdealOnDay(%s) = %v, want %v", day, *got, *want)
	}
}

func TestCountingIdealLine(t *testing.T) {
	issues := bdOpenIssues("start", "t1", "2026-01-01", 10)
	chart := models.BurnDownChart{
		TeamID:    "t1",
		StartDate: "2026-01-01",
		DueDate:   "2026-01-04",
	}
	data := ChartData{Chart: chart, Issues: issues}

	assertIdeal(t, data, "2025-12-31", nil)
	assertIdeal(t, data, "2026-01-05", nil)
	assertIdeal(t, data, "2026-01-04", floatPtr(0))
	assertIdeal(t, data, "2026-01-01", floatPtr(10))
	assertIdeal(t, data, "2026-01-02", floatPtr(6.67))
	assertIdeal(t, data, "2026-01-03", floatPtr(3.33))

	noIdealChart := chart
	noIdealChart.Lines = []string{"open"}
	assertIdeal(t, ChartData{Chart: noIdealChart, Issues: issues}, "2026-01-02", nil)

	withIdealChart := chart
	withIdealChart.Lines = []string{"open", "ideal"}
	assertIdeal(t, ChartData{Chart: withIdealChart, Issues: issues}, "2026-01-02", floatPtr(6.67))

	weekendChart := models.BurnDownChart{
		TeamID:    "t1",
		StartDate: "2026-01-02",
		DueDate:   "2026-01-13",
	}
	weekendData := ChartData{
		Chart:        weekendChart,
		SkipWeekends: true,
		Issues:       bdOpenIssues("wk", "t1", "2026-01-02", 7),
	}
	assertIdeal(t, weekendData, "2026-01-03", floatPtr(7))
	assertIdeal(t, weekendData, "2026-01-04", floatPtr(7))
	assertIdeal(t, weekendData, "2026-01-05", floatPtr(6))
	assertIdeal(t, weekendData, "2026-01-06", floatPtr(5))
	assertIdeal(t, weekendData, "2026-01-12", floatPtr(1))
	assertIdeal(t, weekendData, "2026-01-13", floatPtr(0))

	saturdayChart := models.BurnDownChart{
		TeamID:    "t1",
		StartDate: "2026-01-03",
		DueDate:   "2026-01-10",
	}
	saturdayData := ChartData{
		Chart:        saturdayChart,
		SkipWeekends: true,
		Issues:       bdOpenIssues("sat", "t1", "2026-01-03", 10),
	}
	assertIdeal(t, saturdayData, "2026-01-03", floatPtr(10))
	assertIdeal(t, saturdayData, "2026-01-04", floatPtr(10))
	assertIdeal(t, saturdayData, "2026-01-05", floatPtr(8))
	assertIdeal(t, saturdayData, "2026-01-10", floatPtr(0))

	zeroSpanChart := models.BurnDownChart{
		TeamID:    "t1",
		StartDate: "2026-01-03",
		DueDate:   "2026-01-04",
	}
	zeroSpanData := ChartData{
		Chart:        zeroSpanChart,
		SkipWeekends: true,
		Issues:       bdOpenIssues("zs", "t1", "2026-01-03", 10),
	}
	assertIdeal(t, zeroSpanData, "2026-01-03", floatPtr(0))
}

func TestCountingMovedIssues(t *testing.T) {
	chart := models.BurnDownChart{
		TeamID:        "t1",
		ExcludeTagIDs: []string{"x"},
	}
	issues := []models.Issue{
		bdIssue("ib", "T-10", "t1", models.StateTodo, "feature", "2026-01-05 09:00:00"),
		bdIssue("c2", "T-2", "t1", models.StateTodo, "feature", "2026-01-05 10:00:00"),
		bdIssue("c1", "T-2", "t1", models.StateTodo, "feature", "2026-01-05 08:00:00"),
		bdIssue("closeCompleted", "T-3", "t1", models.StateCompleted, "feature", "2026-01-01"),
		bdIssue("closeCanceled", "T-4", "t1", models.StateCanceled, "feature", "2026-01-01"),
		bdIssue("double", "T-5", "t1", models.StateCompleted, "feature", "2026-01-01"),
		bdIssue("reopen1", "T-6", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("reopen2", "T-7", "t1", models.StateTodo, "feature", "2026-01-01"),
		bdIssue("reopenToCanceled", "T-8", "t1", models.StateCanceled, "feature", "2026-01-01"),
		bdIssue("closedOtherDay", "T-9", "t1", models.StateCompleted, "feature", "2026-01-01"),
		bdIssue("otherTeam", "T-1", "t2", models.StateTodo, "feature", "2026-01-05"),
		bdIssue("outOfScope", "T-0", "t1", models.StateTodo, "feature", "2026-01-05"),
	}
	events := []models.IssueEvent{
		bdEvent("closeCompleted", "2026-01-05 11:00:00", models.EventState, models.StateTodo, models.StateCompleted),
		bdEvent("closeCanceled", "2026-01-05 11:00:00", models.EventState, models.StateInProgress, models.StateCanceled),
		bdEvent("double", "2026-01-05 08:00:00", models.EventState, models.StateTodo, models.StateCompleted),
		bdEvent("double", "2026-01-05 09:00:00", models.EventState, models.StateCompleted, models.StateCanceled),
		bdEvent("reopen1", "2026-01-05 12:00:00", models.EventState, models.StateCompleted, models.StateInProgress),
		bdEvent("reopen2", "2026-01-05 12:00:00", models.EventState, models.StateCanceled, models.StateTodo),
		bdEvent("reopenToCanceled", "2026-01-05 12:00:00", models.EventState, models.StateCompleted, models.StateCanceled),
		bdEvent("closedOtherDay", "2026-01-04 12:00:00", models.EventState, models.StateTodo, models.StateCompleted),
		bdEvent("outOfScope", "2026-01-05 09:00:00", models.EventTagAdd, "", "x"),
	}
	data := ChartData{Chart: chart, Issues: issues, Events: events}

	created, closed, reopened := MovedOnDay(data, "2026-01-05")
	wantCreated := []string{"T-10", "T-2", "T-2"}
	if len(created) != len(wantCreated) {
		t.Fatalf("created = %+v, want %v", created, wantCreated)
	}
	for i, ident := range wantCreated {
		if created[i].Identifier != ident {
			t.Errorf("created[%d].Identifier = %s, want %s", i, created[i].Identifier, ident)
		}
	}
	if created[1].ID != "c1" || created[2].ID != "c2" {
		t.Errorf("created IDs = %s,%s, want c1,c2", created[1].ID, created[2].ID)
	}

	wantClosed := []string{"T-3", "T-4", "T-5", "T-8"}
	if len(closed) != len(wantClosed) {
		t.Fatalf("closed = %+v, want %v", closed, wantClosed)
	}
	for i, ident := range wantClosed {
		if closed[i].Identifier != ident {
			t.Errorf("closed[%d].Identifier = %s, want %s", i, closed[i].Identifier, ident)
		}
	}

	wantReopened := []string{"T-6", "T-7"}
	if len(reopened) != len(wantReopened) {
		t.Fatalf("reopened = %+v, want %v", reopened, wantReopened)
	}
	for i, ident := range wantReopened {
		if reopened[i].Identifier != ident {
			t.Errorf("reopened[%d].Identifier = %s, want %s", i, reopened[i].Identifier, ident)
		}
	}

	created, closed, reopened = MovedOnDay(data, "2026-02-01")
	if created == nil || closed == nil || reopened == nil {
		t.Errorf("empty moved lists must be non-nil: %v %v %v", created, closed, reopened)
	}
	if len(created) != 0 || len(closed) != 0 || len(reopened) != 0 {
		t.Errorf("expected no moves on 2026-02-01, got %d/%d/%d", len(created), len(closed), len(reopened))
	}
}

func TestCountingLineSelection(t *testing.T) {
	chart := models.BurnDownChart{
		TeamID:    "t1",
		StartDate: "2026-01-01",
		DueDate:   "2026-01-04",
	}
	issues := []models.Issue{
		bdIssue("i1", "T-1", "t1", models.StateTodo, "bug", "2026-01-01"),
		bdIssue("i2", "T-2", "t1", models.StateTodo, "feature", "2026-01-01"),
	}
	chart.Lines = []string{"open", "bugs", "ideal"}
	got := CountsOnDay(ChartData{Chart: chart, Issues: issues}, "2026-01-02")
	if got == nil {
		t.Fatal("CountsOnDay returned nil map")
	}
	if len(got) != 2 || got["open"] != 2 || got["bugs"] != 1 {
		t.Errorf("CountsOnDay subset = %v, want open=2 bugs=1 only", got)
	}
	if _, ok := got["ideal"]; ok {
		t.Errorf("CountsOnDay must not include ideal key")
	}
	if IdealOnDay(ChartData{Chart: chart, Issues: issues}, "2026-01-02") == nil {
		t.Errorf("IdealOnDay should be non-nil when ideal is listed")
	}

	chart.Lines = nil
	got = CountsOnDay(ChartData{Chart: chart, Issues: issues}, "2026-01-02")
	if len(got) != 10 {
		t.Errorf("CountsOnDay all lines returned %d keys, want 10", len(got))
	}
	if _, ok := got["ideal"]; ok {
		t.Errorf("CountsOnDay all lines must not include ideal key")
	}

	chart.Lines = []string{"ideal"}
	got = CountsOnDay(ChartData{Chart: chart, Issues: issues}, "2026-01-02")
	if got == nil || len(got) != 0 {
		t.Errorf("CountsOnDay ideal-only = %v, want empty non-nil map", got)
	}

	chart.Lines = []string{"open"}
	if IdealOnDay(ChartData{Chart: chart, Issues: issues}, "2026-01-02") != nil {
		t.Errorf("IdealOnDay should be nil when ideal is not listed")
	}
}

func TestCountingDayRangeCap(t *testing.T) {
	parsed, err := ParseDay("2026-02-28")
	if err != nil {
		t.Fatalf("ParseDay valid date error: %v", err)
	}
	wantDay := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	if !parsed.Equal(wantDay) || parsed.Location() != time.UTC {
		t.Errorf("ParseDay = %v, want %v UTC", parsed, wantDay)
	}
	for _, bad := range []string{"", "2026-2-28", "2026-02-30", "2026-13-01", "2026-02-28T00:00:00Z", "20260228", "2026/02/28"} {
		if _, err := ParseDay(bad); err == nil {
			t.Errorf("ParseDay(%q) = nil error, want error", bad)
		}
	}

	start := "2020-01-01"
	capDate, _ := ParseDay(start)
	capDate = capDate.AddDate(0, 0, 1826)
	chart := models.BurnDownChart{StartDate: start, DueDate: "2025-01-01"}
	days := DayRange(chart, "2020-01-01")
	if len(days) != 1827 {
		t.Fatalf("DayRange capped length = %d, want 1827", len(days))
	}
	if days[0] != start {
		t.Errorf("DayRange first = %s, want %s", days[0], start)
	}
	if days[len(days)-1] != capDate.Format("2006-01-02") {
		t.Errorf("DayRange last = %s, want %s", days[len(days)-1], capDate.Format("2006-01-02"))
	}

	short := models.BurnDownChart{StartDate: "2026-01-01", DueDate: "2026-01-05"}
	days = DayRange(short, "2026-01-03")
	if len(days) != 5 || days[4] != "2026-01-05" {
		t.Errorf("DayRange due later = %v, want 5 days ending 2026-01-05", days)
	}
	days = DayRange(short, "2026-01-07")
	if len(days) != 7 || days[6] != "2026-01-07" {
		t.Errorf("DayRange today later = %v, want 7 days ending 2026-01-07", days)
	}
	dueEarly := models.BurnDownChart{StartDate: "2026-01-01", DueDate: "2026-01-02"}
	days = DayRange(dueEarly, "2026-01-04")
	if len(days) != 4 || days[3] != "2026-01-04" {
		t.Errorf("DayRange today after due = %v, want 4 days ending 2026-01-04", days)
	}
}
