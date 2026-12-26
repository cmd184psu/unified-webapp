package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/issuetracker/db"
	"cmd184psu/unified-webapp/internal/issuetracker/models"
	"cmd184psu/unified-webapp/internal/issuetracker/store"
)

// allNonIdealCountKeys are the count keys a chart reports when its lines list
// is empty. "ideal" is never a count key.
var allNonIdealCountKeys = []string{
	"open", "urgentRaw", "urgentReal", "highRaw", "highReal",
	"bugs", "mustFix", "gateActive", "gateParked", "gateSplit",
}

func newBurnDownTestEnv(t *testing.T) (*sql.DB, *store.Store, *http.ServeMux) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "burndown.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	mux := http.NewServeMux()
	New(st, "Unassigned", "unassigned@localhost").Routes(mux)
	return database, st, mux
}

func bdTestToday() string {
	return time.Now().UTC().Format("2006-01-02")
}

func bdTestDay(offset int) string {
	return time.Now().UTC().AddDate(0, 0, offset).Format("2006-01-02")
}

func bdTestAddDays(t *testing.T, day string, days int) string {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", day)
	if err != nil {
		t.Fatalf("parse day %q: %v", day, err)
	}
	return parsed.AddDate(0, 0, days).Format("2006-01-02")
}

func bdTestStrPtr(value string) *string {
	return &value
}

func bdTestTeam(t *testing.T, st *store.Store, key, name string) *models.Team {
	t.Helper()
	team, err := st.CreateTeam(key, name, "")
	if err != nil {
		t.Fatalf("create team %q: %v", key, err)
	}
	return team
}

func bdTestTag(t *testing.T, st *store.Store, name string) *models.Tag {
	t.Helper()
	tag, err := st.CreateTag(name, "")
	if err != nil {
		t.Fatalf("create tag %q: %v", name, err)
	}
	return tag
}

func bdTestChartBody(t *testing.T, chart models.BurnDownChart) string {
	t.Helper()
	raw, err := json.Marshal(chart)
	if err != nil {
		t.Fatalf("encode chart body: %v", err)
	}
	return string(raw)
}

func bdTestChartPath(chartID int64) string {
	return "/api/burndown/charts/" + strconv.FormatInt(chartID, 10)
}

func bdTestDayPath(chartID int64) string {
	return "/api/burndown?chart=" + strconv.FormatInt(chartID, 10)
}

func bdTestStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, context string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s status = %d, want %d: %s", context, rec.Code, want, rec.Body.String())
	}
}

func bdTestRefused(t *testing.T, rec *httptest.ResponseRecorder, want int, context string) {
	t.Helper()
	bdTestStatus(t, rec, want, context)
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("%s body is not JSON: %v (%s)", context, err, rec.Body.String())
	}
	if strings.TrimSpace(payload.Error) == "" {
		t.Errorf("%s has no error message: %s", context, rec.Body.String())
	}
}

func bdTestDecodeChart(t *testing.T, body []byte) models.BurnDownChart {
	t.Helper()
	var chart models.BurnDownChart
	if err := json.Unmarshal(body, &chart); err != nil {
		t.Fatalf("decode chart: %v (body %s)", err, body)
	}
	return chart
}

func bdTestDecodeCharts(t *testing.T, rec *httptest.ResponseRecorder) []models.BurnDownChart {
	t.Helper()
	body := rec.Body.Bytes()
	bdTestStatus(t, rec, http.StatusOK, "GET /api/burndown/charts")
	var charts []models.BurnDownChart
	if err := json.Unmarshal(body, &charts); err != nil {
		t.Fatalf("decode chart list: %v (body %s)", err, body)
	}
	return charts
}

func bdTestDecodeDay(t *testing.T, rec *httptest.ResponseRecorder) models.BurnDownDayResult {
	t.Helper()
	body := rec.Body.Bytes()
	bdTestStatus(t, rec, http.StatusOK, "GET /api/burndown")
	var day models.BurnDownDayResult
	if err := json.Unmarshal(body, &day); err != nil {
		t.Fatalf("decode burndown day: %v (body %s)", err, body)
	}
	return day
}

