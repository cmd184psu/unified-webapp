package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

// ErrBurnDownChartNotFound is returned when a chart id does not exist.
var ErrBurnDownChartNotFound = errors.New("burndown chart not found")

const maxChartNameRunes = 200

var burnDownLineKeys = map[string]bool{
	"open":       true,
	"urgentRaw":  true,
	"urgentReal": true,
	"highRaw":    true,
	"highReal":   true,
	"bugs":       true,
	"mustFix":    true,
	"gateActive": true,
	"gateParked": true,
	"gateSplit":  true,
	idealLineKey: true,
}

const chartSelect = `SELECT id, name, team_id, include_tag_ids, include_mode, exclude_tag_ids,
	story_id, epic_id, seed_date, start_date, due_date, park_tag_ids,
	gate_tag_id, gate_split_tag_id, gate_hold_tag_id, churn, lines
	FROM burndown_charts`

func (s *Store) ListBurnDownCharts() ([]models.BurnDownChart, error) {
	rows, err := s.db.Query(chartSelect + " ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list burndown charts: %w", err)
	}
	defer rows.Close()
	out := []models.BurnDownChart{}
	for rows.Next() {
		chart, err := readBurnDownChart(rows)
		if err != nil {
			return nil, fmt.Errorf("read burndown chart: %w", err)
		}
		out = append(out, *chart)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list burndown charts: %w", err)
	}
	return out, nil
}

func (s *Store) GetBurnDownChart(id int64) (*models.BurnDownChart, error) {
	chart, err := readBurnDownChart(s.db.QueryRow(chartSelect+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBurnDownChartNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get burndown chart %d: %w", id, err)
	}
	return chart, nil
}

type burnDownScanner interface {
	Scan(dest ...any) error
}

func readBurnDownChart(scan burnDownScanner) (*models.BurnDownChart, error) {
	var chart models.BurnDownChart
	var includeJSON, excludeJSON, parkJSON, churnJSON, linesJSON string
	var storyID, epicID sql.NullString
	err := scan.Scan(&chart.ID, &chart.Name, &chart.TeamID, &includeJSON, &chart.IncludeMode,
		&excludeJSON, &storyID, &epicID, &chart.SeedDate, &chart.StartDate, &chart.DueDate,
		&parkJSON, &chart.GateTagID, &chart.GateSplitTagID, &chart.GateHoldTagID,
		&churnJSON, &linesJSON)
	if err != nil {
		return nil, err
	}
	if storyID.Valid {
		chart.StoryID = &storyID.String
	}
	if epicID.Valid {
		chart.EpicID = &epicID.String
	}
	if err := json.Unmarshal([]byte(includeJSON), &chart.IncludeTagIDs); err != nil {
		return nil, fmt.Errorf("decode include tag ids: %w", err)
	}
	if err := json.Unmarshal([]byte(excludeJSON), &chart.ExcludeTagIDs); err != nil {
		return nil, fmt.Errorf("decode exclude tag ids: %w", err)
	}
	if err := json.Unmarshal([]byte(parkJSON), &chart.ParkTagIDs); err != nil {
		return nil, fmt.Errorf("decode park tag ids: %w", err)
	}
	if err := json.Unmarshal([]byte(churnJSON), &chart.Churn); err != nil {
		return nil, fmt.Errorf("decode churn: %w", err)
	}
	if err := json.Unmarshal([]byte(linesJSON), &chart.Lines); err != nil {
		return nil, fmt.Errorf("decode lines: %w", err)
	}
	ensureBurnDownSlices(&chart)
	return &chart, nil
}

func ensureBurnDownSlices(chart *models.BurnDownChart) {
	if chart.IncludeTagIDs == nil {
		chart.IncludeTagIDs = []string{}
	}
	if chart.ExcludeTagIDs == nil {
		chart.ExcludeTagIDs = []string{}
	}
	if chart.ParkTagIDs == nil {
		chart.ParkTagIDs = []string{}
	}
	if chart.Churn == nil {
		chart.Churn = []models.BurnDownChurn{}
	}
	if chart.Lines == nil {
		chart.Lines = []string{}
	}
}

func normalizeBurnDownChart(in models.BurnDownChart) models.BurnDownChart {
	ensureBurnDownSlices(&in)
	if in.IncludeMode == "" {
		in.IncludeMode = "all"
	}
	if in.StoryID != nil && *in.StoryID == "" {
		in.StoryID = nil
	}
	if in.EpicID != nil && *in.EpicID == "" {
		in.EpicID = nil
	}
	return in
}

type burnDownChartJSON struct {
	IncludeTagIDs string
	ExcludeTagIDs string
	ParkTagIDs    string
	Churn         string
	Lines         string
}

func encodeBurnDownChart(in models.BurnDownChart) (burnDownChartJSON, error) {
	var out burnDownChartJSON
	var err error
	if out.IncludeTagIDs, err = marshalChartList(in.IncludeTagIDs, "includeTagIds"); err != nil {
		return out, err
	}
	if out.ExcludeTagIDs, err = marshalChartList(in.ExcludeTagIDs, "excludeTagIds"); err != nil {
		return out, err
	}
	if out.ParkTagIDs, err = marshalChartList(in.ParkTagIDs, "parkTagIds"); err != nil {
		return out, err
	}
	if out.Churn, err = marshalChartList(in.Churn, "churn"); err != nil {
		return out, err
	}
	if out.Lines, err = marshalChartList(in.Lines, "lines"); err != nil {
		return out, err
	}
	return out, nil
}

func marshalChartList(value any, field string) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode %s: %w", field, err)
	}
	return string(raw), nil
}

