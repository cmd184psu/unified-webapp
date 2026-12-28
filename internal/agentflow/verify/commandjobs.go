package verify

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// commandJob is one command of a check with the sandbox it runs in and what came of it.
type commandJob struct {
	argv     Argv
	spec     sandbox.Spec
	timeout  time.Duration
	writable bool
	track    TrackFunc
	module   string
	result   CommandResult
	err      error
	progress *progress
}

func commandJobs(cfg FeedbackConfig, cmds []Argv, timeout time.Duration) []*commandJob {
	module := modulePath(cfg.Spec.Worktree)
	tell := &progress{to: cfg.Log}
	jobs := make([]*commandJob, len(cmds))
	for i, argv := range cmds {
		spec := cfg.Spec
		if spec.Docker != nil {
			// The commands run at once, each in its own container: one name each (AF-12).
			d := *spec.Docker
			d.Name = fmt.Sprintf("%s-c%d", d.Name, i)
			spec.Docker = &d
		}
		jobs[i] = &commandJob{argv: argv, spec: spec, timeout: timeout, writable: cfg.WritableWorktree, track: cfg.Track, module: module, progress: tell}
	}
	return jobs
}

// runJobs runs the commands at the same time. Commands that may write would disturb each other in one folder: a
// build takes away files that another command reads. So the first one, which is the build, runs alone, and each
// of the others then gets its own copy of the folder as the first one left it.
func runJobs(ctx context.Context, cfg FeedbackConfig, jobs []*commandJob) error {
	if !cfg.WritableWorktree || len(jobs) < 2 {
		runTogether(ctx, jobs)
		return nil
	}
	runTogether(ctx, jobs[:1])
	for i, j := range jobs[1:] {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		own := fmt.Sprintf("%s-%d", cfg.Spec.Worktree, i+2)
		defer os.RemoveAll(own)
		if err := CopyWorktree(own, cfg.Spec.Worktree); err != nil {
			return err
		}
		j.spec.Worktree = own
	}
	runTogether(ctx, jobs[1:])
	return nil
}

func runTogether(ctx context.Context, jobs []*commandJob) {
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go j.run(ctx, &wg)
	}
	wg.Wait()
}

func (j *commandJob) run(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	j.progress.say("%s started", j.argv)
	start := time.Now()
	j.result, j.err = runOne(ctx, j.spec, j.argv, j.timeout, j.writable, j.track)
	j.progress.ended(j.result, j.err, time.Since(start))
	if j.err == nil {
		j.result.Failures = fingerprint(j.result, j.module)
	}
}
