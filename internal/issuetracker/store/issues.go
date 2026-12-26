package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"cmd184psu/unified-webapp/internal/issuetracker/models"
)

// IssueFilter narrows issue listings.
type IssueFilter struct {
	State          string // single state filter
	TagID          string // issues having this tag
	TeamID         string
	AssigneeID     string // issues assigned to this user
	StoryID        string
	HasStoryFilter bool // when true, StoryID="" means "no story"
	Search         string
}

const issueSelect = `
SELECT i.id, i.team_id, t.key, i.story_id, i.number, i.title, i.description,
       i.kind, i.state, i.priority, i.assignee_id, i.reporter_id, i.sort_order,
       i.created_at, i.updated_at,
       CASE WHEN i.state = 'completed' THEN (SELECT e.at FROM issue_events e WHERE e.issue_id = i.id AND e.kind = 'state' AND e.to_value = 'completed' ORDER BY e.at DESC, e.rowid DESC LIMIT 1) ELSE '' END,
       CASE WHEN i.state = 'canceled' THEN (SELECT e.at FROM issue_events e WHERE e.issue_id = i.id AND e.kind = 'state' AND e.to_value = 'canceled' ORDER BY e.at DESC, e.rowid DESC LIMIT 1) ELSE '' END
FROM issues i JOIN teams t ON t.id = i.team_id`

func (s *Store) scanIssue(rows *sql.Rows) (*models.Issue, error) {
	var i models.Issue
	var completedAt, canceledAt sql.NullString
	if err := rows.Scan(&i.ID, &i.TeamID, &i.TeamKey, &i.StoryID, &i.Number, &i.Title,
		&i.Description, &i.Kind, &i.State, &i.Priority, &i.AssigneeID, &i.ReporterID,
		&i.SortOrder, &i.CreatedAt, &i.UpdatedAt, &completedAt, &canceledAt); err != nil {
		return nil, err
	}
	i.CompletedAt = completedAt.String
	i.CanceledAt = canceledAt.String
	i.Identifier = identifier(i.TeamKey, i.Number)
	return &i, nil
}

// hydrate fills relational fields (assignee, reporter, tags, relations).
func (s *Store) hydrate(i *models.Issue) error {
	if i.AssigneeID != nil {
		if u, err := s.getUser(*i.AssigneeID); err == nil {
			i.Assignee = u
		}
	}
	if i.ReporterID != nil {
		if u, err := s.getUser(*i.ReporterID); err == nil {
			i.Reporter = u
		}
	}
	tags, err := s.tagsForIssue(i.ID)
	if err != nil {
		return err
	}
	i.Tags = tags
	rels, err := s.relationsForIssue(i.ID)
	if err != nil {
		return err
	}
	i.Relations = rels
	return nil
}

