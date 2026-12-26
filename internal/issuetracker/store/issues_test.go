package store

import (
	"path/filepath"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func newIssueTestStore(t *testing.T) *Store {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return New(database)
}

func strPtr(v string) *string { return &v }
func intPtr(v int) *int       { return &v }

func TestCreateIssueRecordsEvents(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	tag1, err := st.CreateTag("bug", "")
	if err != nil {
		t.Fatal(err)
	}
	tag2, err := st.CreateTag("ui", "")
	if err != nil {
		t.Fatal(err)
	}
	story, err := st.CreateStory(StoryInput{TeamID: &team.ID, Title: strPtr("Story one")})
	if err != nil {
		t.Fatal(err)
	}

	tags := []string{tag1.ID, tag2.ID}
	issue, err := st.CreateIssue(IssueInput{
		TeamID:   &team.ID,
		Title:    strPtr("Record events"),
		Priority: intPtr(2),
		StoryID:  &story.ID,
		TagIDs:   &tags,
	})
	if err != nil {
		t.Fatal(err)
	}

	events, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind, from, to string
	}{
		{models.EventCreated, "", ""},
		{models.EventState, "", models.StateBacklog},
		{models.EventPriority, "", "2"},
		{models.EventStory, "", story.ID},
		{models.EventTagAdd, "", tag1.ID},
		{models.EventTagAdd, "", tag2.ID},
	}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(events), len(want), events)
	}
	for idx, w := range want {
		e := events[idx]
		if e.Kind != w.kind || e.FromValue != w.from || e.ToValue != w.to {
			t.Errorf("event %d = %s %q->%q, want %s %q->%q",
				idx, e.Kind, e.FromValue, e.ToValue, w.kind, w.from, w.to)
		}
		if e.Actor != "" {
			t.Errorf("event %d actor = %q, want empty", idx, e.Actor)
		}
		if e.Approximate {
			t.Errorf("event %d is approximate, want false", idx)
		}
	}
}

