package store

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

const (
	idealLineKey    = "ideal"
	maxDayRangeDays = 1826
)

const dayLayout = "2006-01-02"

// ChartData carries the chart definition and the raw data needed to count a day.
type ChartData struct {
	Chart        models.BurnDownChart
	SkipWeekends bool
	Issues       []models.Issue
	Events       []models.IssueEvent
	Stories      []models.Story
}

// ParseDay reads a strict YYYY-MM-DD calendar date as UTC midnight.
func ParseDay(value string) (time.Time, error) {
	if len(value) != 10 {
		return time.Time{}, fmt.Errorf("parse day %q: want YYYY-MM-DD", value)
	}
	parsed, err := time.Parse(dayLayout, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse day %q: %w", value, err)
	}
	if parsed.Format(dayLayout) != value {
		return time.Time{}, fmt.Errorf("parse day %q: want YYYY-MM-DD", value)
	}
	return parsed, nil
}

// dateOf returns the YYYY-MM-DD prefix of a timestamp string.
func dateOf(value string) string {
	if len(value) > 10 {
		return value[:10]
	}
	return value
}

// dayState is an issue's replayed tags, priority and story at the end of a day.
type dayState struct {
	tags     map[string]bool
	priority int
	story    string
}

// replayDay replays one issue's events up to and including day.
func replayDay(data ChartData, issueID, day string) dayState {
	state := dayState{tags: map[string]bool{}}
	events := make([]models.IssueEvent, 0)
	for _, ev := range data.Events {
		if ev.IssueID != issueID {
			continue
		}
		if dateOf(ev.At) > day {
			continue
		}
		events = append(events, ev)
	}
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].At < events[j].At
	})
	for _, ev := range events {
		switch ev.Kind {
		case models.EventTagAdd:
			if ev.ToValue != "" {
				state.tags[ev.ToValue] = true
			}
		case models.EventTagRemove:
			delete(state.tags, ev.FromValue)
		case models.EventPriority:
			if prio, err := strconv.Atoi(ev.ToValue); err == nil {
				state.priority = prio
			}
		case models.EventStory:
			state.story = ev.ToValue
		}
	}
	return state
}

func hasTag(tags map[string]bool, tagID string) bool {
	return tagID != "" && tags[tagID]
}

// IssueInScopeOnDay reports whether issue belongs to the chart on day.
func IssueInScopeOnDay(data ChartData, issue models.Issue, day string) bool {
	chart := data.Chart
	if issue.TeamID != chart.TeamID {
		return false
	}
	state := replayDay(data, issue.ID, day)
	if len(chart.IncludeTagIDs) > 0 {
		if chart.IncludeMode == "any" {
			matched := false
			for _, tagID := range chart.IncludeTagIDs {
				if hasTag(state.tags, tagID) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		} else {
			for _, tagID := range chart.IncludeTagIDs {
				if !hasTag(state.tags, tagID) {
					return false
				}
			}
		}
	}
	for _, tagID := range chart.ExcludeTagIDs {
		if hasTag(state.tags, tagID) {
			return false
		}
	}
	if chart.StoryID != nil && *chart.StoryID != "" {
		return state.story == *chart.StoryID
	}
	if chart.EpicID != nil && *chart.EpicID != "" {
		return storyInEpic(data.Stories, state.story, *chart.EpicID)
	}
	return true
}

func storyInEpic(stories []models.Story, storyID, epicID string) bool {
	if storyID == "" {
		return false
	}
	for _, story := range stories {
		if story.ID == storyID && story.EpicID != nil && *story.EpicID == epicID {
			return true
		}
	}
	return false
}

// IssueOpenOnDay reports whether issue is open on day.
func IssueOpenOnDay(issue models.Issue, day string) bool {
	if dateOf(issue.CreatedAt) > day {
		return false
	}
	if issue.State != models.StateCompleted && issue.State != models.StateCanceled {
		return true
	}
	if dateOf(issue.CompletedAt) > day {
		return true
	}
	if dateOf(issue.CanceledAt) > day {
		return true
	}
	return false
}

// AllCountsOnDay returns every burndown count for day.
func AllCountsOnDay(data ChartData, day string) map[string]int {
	counts := map[string]int{
		"open":       0,
		"urgentRaw":  0,
		"urgentReal": 0,
		"highRaw":    0,
		"highReal":   0,
		"bugs":       0,
		"mustFix":    0,
		"gateActive": 0,
		"gateParked": 0,
		"gateSplit":  0,
	}
	chart := data.Chart
	for _, issue := range data.Issues {
		if !IssueInScopeOnDay(data, issue, day) {
			continue
		}
		if !IssueOpenOnDay(issue, day) {
			continue
		}
		state := replayDay(data, issue.ID, day)
		parked := false
		for _, tagID := range chart.ParkTagIDs {
			if hasTag(state.tags, tagID) {
				parked = true
				break
			}
		}
		counts["open"]++
		urgentReal := false
		highReal := false
		if state.priority == 4 {
			counts["urgentRaw"]++
			if !parked {
				counts["urgentReal"]++
				urgentReal = true
			}
		}
		if state.priority == 3 {
			counts["highRaw"]++
			if !parked {
				counts["highReal"]++
				highReal = true
			}
		}
		isBug := issue.Kind == "bug"
		if isBug {
			counts["bugs"]++
		}
		if urgentReal || highReal || isBug {
			counts["mustFix"]++
		}
		if hasTag(state.tags, chart.GateTagID) {
			if hasTag(state.tags, chart.GateSplitTagID) {
				counts["gateSplit"]++
			} else if hasTag(state.tags, chart.GateHoldTagID) {
				counts["gateParked"]++
			} else {
				counts["gateActive"]++
			}
		}
	}
	return counts
}

func lineListed(lines []string, key string) bool {
	for _, line := range lines {
		if line == key {
			return true
		}
	}
	return false
}

// CountsOnDay returns the counts selected by the chart's Lines.
func CountsOnDay(data ChartData, day string) map[string]int {
	all := AllCountsOnDay(data, day)
	out := map[string]int{}
	if len(data.Chart.Lines) == 0 {
		for key, value := range all {
			out[key] = value
		}
		return out
	}
	for _, line := range data.Chart.Lines {
		if line == idealLineKey {
			continue
		}
		if value, ok := all[line]; ok {
			out[line] = value
		}
	}
	return out
}

// IdealOnDay returns the ideal remaining count for day, or nil when not shown.
func IdealOnDay(data ChartData, day string) *float64 {
	chart := data.Chart
	if len(chart.Lines) > 0 && !lineListed(chart.Lines, idealLineKey) {
		return nil
	}
	if day < chart.StartDate || day > chart.DueDate {
		return nil
	}
	if day == chart.DueDate {
		return floatPtr(0)
	}
	startDay, err := ParseDay(chart.StartDate)
	if err != nil {
		return nil
	}
	dueDay, err := ParseDay(chart.DueDate)
	if err != nil {
		return nil
	}
	targetDay, err := ParseDay(day)
	if err != nil {
		return nil
	}
	total := countWeekdaysOrDays(startDay, dueDay, data.SkipWeekends)
	elapsed := countWeekdaysOrDays(startDay, targetDay, data.SkipWeekends)
	if total == 0 {
		return floatPtr(0)
	}
	startOpen := float64(AllCountsOnDay(data, chart.StartDate)["open"])
	value := startOpen * (1 - float64(elapsed)/float64(total))
	return floatPtr(math.Round(value*100) / 100)
}

func floatPtr(v float64) *float64 {
	return &v
}

// countWeekdaysOrDays counts days in (start, end], keeping only Monday to Friday when skipWeekends is true.
func countWeekdaysOrDays(start, end time.Time, skipWeekends bool) int {
	count := 0
	for d := start.AddDate(0, 0, 1); !d.After(end); d = d.AddDate(0, 0, 1) {
		if skipWeekends && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) {
			continue
		}
		count++
	}
	return count
}

