package store

import (
	"errors"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

func validBurnDownChartForTest(teamID string) models.BurnDownChart {
	return models.BurnDownChart{
		Name:      "Sprint 1",
		TeamID:    teamID,
		StartDate: "2026-01-01",
		DueDate:   "2026-01-14",
	}
}

func TestBurnDownChartStoreCRUDAndValidation(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	otherTeam, err := st.CreateTeam("OPS", "Operations", "")
	if err != nil {
		t.Fatal(err)
	}
	tag1, err := st.CreateTag("tag-one", "")
	if err != nil {
		t.Fatal(err)
	}
	tag2, err := st.CreateTag("tag-two", "")
	if err != nil {
		t.Fatal(err)
	}
	story, err := st.CreateStory(StoryInput{TeamID: &team.ID, Title: strPtr("Story one")})
	if err != nil {
		t.Fatal(err)
	}
	epic, err := st.CreateEpic(EpicInput{TeamID: &team.ID, Title: strPtr("Epic one")})
	if err != nil {
		t.Fatal(err)
	}

	base := validBurnDownChartForTest(team.ID)
	base.IncludeTagIDs = []string{tag1.ID}
	base.IncludeMode = "any"
	base.ExcludeTagIDs = []string{tag2.ID}
	base.StoryID = &story.ID
	base.SeedDate = "2025-12-15"
	base.ParkTagIDs = []string{tag1.ID}
	base.GateTagID = tag2.ID
	base.GateSplitTagID = tag2.ID
	base.GateHoldTagID = tag2.ID
	base.Churn = []models.BurnDownChurn{{TagID: tag1.ID, Nature: "scope added"}}
	base.Lines = []string{"open", "ideal"}

	created, err := st.CreateBurnDownChart(base)
	if err != nil {
		t.Fatalf("create chart: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("created chart has id 0")
	}
	if created.Name != base.Name || created.TeamID != base.TeamID || created.IncludeMode != "any" {
		t.Errorf("created chart = %+v, want name %q team %q mode any", created, base.Name, base.TeamID)
	}
	if len(created.IncludeTagIDs) != 1 || created.IncludeTagIDs[0] != tag1.ID {
		t.Errorf("includeTagIds = %v, want [%s]", created.IncludeTagIDs, tag1.ID)
	}
	if len(created.ExcludeTagIDs) != 1 || created.ExcludeTagIDs[0] != tag2.ID {
		t.Errorf("excludeTagIds = %v, want [%s]", created.ExcludeTagIDs, tag2.ID)
	}
	if created.StoryID == nil || *created.StoryID != story.ID {
		t.Errorf("storyId = %v, want %q", created.StoryID, story.ID)
	}
	if created.SeedDate != "2025-12-15" {
		t.Errorf("seedDate = %q, want 2025-12-15", created.SeedDate)
	}
	if len(created.Churn) != 1 || created.Churn[0].TagID != tag1.ID || created.Churn[0].Nature != "scope added" {
		t.Errorf("churn = %+v, want one entry for %s", created.Churn, tag1.ID)
	}
	if len(created.Lines) != 2 || created.Lines[0] != "open" || created.Lines[1] != "ideal" {
		t.Errorf("lines = %v, want [open ideal]", created.Lines)
	}

	got, err := st.GetBurnDownChart(created.ID)
	if err != nil {
		t.Fatalf("get chart: %v", err)
	}
	if got.Name != created.Name || len(got.IncludeTagIDs) != 1 || got.GateTagID != tag2.ID {
		t.Errorf("get chart = %+v, want %+v", got, created)
	}

	list, err := st.ListBurnDownCharts()
	if err != nil {
		t.Fatalf("list charts: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list charts = %+v, want one chart with id %d", list, created.ID)
	}

	// Duplicate names are allowed.
	duplicate := validBurnDownChartForTest(team.ID)
	duplicate.Name = base.Name
	second, err := st.CreateBurnDownChart(duplicate)
	if err != nil {
		t.Fatalf("create duplicate name chart: %v", err)
	}
	if second.ID <= created.ID {
		t.Errorf("second id = %d, want greater than %d", second.ID, created.ID)
	}
	list, err = st.ListBurnDownCharts()
	if err != nil {
		t.Fatalf("list charts after duplicate: %v", err)
	}
	if len(list) != 2 || list[0].ID != created.ID || list[1].ID != second.ID {
		t.Errorf("list charts = %+v, want ids %d,%d in order", list, created.ID, second.ID)
	}

	// Defaults: includeMode becomes all, nil slices become empty, empty ids become nil.
	emptyStory := ""
	defaults := validBurnDownChartForTest(team.ID)
	defaults.StoryID = &emptyStory
	defaults.EpicID = &emptyStory
	defaultsChart, err := st.CreateBurnDownChart(defaults)
	if err != nil {
		t.Fatalf("create defaults chart: %v", err)
	}
	if defaultsChart.IncludeMode != "all" {
		t.Errorf("default includeMode = %q, want all", defaultsChart.IncludeMode)
	}
	if defaultsChart.IncludeTagIDs == nil || defaultsChart.ExcludeTagIDs == nil ||
		defaultsChart.ParkTagIDs == nil || defaultsChart.Churn == nil || defaultsChart.Lines == nil {
		t.Errorf("default chart has nil slices: %+v", defaultsChart)
	}
	if len(defaultsChart.IncludeTagIDs) != 0 || len(defaultsChart.ExcludeTagIDs) != 0 ||
		len(defaultsChart.ParkTagIDs) != 0 || len(defaultsChart.Churn) != 0 || len(defaultsChart.Lines) != 0 {
		t.Errorf("default slices not empty: %+v", defaultsChart)
	}
	if defaultsChart.StoryID != nil || defaultsChart.EpicID != nil {
		t.Errorf("empty storyId/epicId not cleared: story %v epic %v", defaultsChart.StoryID, defaultsChart.EpicID)
	}

	// Update replaces the whole definition and may change teamId.
	replacement := validBurnDownChartForTest(otherTeam.ID)
	replacement.Name = "Sprint replaced"
	replacement.IncludeMode = "all"
	replacement.EpicID = &epic.ID
	replacement.Lines = []string{"bugs"}
	updated, err := st.UpdateBurnDownChart(created.ID, replacement)
	if err != nil {
		t.Fatalf("update chart: %v", err)
	}
	if updated.ID != created.ID || updated.Name != "Sprint replaced" || updated.TeamID != otherTeam.ID {
		t.Errorf("updated chart = %+v, want id %d name replaced team %q", updated, created.ID, otherTeam.ID)
	}
	if updated.IncludeMode != "all" || len(updated.IncludeTagIDs) != 0 || updated.StoryID != nil {
		t.Errorf("updated chart kept old fields: %+v", updated)
	}
	if updated.EpicID == nil || *updated.EpicID != epic.ID {
		t.Errorf("updated epicId = %v, want %q", updated.EpicID, epic.ID)
	}
	if len(updated.Lines) != 1 || updated.Lines[0] != "bugs" {
		t.Errorf("updated lines = %v, want [bugs]", updated.Lines)
	}

	// Unknown ids.
	if _, err := st.GetBurnDownChart(999999); !errors.Is(err, ErrBurnDownChartNotFound) {
		t.Errorf("get unknown error = %v, want ErrBurnDownChartNotFound", err)
	}
	if _, err := st.UpdateBurnDownChart(999999, validBurnDownChartForTest(team.ID)); !errors.Is(err, ErrBurnDownChartNotFound) {
		t.Errorf("update unknown error = %v, want ErrBurnDownChartNotFound", err)
	}
	if err := st.DeleteBurnDownChart(999999); !errors.Is(err, ErrBurnDownChartNotFound) {
		t.Errorf("delete unknown error = %v, want ErrBurnDownChartNotFound", err)
	}

	// Validation refusals (R1/R10).
	valid := validBurnDownChartForTest(team.ID)
	valid.IncludeTagIDs = []string{tag1.ID}
	valid.StoryID = &story.ID
	type badCase struct {
		name   string
		mutate func(*models.BurnDownChart)
	}
	cases := []badCase{
		{"empty name", func(c *models.BurnDownChart) { c.Name = "" }},
		{"blank name", func(c *models.BurnDownChart) { c.Name = "   " }},
		{"long name", func(c *models.BurnDownChart) { c.Name = strings.Repeat("a", 201) }},
		{"empty team", func(c *models.BurnDownChart) { c.TeamID = "" }},
		{"unknown team", func(c *models.BurnDownChart) { c.TeamID = "no-team" }},
		{"bad includeMode", func(c *models.BurnDownChart) { c.IncludeMode = "none" }},
		{"story and epic", func(c *models.BurnDownChart) {
			epicID := epic.ID
			c.EpicID = &epicID
		}},
		{"unknown line", func(c *models.BurnDownChart) { c.Lines = []string{"bogus"} }},
		{"empty startDate", func(c *models.BurnDownChart) { c.StartDate = "" }},
		{"bad startDate", func(c *models.BurnDownChart) { c.StartDate = "2026/01/01" }},
		{"empty dueDate", func(c *models.BurnDownChart) { c.DueDate = "" }},
		{"bad dueDate", func(c *models.BurnDownChart) { c.DueDate = "2026-02-30" }},
		{"bad seedDate", func(c *models.BurnDownChart) { c.SeedDate = "yesterday" }},
		{"due before start", func(c *models.BurnDownChart) {
			c.StartDate = "2026-01-10"
			c.DueDate = "2026-01-09"
		}},
		{"due too far", func(c *models.BurnDownChart) {
			c.StartDate = "2020-01-01"
			c.DueDate = "2025-01-02"
		}},
		{"unknown include tag", func(c *models.BurnDownChart) { c.IncludeTagIDs = []string{"no-tag"} }},
		{"empty include tag", func(c *models.BurnDownChart) { c.IncludeTagIDs = []string{""} }},
		{"unknown exclude tag", func(c *models.BurnDownChart) { c.ExcludeTagIDs = []string{"no-tag"} }},
		{"empty exclude tag", func(c *models.BurnDownChart) { c.ExcludeTagIDs = []string{""} }},
		{"unknown park tag", func(c *models.BurnDownChart) { c.ParkTagIDs = []string{"no-tag"} }},
		{"empty park tag", func(c *models.BurnDownChart) { c.ParkTagIDs = []string{""} }},
		{"unknown churn tag", func(c *models.BurnDownChart) {
			c.Churn = []models.BurnDownChurn{{TagID: "no-tag", Nature: "x"}}
		}},
		{"empty churn tag", func(c *models.BurnDownChart) {
			c.Churn = []models.BurnDownChurn{{TagID: "", Nature: "x"}}
		}},
		{"unknown gate tag", func(c *models.BurnDownChart) { c.GateTagID = "no-tag" }},
		{"unknown gate split tag", func(c *models.BurnDownChart) { c.GateSplitTagID = "no-tag" }},
		{"unknown gate hold tag", func(c *models.BurnDownChart) { c.GateHoldTagID = "no-tag" }},
		{"unknown story", func(c *models.BurnDownChart) { c.StoryID = strPtr("no-story") }},
		{"unknown epic", func(c *models.BurnDownChart) {
			c.StoryID = nil
			c.EpicID = strPtr("no-epic")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chart := valid
			tc.mutate(&chart)
			if _, err := st.CreateBurnDownChart(chart); err == nil {
				t.Fatalf("create accepted invalid chart %+v", chart)
			}
			if _, err := st.UpdateBurnDownChart(created.ID, chart); err == nil {
				t.Fatalf("update accepted invalid chart %+v", chart)
			}
		})
	}
	// Boundary: exactly 1826 days apart is accepted.
	boundary := validBurnDownChartForTest(team.ID)
	boundary.StartDate = "2020-01-01"
	boundary.DueDate = "2024-12-31"
	if _, err := st.CreateBurnDownChart(boundary); err != nil {
		t.Errorf("chart 1826 days apart refused: %v", err)
	}

	// A deleted tag stays in the saved definition and the chart still reads.
	tagChart, err := st.CreateBurnDownChart(valid)
	if err != nil {
		t.Fatalf("create chart for deleted tag: %v", err)
	}
	if err := st.DeleteTag(tag1.ID, "u1"); err != nil {
		t.Fatalf("delete tag: %v", err)
	}
	afterDelete, err := st.GetBurnDownChart(tagChart.ID)
	if err != nil {
		t.Fatalf("get chart after tag delete: %v", err)
	}
	if len(afterDelete.IncludeTagIDs) != 1 || afterDelete.IncludeTagIDs[0] != tag1.ID {
		t.Errorf("includeTagIds after tag delete = %v, want [%s]", afterDelete.IncludeTagIDs, tag1.ID)
	}
	day, err := st.BurnDownDay(afterDelete, "2026-01-05")
	if err != nil {
		t.Fatalf("burndown day after tag delete: %v", err)
	}
	if day.Counts == nil || day.Churn == nil || day.Created == nil || day.Closed == nil || day.Reopened == nil {
		t.Errorf("burndown day has nil collections: %+v", day)
	}
	points, err := st.BurnDownDays(afterDelete, "2026-01-10")
	if err != nil {
		t.Fatalf("burndown days after tag delete: %v", err)
	}
	if len(points) == 0 {
		t.Error("burndown days returned no points")
	}

	// Delete the chart.
	if err := st.DeleteBurnDownChart(created.ID); err != nil {
		t.Fatalf("delete chart: %v", err)
	}
	if _, err := st.GetBurnDownChart(created.ID); !errors.Is(err, ErrBurnDownChartNotFound) {
		t.Errorf("get deleted chart error = %v, want ErrBurnDownChartNotFound", err)
	}
}

func TestBurnDownChartDeletedWithTeam(t *testing.T) {
	st := newIssueTestStore(t)
	team, err := st.CreateTeam("ENG", "Engineering", "")
	if err != nil {
		t.Fatal(err)
	}
	otherTeam, err := st.CreateTeam("OPS", "Operations", "")
	if err != nil {
		t.Fatal(err)
	}
	chart, err := st.CreateBurnDownChart(validBurnDownChartForTest(team.ID))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := st.CreateBurnDownChart(validBurnDownChartForTest(otherTeam.ID))
	if err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteTeam(team.ID); err != nil {
		t.Fatalf("delete team: %v", err)
	}
	if _, err := st.GetBurnDownChart(chart.ID); !errors.Is(err, ErrBurnDownChartNotFound) {
		t.Errorf("get chart of deleted team error = %v, want ErrBurnDownChartNotFound", err)
	}
	if _, err := st.GetBurnDownChart(kept.ID); err != nil {
		t.Errorf("chart of other team gone after delete: %v", err)
	}
}