func bdTestDecodePoints(t *testing.T, rec *httptest.ResponseRecorder) []models.BurnDownPoint {
	t.Helper()
	body := rec.Body.Bytes()
	bdTestStatus(t, rec, http.StatusOK, "GET /api/burndown/days")
	var points []models.BurnDownPoint
	if err := json.Unmarshal(body, &points); err != nil {
		t.Fatalf("decode burndown days: %v (body %s)", err, body)
	}
	return points
}

func bdTestRawField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatalf("decode response object: %v (body %s)", err, body)
	}
	raw, ok := fields[key]
	if !ok {
		t.Fatalf("response has no %q field: %s", key, body)
	}
	return string(raw)
}

func bdTestEmptyList(t *testing.T, body []byte, key string) {
	t.Helper()
	if got := bdTestRawField(t, body, key); got != "[]" {
		t.Errorf("%s = %s, want []", key, got)
	}
}

func bdTestCreateChart(t *testing.T, mux *http.ServeMux, chart models.BurnDownChart) models.BurnDownChart {
	t.Helper()
	rec := serveAs(t, mux, http.MethodPost, "/api/burndown/charts", bdTestChartBody(t, chart))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create chart %q status = %d, want 201: %s", chart.Name, rec.Code, rec.Body.String())
	}
	return bdTestDecodeChart(t, rec.Body.Bytes())
}

func bdTestCreateIssue(t *testing.T, st *store.Store, teamID, title, kind string, tagIDs []string) *models.Issue {
	t.Helper()
	in := store.IssueInput{TeamID: &teamID, Title: &title, Kind: &kind}
	if tagIDs != nil {
		in.TagIDs = &tagIDs
	}
	issue, err := st.CreateIssue(in)
	if err != nil {
		t.Fatalf("create issue %q: %v", title, err)
	}
	return issue
}

func bdTestPatchState(t *testing.T, mux *http.ServeMux, issueID, state string) {
	t.Helper()
	rec := serveAs(t, mux, http.MethodPatch, "/api/issues/"+issueID, `{"state":"`+state+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH issue %s to %q status = %d, want 200: %s", issueID, state, rec.Code, rec.Body.String())
	}
}

// bdTestSetIssueCreatedAt moves an issue's creation to noon on day, so the
// issue exists on earlier burndown days.
func bdTestSetIssueCreatedAt(t *testing.T, database *sql.DB, issueID, day string) {
	t.Helper()
	at := day + " 12:00:00"
	if _, err := database.Exec(`UPDATE issues SET created_at = ? WHERE id = ?`, at, issueID); err != nil {
		t.Fatalf("set created_at of issue %s: %v", issueID, err)
	}
	if _, err := database.Exec(`UPDATE issue_events SET at = ? WHERE issue_id = ? AND kind = ?`,
		at, issueID, models.EventCreated); err != nil {
		t.Fatalf("set created event of issue %s: %v", issueID, err)
	}
}

// bdTestMoveIssueEvents moves all of an issue's events to the morning of day.
func bdTestMoveIssueEvents(t *testing.T, database *sql.DB, issueID, day string) {
	t.Helper()
	if _, err := database.Exec(`UPDATE issue_events SET at = ? WHERE issue_id = ?`, day+" 09:00:00", issueID); err != nil {
		t.Fatalf("move events of issue %s to %s: %v", issueID, day, err)
	}
}

// bdTestInsertStateEvent records a state change on day, for history that the
// HTTP write paths cannot place in the past.
func bdTestInsertStateEvent(t *testing.T, database *sql.DB, issueID, day, from, to string) {
	t.Helper()
	_, err := database.Exec(`INSERT INTO issue_events (id, issue_id, at, kind, from_value, to_value, actor, approximate)
		VALUES (?,?,?,?,?,?,?,0)`,
		store.NewID(), issueID, day+" 10:00:00", models.EventState, from, to, "")
	if err != nil {
		t.Fatalf("insert state event %s->%s on %s for issue %s: %v", from, to, day, issueID, err)
	}
}

