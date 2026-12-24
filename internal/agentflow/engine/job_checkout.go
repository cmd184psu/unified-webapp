package engine

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/gitsvc"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// jobReportFiles are the files a job's agent leaves in the checkout root for the coordinator
// (docs/guides/af-jobs-for-a-coordinator.md). They are kept with the job and never committed.
var jobReportFiles = []string{"DONE.txt", "BLOCKED.txt", "RESULT.json"}

// retireJobCheckout runs when a job has ended. The job's checkout is a full copy of the project,
// so it is removed; first what the agent produced is kept with the job:
//   - the report files, read into JobStatus.Report (and so into the jobs API);
//   - the work: what the agent committed, plus anything it left uncommitted (committed here without
//     the report files), pointed at by refs/agentflow-jobs/<id> and named in JobStatus.Commit.
//
// It changes st and saves nothing: the caller saves the job's final status. If the work cannot be kept
// the checkout stays (and st keeps naming it), so nothing is lost.
func (e *Engine) retireJobCheckout(ctx context.Context, p store.Project, st *JobStatus) {
	g := e.deps.Git
	if g == nil || st.Worktree == "" {
		return
	}
	id := st.ID
	wt := st.Worktree
	st.Report = readJobReport(wt)
	if _, err := g.CommitAllExcept(ctx, p.RepoPath, wt, "Job "+id+": work left uncommitted when the job ended", gitsvc.Trailers{Task: "job-" + id, Attempt: 1}, jobReportFiles); err != nil && !errors.Is(err, gitsvc.ErrNothingToCommit) {
		log.Printf("agentflow: job %s: its checkout %s is kept, its work could not be saved: %v", id, wt, err)
		return
	}
	if head, err := g.Head(ctx, wt); err == nil && head.Commit != "" && head.Commit != st.Base {
		if err := g.UpdateRef(ctx, p.RepoPath, gitsvc.JobRefPrefix+id, head.Commit); err != nil {
			log.Printf("agentflow: job %s: its checkout %s is kept, its commit %s could not be named: %v", id, wt, head.Commit, err)
			return
		}
		st.Commit = head.Commit
	}
	if err := g.RemoveReviewWorktree(ctx, p.RepoPath, wt); err != nil && !errors.Is(err, gitsvc.ErrNotRegistered) {
		log.Printf("agentflow: job %s: its checkout %s could not be removed: %v", id, wt, err)
		return
	}
	st.Worktree = ""
}

// readJobReport reads the report files in a checkout root, each cut at jobReportLimit. It returns
// nil when the agent wrote none.
func readJobReport(wt string) *JobReport {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(wt, name))
		if err != nil {
			return ""
		}
		if len(b) > jobReportLimit {
			b = b[:jobReportLimit]
		}
		return string(b)
	}
	r := &JobReport{Done: read("DONE.txt"), Blocked: read("BLOCKED.txt"), Result: read("RESULT.json")}
	if strings.TrimSpace(r.Done+r.Blocked+r.Result) == "" {
		return nil
	}
	return r
}
