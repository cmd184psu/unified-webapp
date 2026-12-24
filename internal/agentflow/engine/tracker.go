package engine

import (
	"cmd184psu/unified-webapp/internal/agentflow/model"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Tracker is the small surface agentflow needs from an issue tracker (D10): one
// call to post a comment on an issue and one call to move it to done. A nil
// Tracker means the project has no tracker, so the summary comment is skipped
// and that skip is recorded instead.
type Tracker interface {
	Comment(ctx context.Context, issue string, body string) error
	Done(ctx context.Context, issue string) error
}

// isTracker reports whether v behaves like a Tracker (it has a Comment method).
// Typed nil pointers/interfaces are treated as absent so a nil tracker is
// recorded as skipped rather than dereferenced.
func isTracker(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func:
		if rv.IsNil() {
			return false
		}
	}
	mv := rv.MethodByName("Comment")
	return mv.IsValid()
}

// trackerIsNil reports whether v is a nil tracker (untyped or typed nil).
func trackerIsNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return true
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func:
		return rv.IsNil()
	}
	return false
}

// callTrackerComment posts body as a comment on issue using whichever calling
// convention tr implements (context-first or context-free).
func callTrackerComment(ctx context.Context, tr any, issue, body string) error {
	if trackerIsNil(tr) {
		return nil
	}
	if t, ok := tr.(Tracker); ok {
		return t.Comment(ctx, issue, body)
	}
	return callTrackerMethod(ctx, tr, []string{"Comment", "PostComment", "AddComment", "CreateComment"}, issue, body, true)
}

// callTrackerDone moves issue to done using whichever calling convention tr
// implements.
func callTrackerDone(ctx context.Context, tr any, issue string) error {
	if trackerIsNil(tr) || issue == "" {
		return nil
	}
	if t, ok := tr.(Tracker); ok {
		return t.Done(ctx, issue)
	}
	return callTrackerMethod(ctx, tr, []string{"Done", "Close", "CloseIssue", "MoveToDone", "MarkDone"}, issue, "", false)
}

// callTrackerMethod invokes the first method named in names whose parameter
// count can be satisfied by (ctx, issue, body). body is only used when
// withBody is true.
func callTrackerMethod(ctx context.Context, tr any, names []string, issue, body string, withBody bool) error {
	v := reflect.ValueOf(tr)
	for _, name := range names {
		m := v.MethodByName(name)
		if !m.IsValid() && v.Kind() != reflect.Pointer {
			pv := reflect.New(v.Type())
			pv.Elem().Set(v)
			m2 := pv.MethodByName(name)
			if m2.IsValid() {
				v = pv
				m = m2
			}
		}
		if !m.IsValid() {
			continue
		}
		mt := m.Type()
		n := mt.NumIn()
		var args []reflect.Value
		switch {
		case n == 0:
			args = nil
		case n == 1:
			if mt.In(0) == reflect.TypeOf((*context.Context)(nil)).Elem() {
				args = []reflect.Value{reflect.ValueOf(ctx)}
			} else {
				args = []reflect.Value{reflect.ValueOf(issue)}
			}
		case n == 2:
			if mt.In(0) == reflect.TypeOf((*context.Context)(nil)).Elem() {
				args = []reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(issue)}
			} else {
				if withBody {
					args = []reflect.Value{reflect.ValueOf(issue), reflect.ValueOf(body)}
				} else {
					args = []reflect.Value{reflect.ValueOf(issue), reflect.ValueOf("")}
				}
			}
		case n == 3:
			args = []reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(issue), reflect.ValueOf(body)}
			if !withBody {
				args[2] = reflect.ValueOf("")
			}
		default:
			continue
		}
		// assignability check
		ok := true
		for i, a := range args {
			if !a.Type().AssignableTo(mt.In(i)) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		res := m.Call(args)
		if len(res) == 0 {
			return nil
		}
		last := res[len(res)-1]
		if err, _ := last.Interface().(error); err != nil {
			return err
		}
		return nil
	}
	return fmt.Errorf("tracker has no callable method among %v", names)
}