func bdTestContainsRef(refs []models.BurnDownIssueRef, issue *models.Issue) bool {
	for _, ref := range refs {
		if ref.ID == issue.ID && ref.Identifier == issue.Identifier && ref.Title == issue.Title {
			return true
		}
	}
	return false
}

func TestChartDefinitionCRUDAndLines(t *testing.T) {
	_, st, mux := newBurnDownTestEnv(t)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	otherTeam := bdTestTeam(t, st, "OPS", "Operations")
	start := bdTestDay(-3)
	due := bdTestDay(3)

	chart := models.BurnDownChart{Name: "Sprint 1", TeamID: team.ID, StartDate: start, DueDate: due}
	rec := serveAs(t, mux, http.MethodPost, "/api/burndown/charts", bdTestChartBody(t, chart))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST chart status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.Bytes()
	created := bdTestDecodeChart(t, body)
	if created.ID <= 0 {
		t.Fatalf("created chart id = %d, want a positive numeric id", created.ID)
	}
	if created.Name != chart.Name || created.TeamID != team.ID {
		t.Errorf("created chart name/team = %q/%q, want %q/%q", created.Name, created.TeamID, chart.Name, team.ID)
	}
	if created.StartDate != start || created.DueDate != due {
		t.Errorf("created chart dates = %q..%q, want %q..%q", created.StartDate, created.DueDate, start, due)
	}
	if created.IncludeMode != "all" {
		t.Errorf("created includeMode = %q, want all", created.IncludeMode)
	}
	for _, key := range []string{"includeTagIds", "excludeTagIds", "parkTagIds", "churn", "lines"} {
		bdTestEmptyList(t, body, key)
	}

	// The definition is listed after creation.
	charts := bdTestDecodeCharts(t, serveAs(t, mux, http.MethodGet, "/api/burndown/charts", ""))
	if len(charts) != 1 || charts[0].ID != created.ID {
		t.Fatalf("chart list = %+v, want the created chart with id %d", charts, created.ID)
	}
	if charts[0].Name != chart.Name || charts[0].TeamID != team.ID {
		t.Errorf("listed chart = %+v, want name %q team %q", charts[0], chart.Name, team.ID)
	}

	// Two charts may share a name.
	second := bdTestCreateChart(t, mux, chart)
	if second.ID == created.ID {
		t.Fatalf("second chart id = %d, want an id different from %d", second.ID, created.ID)
	}
	if second.Name != created.Name {
		t.Errorf("second chart name = %q, want %q", second.Name, created.Name)
	}
	charts = bdTestDecodeCharts(t, serveAs(t, mux, http.MethodGet, "/api/burndown/charts", ""))
	if len(charts) != 2 || charts[0].ID != created.ID || charts[1].ID != second.ID {
		t.Fatalf("chart list = %+v, want ids %d,%d in order", charts, created.ID, second.ID)
	}

	// PUT replaces the whole definition, including name, lines and teamId.
	update := models.BurnDownChart{
		Name:      "Sprint renamed",
		TeamID:    otherTeam.ID,
		StartDate: start,
		DueDate:   due,
		Lines:     []string{"open", "bugs"},
	}
	rec = serveAs(t, mux, http.MethodPut, bdTestChartPath(created.ID), bdTestChartBody(t, update))
	bdTestStatus(t, rec, http.StatusOK, "PUT chart")
	updated := bdTestDecodeChart(t, rec.Body.Bytes())
	if updated.ID != created.ID {
		t.Errorf("updated id = %d, want %d", updated.ID, created.ID)
	}
	if updated.Name != "Sprint renamed" || updated.TeamID != otherTeam.ID {
		t.Errorf("updated chart = %+v, want name %q team %q", updated, "Sprint renamed", otherTeam.ID)
	}
	if len(updated.Lines) != 2 || updated.Lines[0] != "open" || updated.Lines[1] != "bugs" {
		t.Errorf("updated lines = %v, want [open bugs]", updated.Lines)
	}

	// DELETE removes the chart and returns 204.
	rec = serveAs(t, mux, http.MethodDelete, bdTestChartPath(created.ID), "")
	bdTestStatus(t, rec, http.StatusNoContent, "DELETE chart")
	charts = bdTestDecodeCharts(t, serveAs(t, mux, http.MethodGet, "/api/burndown/charts", ""))
	if len(charts) != 1 || charts[0].ID != second.ID {
		t.Fatalf("chart list after delete = %+v, want only id %d", charts, second.ID)
	}

	// Unknown ids are 404 for PUT and DELETE.
	rec = serveAs(t, mux, http.MethodPut, bdTestChartPath(999999), bdTestChartBody(t, update))
	bdTestStatus(t, rec, http.StatusNotFound, "PUT unknown chart")
	rec = serveAs(t, mux, http.MethodDelete, bdTestChartPath(999999), "")
	bdTestStatus(t, rec, http.StatusNotFound, "DELETE unknown chart")

	// Only listed line keys appear in counts; ideal is null when not listed.
	openAndIdeal := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Open and ideal", TeamID: team.ID, StartDate: start, DueDate: due,
		Lines: []string{"open", "ideal"},
	})
	day := bdTestDecodeDay(t, serveAs(t, mux, http.MethodGet, bdTestDayPath(openAndIdeal.ID), ""))
	if _, ok := day.Counts["ideal"]; ok {
		t.Errorf("counts contain ideal: %v", day.Counts)
	}
	if _, ok := day.Counts["open"]; !ok {
		t.Errorf("counts have no open key: %v", day.Counts)
	}
	if len(day.Counts) != 1 {
		t.Errorf("counts = %v, want only the open key", day.Counts)
	}
	if day.Ideal == nil {
		t.Error("ideal = null, want a value when ideal is listed and asof is inside the range")
	}

	openOnly := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Open only", TeamID: team.ID, StartDate: start, DueDate: due,
		Lines: []string{"open"},
	})
	day = bdTestDecodeDay(t, serveAs(t, mux, http.MethodGet, bdTestDayPath(openOnly.ID), ""))
	if len(day.Counts) != 1 {
		t.Errorf("counts = %v, want only the open key", day.Counts)
	}
	if day.Ideal != nil {
		t.Errorf("ideal = %v, want null when ideal is not listed", *day.Ideal)
	}

	// Empty lines means every count key, plus ideal.
	allLines := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "All lines", TeamID: team.ID, StartDate: start, DueDate: due,
	})
	day = bdTestDecodeDay(t, serveAs(t, mux, http.MethodGet, bdTestDayPath(allLines.ID), ""))
	for _, key := range allNonIdealCountKeys {
		if _, ok := day.Counts[key]; !ok {
			t.Errorf("counts have no %q key: %v", key, day.Counts)
		}
	}
	if len(day.Counts) != len(allNonIdealCountKeys) {
		t.Errorf("counts = %v, want %d keys", day.Counts, len(allNonIdealCountKeys))
	}
	if _, ok := day.Counts["ideal"]; ok {
		t.Errorf("counts contain ideal: %v", day.Counts)
	}
	if day.Ideal == nil {
		t.Error("ideal = null, want a value for an empty lines list inside the range")
	}
}

