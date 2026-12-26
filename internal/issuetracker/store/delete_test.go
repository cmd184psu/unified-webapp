package store

import (
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

// findEvents returns the events of one kind, in the order they were recorded.
func findEvents(events []models.IssueEvent, kind string) []models.IssueEvent {
	out := []models.IssueEvent{}
	for _, e := range events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func TestDeleteTagRecordsTagRemoveEvents(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	tag, err := st.CreateTag("bug", "")
	if err != nil {
		t.Fatal(err)
	}
	tags := []string{tag.ID}
	first, err := st.CreateIssue(IssueInput{
		TeamID: &team.ID,
		Title:  strPtr("First tagged issue"),
		TagIDs: &tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateIssue(IssueInput{
		TeamID: &team.ID,
		Title:  strPtr("Second tagged issue"),
		TagIDs: &tags,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteTag(tag.ID, "u1"); err != nil {
		t.Fatal(err)
	}

	for _, issue := range []*models.Issue{first, second} {
		events, err := st.ListIssueEvents(issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		removed := findEvents(events, models.EventTagRemove)
		if len(removed) != 1 {
			t.Fatalf("issue %s has %d tag_remove events, want 1: %+v", issue.ID, len(removed), events)
		}
		e := removed[0]
		if e.FromValue != tag.ID || e.ToValue != "" || e.Actor != "u1" {
			t.Errorf("issue %s tag_remove = from %q to %q actor %q, want from %q to %q actor %q",
				issue.ID, e.FromValue, e.ToValue, e.Actor, tag.ID, "", "u1")
		}
	}
}

func TestDeleteStoryRecordsStoryEvents(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	story, err := st.CreateStory(StoryInput{TeamID: &team.ID, Title: strPtr("Story one")})
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.CreateIssue(IssueInput{
		TeamID:  &team.ID,
		Title:   strPtr("First issue in story"),
		StoryID: &story.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateIssue(IssueInput{
		TeamID:  &team.ID,
		Title:   strPtr("Second issue in story"),
		StoryID: &story.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteStory(story.ID, "u1"); err != nil {
		t.Fatal(err)
	}

	for _, issue := range []*models.Issue{first, second} {
		events, err := st.ListIssueEvents(issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		moved := findEvents(events, models.EventStory)
		if len(moved) != 2 {
			t.Fatalf("issue %s has %d story events, want 2 (create and delete): %+v", issue.ID, len(moved), events)
		}
		e := moved[len(moved)-1]
		if e.FromValue != story.ID || e.ToValue != "" || e.Actor != "u1" {
			t.Errorf("issue %s story event = from %q to %q actor %q, want from %q to %q actor %q",
				issue.ID, e.FromValue, e.ToValue, e.Actor, story.ID, "", "u1")
		}
		got, err := st.GetIssue(issue.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.StoryID != nil && *got.StoryID != "" {
			t.Errorf("issue %s story_id = %q after delete, want cleared", issue.ID, *got.StoryID)
		}
	}
}

func TestDeleteIssueRemovesItsEvents(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	issue, err := st.CreateIssue(IssueInput{
		TeamID: &team.ID,
		Title:  strPtr("Doomed issue"),
	})
	if err != nil {
		t.Fatal(err)
	}
	before, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) == 0 {
		t.Fatal("issue has no events before delete")
	}

	if err := st.DeleteIssue(issue.ID); err != nil {
		t.Fatal(err)
	}

	after, err := st.ListIssueEvents(issue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 0 {
		t.Errorf("issue %s has %d events after delete, want 0", issue.ID, len(after))
	}
}