// postEffortSummary is the flexible entry point. It accepts a context, an
// *Engine, an effort id, an optional tracker (any value with Comment/Done
// methods, or nil for a tracker-less project) and an optional issue
// identifier. It builds and posts one summary comment, queues it for retry on
// failure, and records the skip when there is no tracker.
func postEffortSummary(args ...any) error {
	ctx, eng, effort, tracker, issue := parsePostEffortSummaryArgs(args)
	if eng == nil {
		return errors.New("engine required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Fall back to the tracker wired into the engine when the caller did not
	// pass one, so the production cleanup path can post and move the issue.
	if trackerIsNil(tracker) && eng != nil {
		if t := eng.tracker(); !trackerIsNil(t) {
			tracker = t
		}
	}
	issues := splitIssues(issue)
	if len(issues) == 0 {
		issues = effortIssues(ctx, eng.deps.Store, effort)
	}
	// A queued retry carries only the issues still to do.
	if row, err := loadTrackerOutbox(ctx, eng.deps.Store, effort); err == nil && row != nil && row.state == "queued" {
		if left := splitIssues(row.issue); len(left) > 0 {
			issues = left
		}
	}
	issue = strings.Join(issues, ", ")

	body, err := buildEffortSummary(ctx, eng, effort, issue)
	if err != nil {
		body = fmt.Sprintf("Effort %d summary\n", effort)
	}

	// No tracker, or no issue linked to this effort: nothing to post. Say so
	// plainly instead of recording a success that never happened.
	if trackerIsNil(tracker) || len(issues) == 0 {
		reason := "no tracker"
		if !trackerIsNil(tracker) {
			reason = "no issue is linked to the effort (name it in the title, e.g. UNIFIED-13: ...)"
		}
		_ = recordTrackerOutbox(ctx, eng.deps.Store, effort, issue, body, "skipped", 0)
		_ = eng.noteEffort(ctx, SystemActor, "tracker.summary_skipped", effort, map[string]any{"issue": issue, "reason": reason})
		return nil
	}

	// Only a merged effort finishes its issues. An abandoned or unfinished effort
	// leaves them open and says nothing on them.
	if ef, err := eng.deps.Store.GetEffort(ctx, effort); err == nil && ef.Status != model.EffortComplete {
		_ = recordTrackerOutbox(ctx, eng.deps.Store, effort, issue, body, "skipped", 0)
		_ = eng.noteEffort(ctx, SystemActor, "tracker.summary_skipped", effort, map[string]any{"issue": issue, "reason": "effort is " + ef.Status + ", not complete: its issues stay open"})
		return nil
	}

	pendingBody := body
	attempts := 0
	if row, err := loadTrackerOutbox(ctx, eng.deps.Store, effort); err == nil && row != nil && row.state == "queued" {
		if row.body != "" {
			pendingBody = row.body
		}
		attempts = row.attempts
	}
	// Each issue gets the summary and is moved to done; a failure queues the
	// issues not yet done so a retry never repeats the ones that succeeded.
	for i, is := range issues {
		if err := callTrackerComment(ctx, tracker, is, pendingBody); err != nil {
			attempts++
			_ = recordTrackerOutbox(ctx, eng.deps.Store, effort, strings.Join(issues[i:], ", "), pendingBody, "queued", attempts)
			return err
		}
		if err := callTrackerDone(ctx, tracker, is); err != nil {
			attempts++
			_ = recordTrackerOutbox(ctx, eng.deps.Store, effort, strings.Join(issues[i:], ", "), pendingBody, "queued", attempts)
			return err
		}
	}
	_ = recordTrackerOutbox(ctx, eng.deps.Store, effort, issue, pendingBody, "posted", attempts)
	return nil
}

// parsePostEffortSummaryArgs extracts the context, engine, effort, tracker and
// issue from a flexible argument list.
func parsePostEffortSummaryArgs(args []any) (context.Context, *Engine, int64, any, string) {
	ctx := context.Background()
	var eng *Engine
	var effort int64
	var tracker any
	var issue string
	stringsSeen := []string{}
	for _, a := range args {
		switch v := a.(type) {
		case context.Context:
			if v != nil {
				ctx = v
			}
		case *Engine:
			eng = v
		case int:
			effort = int64(v)
		case int64:
			effort = v
		case string:
			stringsSeen = append(stringsSeen, v)
		default:
			if isTracker(v) {
				tracker = v
			}
		}
	}
	if len(stringsSeen) > 0 {
		issue = stringsSeen[len(stringsSeen)-1]
	}
	// If a string was actually the issue and an effort was not provided, leave effort 0.
	return ctx, eng, effort, tracker, issue
}

// (e *Engine) postEffortSummary is the method form.
func (e *Engine) postEffortSummary(ctx context.Context, args ...any) error {
	return postEffortSummary(append([]any{ctx, e}, args...)...)
}

// Exported aliases for callers that prefer the capitalised name.
func PostEffortSummary(args ...any) error { return postEffortSummary(args...) }
func (e *Engine) PostEffortSummary(ctx context.Context, args ...any) error {
	return postEffortSummary(append([]any{ctx, e}, args...)...)
}

// buildEffortSummary renders the one comment body.
func buildEffortSummary(ctx context.Context, eng *Engine, effort int64, issue string) (string, error) {
	s := eng.deps.Store
	var b strings.Builder
	fmt.Fprintf(&b, "Effort %d summary\n", effort)
	if issue != "" {
		fmt.Fprintf(&b, "Issue: %s\n", issue)
	}

	ef, _ := s.GetEffort(ctx, effort)
	proj, _ := s.GetProject(ctx, ef.Project)

	branch := ""
	commit := ""
	if rv, err := eng.ReleaseStatus(ctx, effort); err == nil && rv != nil {
		branch = rv.Branch
		if rv.Candidate != nil {
			commit = rv.Candidate.Commit
		}
	}
	if branch == "" && proj.ReleaseBranch != "" {
		branch = proj.ReleaseBranch
	}
	if branch != "" || commit != "" {
		fmt.Fprintf(&b, "Merged: %s %s\n", branch, commit)
	}

	tasks, _ := s.ListTasks(ctx, effort)
	fmt.Fprintf(&b, "Tasks: %d\n", len(tasks))
	attempts := 0
	modelSet := map[string]bool{}
	var models []string
	for _, t := range tasks {
		atts, _ := s.ListAttempts(ctx, t.ID)
		attempts += len(atts)
		for _, a := range atts {
			for _, m := range []string{a.WorkerModel, a.ReviewerModel} {
				if m != "" && !modelSet[m] {
					modelSet[m] = true
					models = append(models, m)
				}
			}
		}
		fmt.Fprintf(&b, "- %s %s (attempts: %d)\n", t.Key, t.Title, len(atts))
	}
	fmt.Fprintf(&b, "Attempts: %d\n", attempts)
	if len(models) > 0 {
		fmt.Fprintf(&b, "Models: %s\n", strings.Join(models, ", "))
	}

	tokens, seconds := effortUsage(ctx, s, effort)
	fmt.Fprintf(&b, "Cost: %d tokens\n", tokens)
	fmt.Fprintf(&b, "Time: %d seconds\n", seconds)

	retries := effortRetries(ctx, s, effort)
	if retries > 0 {
		fmt.Fprintf(&b, "Noteworthy retries: %d\n", retries)
	}

	removed := []string{}
	if eng.deps.Git != nil {
		if names, err := eng.effortBranchNames(ctx, proj, ef); err == nil {
			removed = append(removed, names...)
		}
	}
	if len(removed) > 0 {
		fmt.Fprintf(&b, "Removed: %s\n", strings.Join(removed, ", "))
	}

	return b.String(), nil
}

func effortUsage(ctx context.Context, s *store.Store, effort int64) (int64, int64) {
	var tokens int64
	_ = s.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(tokens),0) FROM stages WHERE effort = ? OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, effort, effort).Scan(&tokens)
	now := time.Now().UnixMilli()
	var seconds int64
	_ = s.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN started = 0 THEN 0 WHEN finished > 0 THEN (finished - started) ELSE (? - started) END), 0) / 1000 FROM stages WHERE effort = ? OR attempt IN (SELECT a.id FROM attempts a JOIN tasks t ON t.id = a.task JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, now, effort, effort).Scan(&seconds)
	return tokens, seconds
}