func TestChartValidationRefusals(t *testing.T) {
	_, st, mux := newBurnDownTestEnv(t)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	tag := bdTestTag(t, st, "tag-one")
	storyTitle := "Story one"
	epicTitle := "Epic one"
	story, err := st.CreateStory(store.StoryInput{TeamID: &team.ID, Title: &storyTitle})
	if err != nil {
		t.Fatalf("create story: %v", err)
	}
	epic, err := st.CreateEpic(store.EpicInput{TeamID: &team.ID, Title: &epicTitle})
	if err != nil {
		t.Fatalf("create epic: %v", err)
	}

	start := bdTestDay(-2)
	due := bdTestDay(2)
	fixedStart := "2020-01-01"
	tooFarDue := bdTestAddDays(t, fixedStart, 1827)

	valid := models.BurnDownChart{Name: "Sprint", TeamID: team.ID, StartDate: start, DueDate: due}

	cases := []struct {
		name   string
		mutate func(*models.BurnDownChart)
	}{
		{"empty name", func(c *models.BurnDownChart) { c.Name = "" }},
		{"blank name", func(c *models.BurnDownChart) { c.Name = "   " }},
		{"long name", func(c *models.BurnDownChart) { c.Name = strings.Repeat("a", 201) }},
		{"missing team", func(c *models.BurnDownChart) { c.TeamID = "" }},
		{"unknown team", func(c *models.BurnDownChart) { c.TeamID = "no-team" }},
		{"unknown include tag", func(c *models.BurnDownChart) { c.IncludeTagIDs = []string{"no-tag"} }},
		{"unknown exclude tag", func(c *models.BurnDownChart) { c.ExcludeTagIDs = []string{"no-tag"} }},
		{"unknown park tag", func(c *models.BurnDownChart) { c.ParkTagIDs = []string{"no-tag"} }},
		{"unknown churn tag", func(c *models.BurnDownChart) {
			c.Churn = []models.BurnDownChurn{{TagID: "no-tag", Nature: "scope added"}}
		}},
		{"unknown gate tag", func(c *models.BurnDownChart) { c.GateTagID = "no-tag" }},
		{"unknown gate split tag", func(c *models.BurnDownChart) { c.GateSplitTagID = "no-tag" }},
		{"unknown gate hold tag", func(c *models.BurnDownChart) { c.GateHoldTagID = "no-tag" }},
		{"unknown story", func(c *models.BurnDownChart) { c.StoryID = bdTestStrPtr("no-story") }},
		{"unknown epic", func(c *models.BurnDownChart) { c.EpicID = bdTestStrPtr("no-epic") }},
		{"both story and epic", func(c *models.BurnDownChart) {
			c.StoryID = &story.ID
			c.EpicID = &epic.ID
		}},
		{"bad date format", func(c *models.BurnDownChart) { c.DueDate = "26-12-2026" }},
		{"invalid calendar date", func(c *models.BurnDownChart) { c.StartDate = "2026-02-30" }},
		{"due before start", func(c *models.BurnDownChart) {
			c.StartDate = "2026-01-10"
			c.DueDate = "2026-01-09"
		}},
		{"due too distant", func(c *models.BurnDownChart) {
			c.StartDate = fixedStart
			c.DueDate = tooFarDue
		}},
		{"unknown line", func(c *models.BurnDownChart) { c.Lines = []string{"bogus"} }},
		{"bad include mode", func(c *models.BurnDownChart) { c.IncludeMode = "zzz" }},
	}

	for _, tc := range cases {
		t.Run("post/"+tc.name, func(t *testing.T) {
			chart := valid
			tc.mutate(&chart)
			rec := serveAs(t, mux, http.MethodPost, "/api/burndown/charts", bdTestChartBody(t, chart))
			bdTestRefused(t, rec, http.StatusBadRequest, "POST "+tc.name)
		})
	}

	// The same refusals apply to PUT, on a chart that already exists.
	existing := bdTestCreateChart(t, mux, valid)
	for _, tc := range cases {
		t.Run("put/"+tc.name, func(t *testing.T) {
			chart := valid
			tc.mutate(&chart)
			rec := serveAs(t, mux, http.MethodPut, bdTestChartPath(existing.ID), bdTestChartBody(t, chart))
			bdTestRefused(t, rec, http.StatusBadRequest, "PUT "+tc.name)
		})
	}

	// A valid definition that names the existing tag, story and epic is accepted,
	// so the refusals above are about the mutation, not the base chart.
	accepted := valid
	accepted.IncludeTagIDs = []string{tag.ID}
	accepted.StoryID = &story.ID
	bdTestCreateChart(t, mux, accepted)

	// PUT and DELETE of an unknown numeric id are 404.
	rec := serveAs(t, mux, http.MethodPut, bdTestChartPath(999999), bdTestChartBody(t, valid))
	bdTestStatus(t, rec, http.StatusNotFound, "PUT unknown chart")
	rec = serveAs(t, mux, http.MethodDelete, bdTestChartPath(999999), "")
	bdTestStatus(t, rec, http.StatusNotFound, "DELETE unknown chart")
}

