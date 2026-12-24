package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/runner"
)

// jobAgent is a worker step that works in the job's checkout the way a seat agent does: it writes
// files, and commits when commit is set.
func jobAgent(files map[string]string, commit bool) runner.Step {
	return runner.Step{Reply: jobReply, Edit: func(req runner.Request) error {
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(req.Workdir, name), []byte(body), 0o644); err != nil {
				return err
			}
		}
		if commit {
			for _, args := range [][]string{{"add", "-A"}, {"-c", "user.name=a", "-c", "user.email=a@a", "commit", "-q", "-m", "job work"}} {
				if out, err := exec.Command("git", append([]string{"-C", req.Workdir}, args...)...).CombinedOutput(); err != nil {
					return &os.PathError{Op: "git " + args[0], Path: string(out), Err: err}
				}
			}
		}
		return nil
	}}
}

func gitOut(t *testing.T, repo string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func runJobThrough(t *testing.T, c *chainRun, step runner.Step, spec JobSpec) (started, done JobStatus) {
	t.Helper()
	c.fake.Script("worker", step)
	spec.Project, spec.Base = c.slug, "main"
	st, err := c.eng.StartJob(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	return st, waitJob(t, c, st.ID)
}

func assertNoJobCheckout(t *testing.T, c *chainRun, started, done JobStatus) {
	t.Helper()
	if done.Worktree != "" {
		t.Errorf("a finished job still names its checkout: %q", done.Worktree)
	}
	if started.Worktree != "" {
		if _, err := os.Stat(started.Worktree); !os.IsNotExist(err) {
			t.Errorf("the job's checkout %s is still on disk: %v", started.Worktree, err)
		}
		if list := gitOut(t, c.repo, "worktree", "list"); strings.Contains(list, "job-"+done.ID) {
			t.Errorf("git still lists the job's worktree:\n%s", list)
		}
	}
}

// UNIFIED-176: a job's checkout is removed when the job ends, but what the agent wrote for the
// coordinator stays with the job.
func TestFinishedJobRemovesItsCheckoutAndKeepsTheAgentsReport(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	started, done := runJobThrough(t, c, jobAgent(map[string]string{"DONE.txt": "changed a.txt\n", "RESULT.json": `{"ok":true}`}, false), JobSpec{Prompt: "x"})
	if done.State != "done" {
		t.Fatalf("job = %+v", done)
	}
	assertNoJobCheckout(t, c, started, done)
	if done.Report == nil || done.Report.Done != "changed a.txt\n" || done.Report.Result != `{"ok":true}` || done.Report.Blocked != "" {
		t.Fatalf("report = %+v", done.Report)
	}
	again, err := c.eng.GetJob(context.Background(), done.ID)
	if err != nil || again.Report == nil || again.Report.Done != "changed a.txt\n" || again.Worktree != "" {
		t.Fatalf("the saved job lost its report or checkout state: %+v, %v", again, err)
	}
}

func TestFinishedJobReportCarriesBlockedAndIsCut(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	big := strings.Repeat("x", jobReportLimit+500)
	_, done := runJobThrough(t, c, jobAgent(map[string]string{"BLOCKED.txt": "no network\n", "DONE.txt": big}, false), JobSpec{Prompt: "x"})
	if done.Report == nil || done.Report.Blocked != "no network\n" {
		t.Fatalf("report = %+v", done.Report)
	}
	if got := len(done.Report.Done); got != jobReportLimit {
		t.Fatalf("a long DONE.txt was kept at %d bytes, want it cut at %d", got, jobReportLimit)
	}
}

func TestFinishedJobKeepsWhatTheAgentCommitted(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	_, done := runJobThrough(t, c, jobAgent(map[string]string{"a.txt": "one\n"}, true), JobSpec{Prompt: "x"})
	if done.Base == "" || done.Commit == "" || done.Commit == done.Base {
		t.Fatalf("base %q commit %q: the agent's commit was not recorded", done.Base, done.Commit)
	}
	if got := gitOut(t, c.repo, "rev-parse", "refs/agentflow-jobs/"+done.ID); got != done.Commit {
		t.Fatalf("ref = %s, want %s", got, done.Commit)
	}
	if got := gitOut(t, c.repo, "show", done.Commit+":a.txt"); got != "one" {
		t.Fatalf("a.txt in the kept commit = %q", got)
	}
}

func TestFinishedJobKeepsWorkTheAgentLeftUncommitted(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	started, done := runJobThrough(t, c, jobAgent(map[string]string{"b.txt": "left over\n", "DONE.txt": "d"}, false), JobSpec{Prompt: "x"})
	assertNoJobCheckout(t, c, started, done)
	if done.Commit == "" {
		t.Fatalf("uncommitted work was thrown away with the checkout: %+v", done)
	}
	if got := gitOut(t, c.repo, "show", done.Commit+":b.txt"); got != "left over" {
		t.Fatalf("b.txt in the kept commit = %q", got)
	}
}

func TestFinishedJobThatChangedNothingKeepsNoCommit(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	_, done := runJobThrough(t, c, jobAgent(nil, false), JobSpec{Prompt: "x"})
	if done.Commit != "" {
		t.Fatalf("commit = %q for a job that changed nothing", done.Commit)
	}
	if out := gitOut(t, c.repo, "for-each-ref", "refs/agentflow-jobs/"); out != "" {
		t.Fatalf("refs left behind: %s", out)
	}
}

func TestFailedJobRemovesItsCheckoutToo(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	started, done := runJobThrough(t, c, runner.Step{ErrClass: runner.ErrCrash}, JobSpec{Prompt: "x"})
	if done.State != "failed" {
		t.Fatalf("job = %+v", done)
	}
	assertNoJobCheckout(t, c, started, done)
}

func TestVerifyJobRemovesItsCheckoutToo(t *testing.T) {
	c := newChainRun(t, nil, chainDefs()[:1])
	st, err := c.eng.StartJob(context.Background(), JobSpec{Project: c.slug, Kind: "verify", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, c, st.ID)
	if done.State != "done" {
		t.Fatalf("job = %+v", done)
	}
	assertNoJobCheckout(t, c, st, done)
}