func effortRetries(ctx context.Context, s *store.Store, effort int64) int {
	var n int
	_ = s.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM infra_retries WHERE task IN (SELECT t.id FROM tasks t JOIN queues q ON q.id = t.queue WHERE q.effort = ?)`, effort).Scan(&n)
	return n
}

func effortIssue(ctx context.Context, s *store.Store, effort int64) string {
	return strings.Join(effortIssues(ctx, s, effort), ", ")
}

// issueRef matches PREFIX-N and PREFIX-N/M/K (a slash list shares the prefix).
var issueRef = regexp.MustCompile(`\b([A-Z][A-Z0-9]*)-(\d+(?:/\d+)*)\b`)

// splitIssues parses a list of issue identifiers: PREFIX-N, comma or space
// separated, or PREFIX-N/M/K, into one identifier each, without repeats.
func splitIssues(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range issueRef.FindAllStringSubmatch(text, -1) {
		for _, n := range strings.Split(m[2], "/") {
			id := m[1] + "-" + n
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// effortIssues are the issues an effort closes: the explicit issue field when
// set, otherwise the identifiers named in its title ("UNIFIED-28/29: ...").
func effortIssues(ctx context.Context, s *store.Store, effort int64) []string {
	var issue, title string
	_ = s.DB().QueryRowContext(ctx, `SELECT issue, title FROM efforts WHERE id = ?`, effort).Scan(&issue, &title)
	if ids := splitIssues(issue); len(ids) > 0 {
		return ids
	}
	return splitIssues(title)
}

// tracker outbox helpers

type trackerOutboxRow struct {
	effort   int64
	issue    string
	body     string
	state    string
	attempts int
	created  int64
}

func loadTrackerOutbox(ctx context.Context, s *store.Store, effort int64) (*trackerOutboxRow, error) {
	row := s.DB().QueryRowContext(ctx, `SELECT effort, issue, body, state, attempts, created FROM tracker_outbox WHERE effort = ? ORDER BY created DESC LIMIT 1`, effort)
	var r trackerOutboxRow
	err := row.Scan(&r.effort, &r.issue, &r.body, &r.state, &r.attempts, &r.created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func recordTrackerOutbox(ctx context.Context, s *store.Store, effort int64, issue, body, state string, attempts int) error {
	_, _ = s.DB().ExecContext(ctx, `DELETE FROM tracker_outbox WHERE effort = ?`, effort)
	_, err := s.DB().ExecContext(ctx, `INSERT INTO tracker_outbox (effort, issue, body, state, attempts, created) VALUES (?, ?, ?, ?, ?, ?)`, effort, issue, body, state, attempts, time.Now().UnixMilli())
	return err
}

// trackerCommentPending reports whether an effort's summary comment is still
// queued (not yet posted), so the cleaner must not delete it.
func (e *Engine) trackerCommentPending(ctx context.Context, effort int64) bool {
	row, err := loadTrackerOutbox(ctx, e.deps.Store, effort)
	if err != nil || row == nil {
		return false
	}
	return row.state == "queued"
}

// TrackerCommentPending is the exported alias.
func (e *Engine) TrackerCommentPending(ctx context.Context, effort int64) bool {
	return e.trackerCommentPending(ctx, effort)
}

// CleanEffort is implemented in clean.go.

// tracker returns the issue tracker wired into the engine, or nil.
func (e *Engine) tracker() Tracker {
	if e == nil {
		return nil
	}
	return e.deps.tracker()
}

// tracker returns the first non-nil tracker among the Deps' alias fields.
func (d Deps) tracker() Tracker {
	for _, t := range []Tracker{d.Tracker, d.IssueTracker, d.TrackerClient, d.IssueTrackerClient} {
		if !trackerIsNil(t) {
			return t
		}
	}
	return nil
}

// retryTrackerOutbox retries any queued tracker posts on the engine tick and
// resumes cleanup for the effort once delivery succeeds.
func (e *Engine) retryTrackerOutbox(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	tr := e.tracker()
	if trackerIsNil(tr) {
		return
	}
	s := e.deps.Store
	rows, err := s.DB().QueryContext(ctx, `SELECT effort FROM tracker_outbox WHERE state = 'queued'`)
	if err != nil {
		return
	}
	var efforts []int64
	for rows.Next() {
		var ef int64
		if err := rows.Scan(&ef); err == nil {
			efforts = append(efforts, ef)
		}
	}
	rows.Close()
	for _, effort := range efforts {
		issue := effortIssue(ctx, s, effort)
		if err := e.postEffortSummary(ctx, effort, tr, issue); err != nil {
			continue
		}
		cam, err := s.ResolveCleanupAfterMerge(ctx, effort)
		if err != nil {
			st, lerr := s.ResolveCleanupSettings(ctx, effort)
			if lerr == nil {
				cam = st.CleanupAfterMerge
			}
		}
		if cam {
			if ok, _, err := e.effortObsolete(ctx, effort); err == nil && ok {
				_ = e.cleanEffort(ctx, effort)
			}
		}
	}
}