func (s *Store) CreateBurnDownChart(in models.BurnDownChart) (*models.BurnDownChart, error) {
	in = normalizeBurnDownChart(in)
	if err := s.validateBurnDownChart(in); err != nil {
		return nil, err
	}
	encoded, err := encodeBurnDownChart(in)
	if err != nil {
		return nil, err
	}
	res, err := s.db.Exec(`INSERT INTO burndown_charts
		(name, team_id, include_tag_ids, include_mode, exclude_tag_ids, story_id, epic_id,
		 seed_date, start_date, due_date, park_tag_ids, gate_tag_id, gate_split_tag_id,
		 gate_hold_tag_id, churn, lines)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.Name, in.TeamID, encoded.IncludeTagIDs, in.IncludeMode, encoded.ExcludeTagIDs,
		nullStr(in.StoryID), nullStr(in.EpicID), in.SeedDate, in.StartDate, in.DueDate,
		encoded.ParkTagIDs, in.GateTagID, in.GateSplitTagID, in.GateHoldTagID,
		encoded.Churn, encoded.Lines)
	if err != nil {
		return nil, fmt.Errorf("insert burndown chart: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("burndown chart id: %w", err)
	}
	return s.GetBurnDownChart(id)
}

func (s *Store) UpdateBurnDownChart(id int64, in models.BurnDownChart) (*models.BurnDownChart, error) {
	if _, err := s.GetBurnDownChart(id); err != nil {
		return nil, err
	}
	in = normalizeBurnDownChart(in)
	in.ID = id
	if err := s.validateBurnDownChart(in); err != nil {
		return nil, err
	}
	encoded, err := encodeBurnDownChart(in)
	if err != nil {
		return nil, err
	}
	_, err = s.db.Exec(`UPDATE burndown_charts SET
		name=?, team_id=?, include_tag_ids=?, include_mode=?, exclude_tag_ids=?, story_id=?,
		epic_id=?, seed_date=?, start_date=?, due_date=?, park_tag_ids=?, gate_tag_id=?,
		gate_split_tag_id=?, gate_hold_tag_id=?, churn=?, lines=?, updated_at=datetime('now')
		WHERE id=?`,
		in.Name, in.TeamID, encoded.IncludeTagIDs, in.IncludeMode, encoded.ExcludeTagIDs,
		nullStr(in.StoryID), nullStr(in.EpicID), in.SeedDate, in.StartDate, in.DueDate,
		encoded.ParkTagIDs, in.GateTagID, in.GateSplitTagID, in.GateHoldTagID,
		encoded.Churn, encoded.Lines, id)
	if err != nil {
		return nil, fmt.Errorf("update burndown chart %d: %w", id, err)
	}
	return s.GetBurnDownChart(id)
}

func (s *Store) DeleteBurnDownChart(id int64) error {
	res, err := s.db.Exec(`DELETE FROM burndown_charts WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete burndown chart %d: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete burndown chart %d: %w", id, err)
	}
	if n == 0 {
		return ErrBurnDownChartNotFound
	}
	return nil
}

func (s *Store) validateBurnDownChart(in models.BurnDownChart) error {
	if err := s.validateChartBasics(in); err != nil {
		return err
	}
	if err := validateChartDates(in); err != nil {
		return err
	}
	return s.validateChartReferences(in)
}

func (s *Store) validateChartBasics(in models.BurnDownChart) error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("name required")
	}
	if utf8.RuneCountInString(in.Name) > maxChartNameRunes {
		return fmt.Errorf("name must be at most %d characters", maxChartNameRunes)
	}
	if err := s.requireBurnDownRef("teams", "teamId", in.TeamID); err != nil {
		return err
	}
	if in.IncludeMode != "all" && in.IncludeMode != "any" {
		return fmt.Errorf("includeMode must be all or any")
	}
	if in.StoryID != nil && in.EpicID != nil {
		return fmt.Errorf("storyId and epicId cannot both be set")
	}
	for _, line := range in.Lines {
		if !burnDownLineKeys[line] {
			return fmt.Errorf("unknown line key %q", line)
		}
	}
	return nil
}