func (s *Store) ListIssues(f IssueFilter) ([]models.Issue, error) {
	q := issueSelect
	var where []string
	var args []any
	if f.State != "" {
		where = append(where, "i.state = ?")
		args = append(args, f.State)
	}
	if f.TeamID != "" {
		where = append(where, "i.team_id = ?")
		args = append(args, f.TeamID)
	}
	if f.AssigneeID != "" {
		where = append(where, "i.assignee_id = ?")
		args = append(args, f.AssigneeID)
	}
	if f.HasStoryFilter {
		if f.StoryID == "" {
			where = append(where, "i.story_id IS NULL")
		} else {
			where = append(where, "i.story_id = ?")
			args = append(args, f.StoryID)
		}
	}
	if f.TagID != "" {
		where = append(where, "i.id IN (SELECT issue_id FROM issue_tags WHERE tag_id = ?)")
		args = append(args, f.TagID)
	}
	var rank string
	var rankArgs []any
	if text := strings.TrimSpace(f.Search); text != "" {
		like := "%" + text + "%"
		if num, key, ok := issueNumberQuery(text); ok {
			cond := "i.number = ?"
			numArgs := []any{num}
			if key != "" {
				cond += " AND t.key = ? COLLATE NOCASE"
				numArgs = append(numArgs, key)
			}
			where = append(where, "(i.title LIKE ? OR i.description LIKE ? OR ("+cond+"))")
			args = append(args, like, like)
			args = append(args, numArgs...)
			// The issue with that number comes first; if several teams have one, the newest first.
			rank = "CASE WHEN (" + cond + ") THEN 0 ELSE 1 END, CASE WHEN (" + cond + ") THEN i.rowid END DESC, "
			rankArgs = append(append([]any{}, numArgs...), numArgs...)
		} else {
			where = append(where, "(i.title LIKE ? OR i.description LIKE ?)")
			args = append(args, like, like)
		}
	}
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY " + rank + "i.sort_order ASC, i.number DESC"
	args = append(args, rankArgs...)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Issue{}
	for rows.Next() {
		i, err := s.scanIssue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *i)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for idx := range out {
		if err := s.hydrate(&out[idx]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) GetIssue(id string) (*models.Issue, error) {
	rows, err := s.db.Query(issueSelect+" WHERE i.id = ?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, sql.ErrNoRows
	}
	i, err := s.scanIssue(rows)
	if err != nil {
		return nil, err
	}
	rows.Close()
	if err := s.hydrate(i); err != nil {
		return nil, err
	}
	return i, nil
}

// GetIssueByIdentifier looks up an issue by its TEAM-123 identifier.
func (s *Store) GetIssueByIdentifier(ident string) (*models.Issue, error) {
	parts := strings.SplitN(ident, "-", 2)
	if len(parts) != 2 {
		return nil, sql.ErrNoRows
	}
	var id string
	err := s.db.QueryRow(`SELECT i.id FROM issues i JOIN teams t ON t.id=i.team_id
		WHERE upper(t.key)=upper(?) AND i.number=?`, parts[0], parts[1]).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetIssue(id)
}

// IssueInput carries create/update fields. Pointers distinguish "unset".
// ActorID names who made the request; empty means no request actor.
type IssueInput struct {
	TeamID      *string
	StoryID     *string // empty string clears
	Title       *string
	Description *string
	Kind        *string
	State       *string
	Priority    *int
	AssigneeID  *string // empty string clears
	ReporterID  *string
	SortOrder   *float64
	TagIDs      *[]string
	ActorID     string
}

func (s *Store) CreateIssue(in IssueInput) (*models.Issue, error) {
	if in.TeamID == nil || *in.TeamID == "" {
		return nil, fmt.Errorf("teamId required")
	}
	if in.Title == nil || strings.TrimSpace(*in.Title) == "" {
		return nil, fmt.Errorf("title required")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	num, err := s.nextNumber(tx, *in.TeamID)
	if err != nil {
		return nil, err
	}
	id := NewID()
	kind := valOr(in.Kind, "feature")
	state := valOr(in.State, models.StateBacklog)
	desc := valOr(in.Description, "")
	prio := 0
	if in.Priority != nil {
		prio = *in.Priority
	}
	sort := 0.0
	if in.SortOrder != nil {
		sort = *in.SortOrder
	}
	_, err = tx.Exec(`INSERT INTO issues
		(id, team_id, story_id, number, title, description, kind, state, priority, assignee_id, reporter_id, sort_order)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, *in.TeamID, nullStr(in.StoryID), num, *in.Title, desc, kind, state, prio,
		nullStr(in.AssigneeID), nullStr(in.ReporterID), sort)
	if err != nil {
		return nil, err
	}
	if in.TagIDs != nil {
		if err := setIssueTags(tx, id, *in.TagIDs); err != nil {
			return nil, err
		}
	}
	if err := recordIssueCreated(tx, id, state, prio, in); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetIssue(id)
}

func recordIssueCreated(tx *sql.Tx, id, state string, prio int, in IssueInput) error {
	if err := insertIssueEvent(tx, id, models.EventCreated, "", "", in.ActorID, false); err != nil {
		return err
	}
	if err := insertIssueEvent(tx, id, models.EventState, "", state, in.ActorID, false); err != nil {
		return err
	}
	if err := insertIssueEvent(tx, id, models.EventPriority, "", strconv.Itoa(prio), in.ActorID, false); err != nil {
		return err
	}
	if in.StoryID != nil && *in.StoryID != "" {
		if err := insertIssueEvent(tx, id, models.EventStory, "", *in.StoryID, in.ActorID, false); err != nil {
			return err
		}
	}
	if in.TagIDs == nil {
		return nil
	}
	for _, tagID := range distinctTagIDs(*in.TagIDs) {
		if err := insertIssueEvent(tx, id, models.EventTagAdd, "", tagID, in.ActorID, false); err != nil {
			return err
		}
	}
	return nil
}

// distinctTagIDs drops empty and repeated tag ids, keeping their order.
func distinctTagIDs(tagIDs []string) []string {
	out := []string{}
	for _, tagID := range tagIDs {
		if tagID == "" || containsString(out, tagID) {
			continue
		}
		out = append(out, tagID)
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func (s *Store) UpdateIssue(id string, in IssueInput) (*models.Issue, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var sets []string
	var args []any
	if in.Title != nil {
		sets = append(sets, "title=?")
		args = append(args, *in.Title)
	}
	if in.Description != nil {
		sets = append(sets, "description=?")
		args = append(args, *in.Description)
	}
	if in.Kind != nil {
		sets = append(sets, "kind=?")
		args = append(args, *in.Kind)
	}
	if in.State != nil {
		sets = append(sets, "state=?")
		args = append(args, *in.State)
	}
	if in.Priority != nil {
		sets = append(sets, "priority=?")
		args = append(args, *in.Priority)
	}
	if in.SortOrder != nil {
		sets = append(sets, "sort_order=?")
		args = append(args, *in.SortOrder)
	}
	if in.AssigneeID != nil {
		sets = append(sets, "assignee_id=?")
		args = append(args, nullStr(in.AssigneeID))
	}
	if in.ReporterID != nil {
		sets = append(sets, "reporter_id=?")
		args = append(args, nullStr(in.ReporterID))
	}
	if in.StoryID != nil {
		sets = append(sets, "story_id=?")
		args = append(args, nullStr(in.StoryID))
	}
	snap, err := loadIssueSnapshot(tx, id)
	if err != nil {
		return nil, err
	}
	sets = append(sets, "updated_at=datetime('now')")
	args = append(args, id)
	if _, err := tx.Exec("UPDATE issues SET "+strings.Join(sets, ", ")+" WHERE id=?", args...); err != nil {
		return nil, err
	}
	if in.TagIDs != nil {
		if err := setIssueTags(tx, id, *in.TagIDs); err != nil {
			return nil, err
		}
	}
	if err := recordIssueUpdated(tx, id, snap, in); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetIssue(id)
}

// issueSnapshot is the part of an issue that update history compares against.
type issueSnapshot struct {
	state    string
	priority int
	storyID  string
	tagIDs   []string
}

// loadIssueSnapshot reads the current issue values on tx.
func loadIssueSnapshot(tx *sql.Tx, id string) (issueSnapshot, error) {
	var snap issueSnapshot
	var storyID sql.NullString
	err := tx.QueryRow(`SELECT state, priority, story_id FROM issues WHERE id=?`, id).
		Scan(&snap.state, &snap.priority, &storyID)
	if err != nil {
		return snap, fmt.Errorf("load issue %s: %w", id, err)
	}
	snap.storyID = storyID.String
	rows, err := tx.Query(`SELECT tag_id FROM issue_tags WHERE issue_id=?`, id)
	if err != nil {
		return snap, fmt.Errorf("load issue tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tagID string
		if err := rows.Scan(&tagID); err != nil {
			return snap, err
		}
		snap.tagIDs = append(snap.tagIDs, tagID)
	}
	if err := rows.Err(); err != nil {
		return snap, err
	}
	return snap, nil
}

func recordIssueUpdated(tx *sql.Tx, id string, snap issueSnapshot, in IssueInput) error {
	if in.State != nil && *in.State != snap.state {
		if err := insertIssueEvent(tx, id, models.EventState, snap.state, *in.State, in.ActorID, false); err != nil {
			return err
		}
	}
	if in.Priority != nil && *in.Priority != snap.priority {
		if err := insertIssueEvent(tx, id, models.EventPriority, strconv.Itoa(snap.priority), strconv.Itoa(*in.Priority), in.ActorID, false); err != nil {
			return err
		}
	}
	if in.StoryID != nil && *in.StoryID != snap.storyID {
		if err := insertIssueEvent(tx, id, models.EventStory, snap.storyID, *in.StoryID, in.ActorID, false); err != nil {
			return err
		}
	}
	if in.TagIDs == nil {
		return nil
	}
	next := distinctTagIDs(*in.TagIDs)
	for _, tagID := range snap.tagIDs {
		if !containsString(next, tagID) {
			if err := insertIssueEvent(tx, id, models.EventTagRemove, tagID, "", in.ActorID, false); err != nil {
				return err
			}
		}
	}
	for _, tagID := range next {
		if !containsString(snap.tagIDs, tagID) {
			if err := insertIssueEvent(tx, id, models.EventTagAdd, "", tagID, in.ActorID, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) DeleteIssue(id string) error {
	_, err := s.db.Exec(`DELETE FROM issues WHERE id=?`, id)
	return err
}

func setIssueTags(tx *sql.Tx, issueID string, tagIDs []string) error {
	if _, err := tx.Exec(`DELETE FROM issue_tags WHERE issue_id=?`, issueID); err != nil {
		return err
	}
	for _, tid := range tagIDs {
		if tid == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO issue_tags (issue_id, tag_id) VALUES (?,?)`, issueID, tid); err != nil {
			return err
		}
	}
	return nil
}

// ----- Relations -----

func (s *Store) relationsForIssue(issueID string) ([]models.Relation, error) {
	rows, err := s.db.Query(`
		SELECT r.id, r.issue_id, r.related_id, r.type, r.created_at,
		       t.key, ri.number, ri.title, ri.state
		FROM issue_relations r
		JOIN issues ri ON ri.id = r.related_id
		JOIN teams t ON t.id = ri.team_id
		WHERE r.issue_id = ?
		ORDER BY r.created_at`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Relation{}
	for rows.Next() {
		var r models.Relation
		var key string
		var num int
		if err := rows.Scan(&r.ID, &r.IssueID, &r.RelatedID, &r.Type, &r.CreatedAt,
			&key, &num, &r.Title, &r.State); err != nil {
			return nil, err
		}
		r.Identifier = identifier(key, num)
		out = append(out, r)
	}
	return out, rows.Err()
}

var inverseRel = map[string]string{
	models.RelBlocks:    models.RelBlockedBy,
	models.RelBlockedBy: models.RelBlocks,
	models.RelDependsOn: models.RelRelates,
	models.RelRelates:   models.RelRelates,
}

// AddRelation creates a relation and a sensible inverse on the other issue.
func (s *Store) AddRelation(issueID, relatedID, relType string) (*models.Relation, error) {
	if issueID == relatedID {
		return nil, fmt.Errorf("cannot relate an issue to itself")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id := NewID()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO issue_relations (id, issue_id, related_id, type) VALUES (?,?,?,?)`,
		id, issueID, relatedID, relType); err != nil {
		return nil, err
	}
	if inv, ok := inverseRel[relType]; ok {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO issue_relations (id, issue_id, related_id, type) VALUES (?,?,?,?)`,
			NewID(), relatedID, issueID, inv); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rels, err := s.relationsForIssue(issueID)
	if err != nil {
		return nil, err
	}
	for i := range rels {
		if rels[i].RelatedID == relatedID && rels[i].Type == relType {
			return &rels[i], nil
		}
	}
	return nil, nil
}

func (s *Store) DeleteRelation(id string) error {
	_, err := s.db.Exec(`DELETE FROM issue_relations WHERE id=?`, id)
	return err
}

func valOr(p *string, def string) string {
	if p != nil {
		return *p
	}
	return def
}

func nullStr(p *string) any {
	if p == nil || *p == "" {
		return nil
	}
	return *p
}

// issueNumberQuery reads a search that names an issue by number: "179", "#179", "unified-179",
// "unified 179", "unified179" or "#179 unified". It returns the number and, when a team was named,
// the team key as typed. Anything else is a text search.
func issueNumberQuery(q string) (num int, key string, ok bool) {
	q = strings.ToLower(strings.TrimSpace(q))
	for _, re := range issueNumberForms {
		if m := re.FindStringSubmatch(q); m != nil {
			n, err := strconv.Atoi(m[re.SubexpIndex("num")])
			if err != nil {
				return 0, "", false
			}
			if i := re.SubexpIndex("key"); i >= 0 {
				key = m[i]
			}
			return n, key, true
		}
	}
	return 0, "", false
}

var issueNumberForms = []*regexp.Regexp{
	regexp.MustCompile(`^#?(?P<num>\d{1,9})$`),
	regexp.MustCompile(`^(?P<key>[a-z][a-z0-9]*?)[\s-]*#?(?P<num>\d{1,9})$`),
	regexp.MustCompile(`^#?(?P<num>\d{1,9})\s+(?P<key>[a-z][a-z0-9]*)$`),
}