func TestBurndownDayRoute(t *testing.T) {
	database, st, mux := newBurnDownTestEnv(t)
	today := bdTestToday()
	yesterday := bdTestDay(-1)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	bugTag := bdTestTag(t, st, "bug")
	idleTag := bdTestTag(t, st, "idle")

	epicTitle := "Epic one"
	epic, err := st.CreateEpic(store.EpicInput{TeamID: &team.ID, Title: &epicTitle})
	if err != nil {
		t.Fatalf("create epic: %v", err)
	}
	storyTitle := "Story one"
	story, err := st.CreateStory(store.StoryInput{TeamID: &team.ID, EpicID: &epic.ID, Title: &storyTitle})
	if err != nil {
		t.Fatalf("create story: %v", err)
	}

	// issue1: created and open today.
	issue1 := bdTestCreateIssue(t, st, team.ID, "New work", "bug", []string{bugTag.ID})
	// issue2: created yesterday, closed today.
	issue2 := bdTestCreateIssue(t, st, team.ID, "Finished work", "feature", nil)
	bdTestSetIssueCreatedAt(t, database, issue2.ID, yesterday)
	if _, err := st.UpdateIssue(issue2.ID, store.IssueInput{StoryID: &story.ID}); err != nil {
		t.Fatalf("attach issue2 to story: %v", err)
	}
	bdTestPatchState(t, mux, issue2.ID, models.StateCompleted)
	// issue3: created earlier, reopened today.
	issue3 := bdTestCreateIssue(t, st, team.ID, "Returning work", "feature", nil)
	bdTestPatchState(t, mux, issue3.ID, models.StateCompleted)
	bdTestPatchState(t, mux, issue3.ID, models.StateTodo)
	bdTestMoveIssueEvents(t, database, issue3.ID, yesterday)
	bdTestSetIssueCreatedAt(t, database, issue3.ID, yesterday)
	bdTestInsertStateEvent(t, database, issue3.ID, today, models.StateCompleted, models.StateTodo)

	start := bdTestDay(-2)
	due := bdTestDay(2)
	chart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name:      "Sprint A",
		TeamID:    team.ID,
		StartDate: start,
		DueDate:   due,
		SeedDate:  start,
		Lines:     []string{"open", "bugs", "ideal"},
		Churn: []models.BurnDownChurn{
			{TagID: bugTag.ID, Nature: "scope added"},
			{TagID: idleTag.ID, Nature: "scope removed"},
		},
	})

	rec := serveAs(t, mux, http.MethodGet, bdTestDayPath(chart.ID), "")
	day := bdTestDecodeDay(t, rec)
	if day.ChartID != chart.ID {
		t.Errorf("chartId = %d, want %d", day.ChartID, chart.ID)
	}
	if day.AsOf != today {
		t.Errorf("asof = %q, want today %q", day.AsOf, today)
	}
	if day.Counts == nil {
		t.Fatal("counts = null, want a map")
	}
	if len(day.Counts) != 2 || day.Counts["open"] != 2 || day.Counts["bugs"] != 1 {
		t.Errorf("counts = %v, want {open:2, bugs:1}", day.Counts)
	}
	if _, ok := day.Counts["ideal"]; ok {
		t.Errorf("counts contain ideal: %v", day.Counts)
	}
	if day.Ideal == nil {
		t.Error("ideal = null, want a value inside the range")
	}
	if len(day.Churn) != 1 {
		t.Fatalf("churn = %+v, want one non-zero entry", day.Churn)
	}
	if day.Churn[0].TagID != bugTag.ID || day.Churn[0].Nature != "scope added" || day.Churn[0].Count != 1 {
		t.Errorf("churn[0] = %+v, want tag %s nature \"scope added\" count 1", day.Churn[0], bugTag.ID)
	}
	if len(day.Created) != 1 || !bdTestContainsRef(day.Created, issue1) {
		t.Errorf("created = %+v, want only issue %s (%s)", day.Created, issue1.ID, issue1.Identifier)
	}
	if len(day.Closed) != 1 || !bdTestContainsRef(day.Closed, issue2) {
		t.Errorf("closed = %+v, want only issue %s (%s)", day.Closed, issue2.ID, issue2.Identifier)
	}
	if len(day.Reopened) != 1 || !bdTestContainsRef(day.Reopened, issue3) {
		t.Errorf("reopened = %+v, want only issue %s (%s)", day.Reopened, issue3.ID, issue3.Identifier)
	}

	// A chart that ended before today: asof today is after dueDate, so ideal is null.
	pastChart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name:      "Sprint past",
		TeamID:    team.ID,
		StartDate: bdTestDay(-5),
		DueDate:   bdTestDay(-1),
		Lines:     []string{"open", "ideal"},
	})
	day = bdTestDecodeDay(t, serveAs(t, mux, http.MethodGet, bdTestDayPath(pastChart.ID), ""))
	if day.Ideal != nil {
		t.Errorf("ideal = %v for asof after dueDate, want null", *day.Ideal)
	}
	if len(day.Counts) != 1 {
		t.Errorf("counts = %v, want only the open key", day.Counts)
	}

	// asof before startDate: still 200, ideal null, and the moved lists are
	// empty arrays, not null.
	beforeStart := "/api/burndown?chart=" + strconv.FormatInt(pastChart.ID, 10) + "&asof=" + bdTestDay(-6)
	rec = serveAs(t, mux, http.MethodGet, beforeStart, "")
	body := rec.Body.Bytes()
	day = bdTestDecodeDay(t, rec)
	if day.AsOf != bdTestDay(-6) {
		t.Errorf("asof = %q, want %q", day.AsOf, bdTestDay(-6))
	}
	if day.Ideal != nil {
		t.Errorf("ideal = %v for asof before startDate, want null", *day.Ideal)
	}
	for _, key := range []string{"created", "closed", "reopened", "churn"} {
		bdTestEmptyList(t, body, key)
	}

	// A chart without seedDate reports churn as an empty array.
	noSeed := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name:      "Sprint no seed",
		TeamID:    team.ID,
		StartDate: start,
		DueDate:   due,
		Lines:     []string{"open"},
		Churn:     []models.BurnDownChurn{{TagID: bugTag.ID, Nature: "scope added"}},
	})
	rec = serveAs(t, mux, http.MethodGet, bdTestDayPath(noSeed.ID), "")
	body = rec.Body.Bytes()
	day = bdTestDecodeDay(t, rec)
	if len(day.Churn) != 0 {
		t.Errorf("churn = %+v, want none without seedDate", day.Churn)
	}
	bdTestEmptyList(t, body, "churn")
	if day.Ideal != nil {
		t.Errorf("ideal = %v, want null when ideal is not listed", *day.Ideal)
	}
	if len(day.Counts) != 1 {
		t.Errorf("counts = %v, want only the open key", day.Counts)
	}
}

