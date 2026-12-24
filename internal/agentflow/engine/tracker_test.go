package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

type fakeTracker struct {
	mu       sync.Mutex
	comments []struct {
		issue string
		body  string
	}
	done []string
	fail bool
}

func (f *fakeTracker) Comment(ctx context.Context, issue, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("tracker unreachable")
	}
	f.comments = append(f.comments, struct {
		issue string
		body  string
	}{issue, body})
	return nil
}

func (f *fakeTracker) Done(ctx context.Context, issue string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done = append(f.done, issue)
	return nil
}

func TestTrackerPostEffortSummaryBody(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	tr := &fakeTracker{}
	if err := postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17"); err != nil {
		t.Fatal(err)
	}
	if len(tr.comments) != 1 {
		t.Fatalf("comments = %d, want 1", len(tr.comments))
	}
	body := tr.comments[0].body
	for _, want := range []string{"Effort", "UNIFIED-17", "Tasks:", "Attempts:", "Merged:", "Cost:", "Time:"} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	if len(tr.done) != 1 || tr.done[0] != "UNIFIED-17" {
		t.Fatalf("done = %v, want [UNIFIED-17]", tr.done)
	}
}

func TestTrackerPostEffortSummaryQueuedRetry(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	tr := &fakeTracker{fail: true}
	err := postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17")
	if err == nil {
		t.Fatal("expected error from unreachable tracker")
	}
	if !h.eng.trackerCommentPending(ctx, effort) {
		t.Fatal("expected queued comment")
	}
	row, err := loadTrackerOutbox(ctx, h.st, effort)
	if err != nil || row == nil || row.state != "queued" {
		t.Fatalf("outbox = %+v, err=%v", row, err)
	}

	tr.fail = false
	if err := postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17"); err != nil {
		t.Fatal(err)
	}
	if h.eng.trackerCommentPending(ctx, effort) {
		t.Fatal("expected comment posted")
	}
	row, _ = loadTrackerOutbox(ctx, h.st, effort)
	if row == nil || row.state != "posted" {
		t.Fatalf("outbox state = %v, want posted", row)
	}
	if len(tr.comments) != 1 {
		t.Fatalf("comments = %d, want 1 (retry posts once)", len(tr.comments))
	}
}

func TestTrackerBlockedDeletionWhileQueued(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	tr := &fakeTracker{fail: true}
	_ = postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17")
	if err := h.eng.cleanEffort(ctx, effort); err == nil {
		t.Fatal("expected deletion blocked while comment queued")
	}
	if !h.eng.trackerCommentPending(ctx, effort) {
		t.Fatal("expected effort kept with queued comment")
	}
	// nil tracker path is recorded as skipped
	h2, effort2, _ := obsoleteMergedFixture(t)
	if err := postEffortSummary(ctx, h2.eng, effort2, nil, "UNIFIED-18"); err != nil {
		t.Fatal(err)
	}
	row, _ := loadTrackerOutbox(ctx, h2.st, effort2)
	if row == nil || row.state != "skipped" {
		t.Fatalf("outbox state = %v, want skipped", row)
	}
}

// The issues an effort closes are the ones its title names; AF comments on and
// completes each, and an unlinked effort is recorded as skipped, not posted.
func TestTrackerIssuesComeFromTheEffortTitle(t *testing.T) {
	if got := splitIssues("UNIFIED-28/29/26/22: AF drives an FRD, UNIFIED-13 too"); strings.Join(got, ",") != "UNIFIED-28,UNIFIED-29,UNIFIED-26,UNIFIED-22,UNIFIED-13" {
		t.Fatalf("splitIssues = %v", got)
	}
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	if _, err := h.st.DB().ExecContext(ctx, `UPDATE efforts SET title = ? WHERE id = ?`, "UNIFIED-28/29: close both", effort); err != nil {
		t.Fatal(err)
	}
	tr := &fakeTracker{}
	if err := postEffortSummary(ctx, h.eng, effort, tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.comments) != 2 || tr.comments[0].issue != "UNIFIED-28" || tr.comments[1].issue != "UNIFIED-29" {
		t.Fatalf("comments = %+v, want one each on UNIFIED-28 and UNIFIED-29", tr.comments)
	}
	if strings.Join(tr.done, ",") != "UNIFIED-28,UNIFIED-29" {
		t.Fatalf("done = %v", tr.done)
	}
}

func TestTrackerUnlinkedEffortIsSkippedNotPosted(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	tr := &fakeTracker{}
	if err := postEffortSummary(ctx, h.eng, effort, tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.comments) != 0 || len(tr.done) != 0 {
		t.Fatalf("posted for an effort with no issue: %+v %v", tr.comments, tr.done)
	}
	row, _ := loadTrackerOutbox(ctx, h.st, effort)
	if row == nil || row.state != "skipped" {
		t.Fatalf("outbox = %+v, want skipped", row)
	}
}

func TestTrackerAbandonedEffortLeavesItsIssuesOpen(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	if _, err := h.st.DB().ExecContext(ctx, `UPDATE efforts SET status = ? WHERE id = ?`, "abandoned", effort); err != nil {
		t.Fatal(err)
	}
	tr := &fakeTracker{}
	if err := postEffortSummary(ctx, h.eng, effort, tr, "UNIFIED-17"); err != nil {
		t.Fatal(err)
	}
	if len(tr.comments) != 0 || len(tr.done) != 0 {
		t.Fatalf("an abandoned effort touched its issues: %+v %v", tr.comments, tr.done)
	}
	if row, _ := loadTrackerOutbox(ctx, h.st, effort); row == nil || row.state != "skipped" {
		t.Fatalf("outbox = %+v, want skipped", row)
	}
}