func TestUpdateIssueRecordsOnlyChangedEvents(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	tag1, err := st.CreateTag("bug", "")
	if err != nil {
		t.Fatal(err)
	}
	tag2, err := st.CreateTag("ui", "")
	if err != nil {
		t.Fatal(err)
	}
	story1, err := st.CreateStory(StoryInput{TeamID: &team.ID, Title: strPtr("Story one")})
	if err != nil {
		t.Fatal(err)
	}
	story2, err := st.CreateStory(StoryInput{TeamID: &team.ID, Title: strPtr("Story two")})
	if err != nil {
		t.Fatal(err)
	}

	oldTags := []string{tag1.ID}
	issue, err := st.CreateIssue(IssueInput{
		TeamID:  &team.ID,
		Title:   strPtr("Before"),
		StoryID: &story1.ID,
		TagIDs:  &oldTags,
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}

	newTags := []string{tag2.ID}
	if _, err := st.UpdateIssue(issue.ID, IssueInput{
		Title:       strPtr("After"),
		Description: strPtr("Changed description"),
		State:       strPtr(models.StateTodo),
		Priority:    intPtr(3),
		StoryID:     &story2.ID,
		TagIDs:      &newTags,
	}); err != nil {
		t.Fatal(err)
	}

	events, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	added := events[len(created):]
	want := []struct {
		kind, from, to string
	}{
		{models.EventState, models.StateBacklog, models.StateTodo},
		{models.EventPriority, "0", "3"},
		{models.EventStory, story1.ID, story2.ID},
		{models.EventTagRemove, tag1.ID, ""},
		{models.EventTagAdd, "", tag2.ID},
	}
	if len(added) != len(want) {
		t.Fatalf("got %d new events, want %d: %+v", len(added), len(want), added)
	}
	for idx, w := range want {
		e := added[idx]
		if e.Kind != w.kind || e.FromValue != w.from || e.ToValue != w.to {
			t.Errorf("event %d = %s %q->%q, want %s %q->%q",
				idx, e.Kind, e.FromValue, e.ToValue, w.kind, w.from, w.to)
		}
		if e.Actor != "" {
			t.Errorf("event %d actor = %q, want empty", idx, e.Actor)
		}
		if e.Approximate {
			t.Errorf("event %d is approximate, want false", idx)
		}
	}

	if _, err := st.UpdateIssue(issue.ID, IssueInput{
		Title:       strPtr("After again"),
		Description: strPtr("No field changed"),
		State:       strPtr(models.StateTodo),
		Priority:    intPtr(3),
		StoryID:     &story2.ID,
		TagIDs:      &newTags,
	}); err != nil {
		t.Fatal(err)
	}
	again, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(events) {
		t.Fatalf("unchanged update wrote %d extra events: %+v", len(again)-len(events), again[len(events):])
	}
}

func TestIssueCompletedAtAndCanceledAt(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(IssueInput{TeamID: &team.ID, Title: strPtr("Track dates")})
	if err != nil {
		t.Fatal(err)
	}

	latestInto := func(state string) string {
		t.Helper()
		events, err := st.ListIssueEvents(issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		at := ""
		for _, e := range events {
			if e.Kind == models.EventState && e.ToValue == state {
				at = e.At
			}
		}
		return at
	}
	listed := func() models.Issue {
		t.Helper()
		issues, err := st.ListIssues(IssueFilter{TeamID: team.ID})
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range issues {
			if i.ID == issue.ID {
				return i
			}
		}
		t.Fatalf("issue %s not in list", issue.ID)
		return models.Issue{}
	}

	if _, err := st.UpdateIssue(issue.ID, IssueInput{State: strPtr(models.StateCompleted)}); err != nil {
		t.Fatal(err)
	}
	wantCompleted := latestInto(models.StateCompleted)
	if wantCompleted == "" {
		t.Fatal("no completed state event recorded")
	}
	got, err := st.GetIssue(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CompletedAt == "" || got.CompletedAt != wantCompleted {
		t.Errorf("GetIssue CompletedAt = %q, want %q", got.CompletedAt, wantCompleted)
	}
	if got.CanceledAt != "" {
		t.Errorf("GetIssue CanceledAt = %q, want empty", got.CanceledAt)
	}
	entry := listed()
	if entry.CompletedAt != wantCompleted {
		t.Errorf("ListIssues CompletedAt = %q, want %q", entry.CompletedAt, wantCompleted)
	}
	if entry.CanceledAt != "" {
		t.Errorf("ListIssues CanceledAt = %q, want empty", entry.CanceledAt)
	}

	if _, err := st.UpdateIssue(issue.ID, IssueInput{State: strPtr(models.StateTodo)}); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetIssue(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CompletedAt != "" || got.CanceledAt != "" {
		t.Errorf("reopened GetIssue dates = %q, %q, want both empty", got.CompletedAt, got.CanceledAt)
	}
	entry = listed()
	if entry.CompletedAt != "" || entry.CanceledAt != "" {
		t.Errorf("reopened ListIssues dates = %q, %q, want both empty", entry.CompletedAt, entry.CanceledAt)
	}

	if _, err := st.UpdateIssue(issue.ID, IssueInput{State: strPtr(models.StateCanceled)}); err != nil {
		t.Fatal(err)
	}
	wantCanceled := latestInto(models.StateCanceled)
	if wantCanceled == "" {
		t.Fatal("no canceled state event recorded")
	}
	got, err = st.GetIssue(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CanceledAt == "" || got.CanceledAt != wantCanceled {
		t.Errorf("GetIssue CanceledAt = %q, want %q", got.CanceledAt, wantCanceled)
	}
	if got.CompletedAt != "" {
		t.Errorf("GetIssue CompletedAt = %q, want empty", got.CompletedAt)
	}
	entry = listed()
	if entry.CanceledAt != wantCanceled {
		t.Errorf("ListIssues CanceledAt = %q, want %q", entry.CanceledAt, wantCanceled)
	}
	if entry.CompletedAt != "" {
		t.Errorf("ListIssues CompletedAt = %q, want empty", entry.CompletedAt)
	}
}