// ChurnOnDay returns churn counts for issues created after seedDate and on or before day.
func ChurnOnDay(data ChartData, day string) []models.BurnDownChurnCount {
	result := []models.BurnDownChurnCount{}
	chart := data.Chart
	if chart.SeedDate == "" {
		return result
	}
	counts := make([]int, len(chart.Churn))
	for _, issue := range data.Issues {
		created := dateOf(issue.CreatedAt)
		if created <= chart.SeedDate || created > day {
			continue
		}
		if !IssueInScopeOnDay(data, issue, day) {
			continue
		}
		state := replayDay(data, issue.ID, day)
		for idx, entry := range chart.Churn {
			if hasTag(state.tags, entry.TagID) {
				counts[idx]++
				break
			}
		}
	}
	for idx, entry := range chart.Churn {
		if counts[idx] > 0 {
			result = append(result, models.BurnDownChurnCount{
				TagID:  entry.TagID,
				Nature: entry.Nature,
				Count:  counts[idx],
			})
		}
	}
	return result
}

// MovedOnDay returns issues created, closed and reopened on day.
func MovedOnDay(data ChartData, day string) (created, closed, reopened []models.BurnDownIssueRef) {
	created = []models.BurnDownIssueRef{}
	closed = []models.BurnDownIssueRef{}
	reopened = []models.BurnDownIssueRef{}
	chart := data.Chart
	for _, issue := range data.Issues {
		if issue.TeamID != chart.TeamID {
			continue
		}
		if !IssueInScopeOnDay(data, issue, day) {
			continue
		}
		ref := models.BurnDownIssueRef{
			ID:         issue.ID,
			Identifier: issue.Identifier,
			Title:      issue.Title,
		}
		if dateOf(issue.CreatedAt) == day {
			created = append(created, ref)
		}
		wasClosed := false
		wasReopened := false
		for _, ev := range data.Events {
			if ev.IssueID != issue.ID || ev.Kind != models.EventState || dateOf(ev.At) != day {
				continue
			}
			toClosed := ev.ToValue == models.StateCompleted || ev.ToValue == models.StateCanceled
			fromClosed := ev.FromValue == models.StateCompleted || ev.FromValue == models.StateCanceled
			if toClosed {
				wasClosed = true
			}
			if fromClosed && !toClosed {
				wasReopened = true
			}
		}
		if wasClosed {
			closed = append(closed, ref)
		}
		if wasReopened {
			reopened = append(reopened, ref)
		}
	}
	sortIssueRefs(created)
	sortIssueRefs(closed)
	sortIssueRefs(reopened)
	return created, closed, reopened
}

func sortIssueRefs(refs []models.BurnDownIssueRef) {
	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].Identifier != refs[j].Identifier {
			return refs[i].Identifier < refs[j].Identifier
		}
		return refs[i].ID < refs[j].ID
	})
}

// DayRange returns chart days from StartDate to the later of DueDate and today, capped at 1827 points.
func DayRange(chart models.BurnDownChart, today string) []string {
	start, err := ParseDay(chart.StartDate)
	if err != nil {
		return []string{}
	}
	due, err := ParseDay(chart.DueDate)
	if err != nil {
		return []string{}
	}
	todayDay, err := ParseDay(today)
	if err != nil {
		return []string{}
	}
	end := due
	if todayDay.After(end) {
		end = todayDay
	}
	capDay := start.AddDate(0, 0, maxDayRangeDays)
	if end.After(capDay) {
		end = capDay
	}
	out := []string{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format(dayLayout))
	}
	return out
}