func TestBurndownDaysRoute(t *testing.T) {
	_, st, mux := newBurnDownTestEnv(t)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	today := bdTestToday()

	start := bdTestDay(-2)
	due := bdTestDay(2)
	chart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Sprint days", TeamID: team.ID, StartDate: start, DueDate: due,
		Lines: []string{"open", "ideal"},
	})
	points := bdTestDecodePoints(t, serveAs(t, mux, http.MethodGet, "/api/burndown/days?chart="+strconv.FormatInt(chart.ID, 10), ""))
	if len(points) != 5 {
		t.Fatalf("points = %d, want 5 from %s to %s: %+v", len(points), start, due, points)
	}
	for _, point := range points {
		if _, err := time.Parse("2006-01-02", point.Date); err != nil {
			t.Errorf("date %q is not YYYY-MM-DD: %v", point.Date, err)
		}
	}
	if points[0].Date != start {
		t.Errorf("first date = %q, want start %q", points[0].Date, start)
	}
	if points[2].Date != today {
		t.Errorf("third date = %q, want today %q", points[2].Date, today)
	}
	if points[4].Date != due {
		t.Errorf("last date = %q, want due %q", points[4].Date, due)
	}
	for _, point := range points {
		if point.Date > today {
			if point.Counts != nil {
				t.Errorf("counts on %s after today = %v, want null", point.Date, point.Counts)
			}
		} else if point.Counts == nil {
			t.Errorf("counts on %s on or before today = null, want a map", point.Date)
		}
		if point.Date <= due && point.Ideal == nil {
			t.Errorf("ideal on %s before dueDate = null, want a value", point.Date)
		}
	}

	// A chart that ended yesterday: today's point has null ideal.
	pastDue := bdTestDay(-1)
	pastChart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Sprint past", TeamID: team.ID, StartDate: bdTestDay(-4), DueDate: pastDue,
		Lines: []string{"open", "ideal"},
	})
	points = bdTestDecodePoints(t, serveAs(t, mux, http.MethodGet, "/api/burndown/days?chart="+strconv.FormatInt(pastChart.ID, 10), ""))
	if len(points) != 5 {
		t.Fatalf("points = %d, want 5 from %s to today: %+v", len(points), bdTestDay(-4), points)
	}
	if points[4].Date != today {
		t.Errorf("last date = %q, want today %q", points[4].Date, today)
	}
	if points[4].Ideal != nil {
		t.Errorf("ideal on today after dueDate = %v, want null", *points[4].Ideal)
	}
	if points[4].Counts == nil {
		t.Error("counts on today = null, want a map")
	}
	for _, point := range points[:4] {
		if point.Ideal == nil {
			t.Errorf("ideal on %s before dueDate = null, want a value", point.Date)
		}
	}
}