func validateChartDates(in models.BurnDownChart) error {
	start, err := ParseDay(in.StartDate)
	if err != nil {
		return fmt.Errorf("startDate: %w", err)
	}
	due, err := ParseDay(in.DueDate)
	if err != nil {
		return fmt.Errorf("dueDate: %w", err)
	}
	if in.SeedDate != "" {
		if _, err := ParseDay(in.SeedDate); err != nil {
			return fmt.Errorf("seedDate: %w", err)
		}
	}
	if due.Before(start) {
		return fmt.Errorf("dueDate must not be before startDate")
	}
	if due.After(start.AddDate(0, 0, maxDayRangeDays)) {
		return fmt.Errorf("dueDate must be at most %d days after startDate", maxDayRangeDays)
	}
	return nil
}

func (s *Store) validateChartReferences(in models.BurnDownChart) error {
	tagIDs := make([]string, 0, len(in.IncludeTagIDs)+len(in.ExcludeTagIDs)+len(in.ParkTagIDs)+len(in.Churn))
	tagIDs = append(tagIDs, in.IncludeTagIDs...)
	tagIDs = append(tagIDs, in.ExcludeTagIDs...)
	tagIDs = append(tagIDs, in.ParkTagIDs...)
	for _, entry := range in.Churn {
		tagIDs = append(tagIDs, entry.TagID)
	}
	for _, tagID := range tagIDs {
		if err := s.requireBurnDownRef("tags", "tagId", tagID); err != nil {
			return err
		}
	}
	for _, tagID := range []string{in.GateTagID, in.GateSplitTagID, in.GateHoldTagID} {
		if tagID == "" {
			continue
		}
		if err := s.requireBurnDownRef("tags", "gate tag", tagID); err != nil {
			return err
		}
	}
	if in.StoryID != nil {
		if err := s.requireBurnDownRef("stories", "storyId", *in.StoryID); err != nil {
			return err
		}
	}
	if in.EpicID != nil {
		if err := s.requireBurnDownRef("epics", "epicId", *in.EpicID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) requireBurnDownRef(table, field, id string) error {
	if id == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM `+table+` WHERE id = ?`, id).Scan(&n); err != nil {
		return fmt.Errorf("check %s %q: %w", field, id, err)
	}
	if n == 0 {
		return fmt.Errorf("%s %q not found", field, id)
	}
	return nil
}

func (s *Store) loadChartData(chart *models.BurnDownChart) (ChartData, error) {
	team, err := s.getTeam(chart.TeamID)
	if err != nil {
		return ChartData{}, fmt.Errorf("load team for chart %d: %w", chart.ID, err)
	}
	issues, err := s.ListIssues(IssueFilter{TeamID: chart.TeamID})
	if err != nil {
		return ChartData{}, fmt.Errorf("load issues for chart %d: %w", chart.ID, err)
	}
	events, err := s.chartIssueEvents(chart.TeamID)
	if err != nil {
		return ChartData{}, fmt.Errorf("load events for chart %d: %w", chart.ID, err)
	}
	stories, err := s.ListStories("", false)
	if err != nil {
		return ChartData{}, fmt.Errorf("load stories for chart %d: %w", chart.ID, err)
	}
	return ChartData{
		Chart:        *chart,
		SkipWeekends: team.SkipWeekends,
		Issues:       issues,
		Events:       events,
		Stories:      stories,
	}, nil
}

func (s *Store) chartIssueEvents(teamID string) ([]models.IssueEvent, error) {
	rows, err := s.db.Query(`SELECT id, issue_id, at, kind, from_value, to_value, actor, approximate
		FROM issue_events WHERE issue_id IN (SELECT id FROM issues WHERE team_id = ?)
		ORDER BY at ASC, rowid ASC`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []models.IssueEvent{}
	for rows.Next() {
		var e models.IssueEvent
		if err := rows.Scan(&e.ID, &e.IssueID, &e.At, &e.Kind,
			&e.FromValue, &e.ToValue, &e.Actor, &e.Approximate); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) BurnDownDay(chart *models.BurnDownChart, asof string) (*models.BurnDownDayResult, error) {
	data, err := s.loadChartData(chart)
	if err != nil {
		return nil, err
	}
	created, closed, reopened := MovedOnDay(data, asof)
	return &models.BurnDownDayResult{
		ChartID:  chart.ID,
		AsOf:     asof,
		Counts:   CountsOnDay(data, asof),
		Ideal:    IdealOnDay(data, asof),
		Churn:    ChurnOnDay(data, asof),
		Created:  created,
		Closed:   closed,
		Reopened: reopened,
	}, nil
}

func (s *Store) BurnDownDays(chart *models.BurnDownChart, today string) ([]models.BurnDownPoint, error) {
	data, err := s.loadChartData(chart)
	if err != nil {
		return nil, err
	}
	points := []models.BurnDownPoint{}
	for _, date := range DayRange(*chart, today) {
		var counts map[string]int
		if date <= today {
			counts = CountsOnDay(data, date)
		}
		points = append(points, models.BurnDownPoint{
			Date:   date,
			Counts: counts,
			Ideal:  IdealOnDay(data, date),
		})
	}
	return points, nil
}