func TestBurndownRoutesErrors(t *testing.T) {
	_, st, mux := newBurnDownTestEnv(t)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	chart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Sprint", TeamID: team.ID, StartDate: bdTestDay(-2), DueDate: bdTestDay(2),
	})
	chartID := strconv.FormatInt(chart.ID, 10)

	rec := serveAs(t, mux, http.MethodGet, "/api/burndown", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "GET /api/burndown without chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown?chart=abc", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "GET /api/burndown with non-numeric chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown/days", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "GET /api/burndown/days without chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown/days?chart=abc", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "GET /api/burndown/days with non-numeric chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown?chart=999999", "")
	bdTestStatus(t, rec, http.StatusNotFound, "GET /api/burndown with unknown chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown/days?chart=999999", "")
	bdTestStatus(t, rec, http.StatusNotFound, "GET /api/burndown/days with unknown chart")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown?chart="+chartID+"&asof=26-12-2026", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "asof in another form")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown?chart="+chartID+"&asof=2026-02-30", "")
	bdTestRefused(t, rec, http.StatusBadRequest, "asof with an invalid calendar date")

	rec = serveAs(t, mux, http.MethodGet, "/api/burndown?chart="+chartID+"&asof="+bdTestDay(1), "")
	bdTestRefused(t, rec, http.StatusBadRequest, "asof after today")

	rec = serveAs(t, mux, http.MethodPost, "/api/burndown/charts", "{")
	bdTestRefused(t, rec, http.StatusBadRequest, "POST with malformed JSON")

	rec = serveAs(t, mux, http.MethodPut, bdTestChartPath(chart.ID), "{")
	bdTestRefused(t, rec, http.StatusBadRequest, "PUT with malformed JSON")
}

func TestBurndownDaysCapsAt1826Days(t *testing.T) {
	_, st, mux := newBurnDownTestEnv(t)
	team := bdTestTeam(t, st, "ENG", "Engineering")
	start := bdTestDay(-2000)
	due := bdTestAddDays(t, start, 10)
	chart := bdTestCreateChart(t, mux, models.BurnDownChart{
		Name: "Sprint long", TeamID: team.ID, StartDate: start, DueDate: due,
		Lines: []string{"open", "ideal"},
	})

	points := bdTestDecodePoints(t, serveAs(t, mux, http.MethodGet, "/api/burndown/days?chart="+strconv.FormatInt(chart.ID, 10), ""))
	if len(points) != 1827 {
		t.Fatalf("points = %d, want 1827", len(points))
	}
	lastWant := bdTestAddDays(t, start, 1826)
	if points[0].Date != start {
		t.Errorf("first date = %q, want start %q", points[0].Date, start)
	}
	if points[len(points)-1].Date != lastWant {
		t.Errorf("last date = %q, want start+1826 days %q", points[len(points)-1].Date, lastWant)
	}
}
