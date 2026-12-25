package api

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Every page of an effort shows how much of the disk it takes, and what all efforts take together. Adding that up
// reads every file name AF has, which can take minutes. So a page never waits for it: it shows what was measured last,
// and nothing before the first time.

// measuringShare keeps AF from reading the disk all the time while a page is open: what took a second to measure is
// kept for this many seconds.
const measuringShare = 100

// diskUses is what was measured last.
type diskUses struct {
	mu       sync.Mutex
	efforts  map[int64]int64
	total    int64
	again    time.Time
	measures bool
}

// diskUse is what an effort and all efforts together take on the disk, as far as it is known.
func (a *API) diskUse(ctx context.Context, effort int64) (int64, int64) {
	a.disk.mu.Lock()
	defer a.disk.mu.Unlock()
	if !a.disk.measures && time.Now().After(a.disk.again) {
		a.disk.measures = true
		go a.measureDiskUse(context.WithoutCancel(ctx))
	}
	return a.disk.efforts[effort], a.disk.total
}

// measureDiskUse adds up the files of every effort.
func (a *API) measureDiskUse(ctx context.Context) {
	start, efforts, total := time.Now(), map[int64]int64{}, int64(0)
	projects, _ := a.deps.Store.ListProjects(ctx)
	for _, p := range projects {
		efs, _ := a.deps.Store.ListEfforts(ctx, p.Slug)
		for _, ef := range efs {
			efforts[ef.ID] = a.effortDiskUse(ctx, ef)
			total += efforts[ef.ID]
		}
	}
	a.disk.mu.Lock()
	defer a.disk.mu.Unlock()
	a.disk.efforts, a.disk.total, a.disk.measures = efforts, total, false
	a.disk.again = time.Now().Add(max(time.Minute, measuringShare*time.Since(start)))
}

// effortDiskUse sums what one effort takes on the disk (FR7).
func (a *API) effortDiskUse(ctx context.Context, ef model.Effort) int64 {
	dataDir := filepath.Dir(filepath.Dir(a.deps.Engine.CleanSummaryPath(1)))
	var total int64
	stages, _ := a.deps.Store.ListEffortStages(ctx, ef.ID)
	for _, st := range stages {
		total += dirSize(a.deps.Engine.StageDir(st.ID))
		total += dirSize(filepath.Join(dataDir, "reviews", strconv.FormatInt(st.ID, 10)))
	}
	proj, _ := a.deps.Store.GetProject(ctx, ef.Project)
	wtRoot := filepath.Join(dataDir, "worktrees")
	if a.deps.Git != nil {
		wtRoot = a.deps.Git.WorktreeRoot()
	}
	total += dirSize(filepath.Join(wtRoot, proj.Slug, "effort-"+strconv.FormatInt(ef.ID, 10)))
	for _, sub := range []string{"queues", "results"} {
		total += pathSize(filepath.Join(dataDir, sub, strconv.FormatInt(ef.ID, 10)))
	}
	for _, name := range []string{"queue-" + strconv.FormatInt(ef.ID, 10), "result-" + strconv.FormatInt(ef.ID, 10)} {
		total += pathSize(filepath.Join(dataDir, name))
	}
	total += dirSize(filepath.Join(dataDir, "baselines", strconv.FormatInt(ef.ID, 10)))
	// Effort-scoped scratch (tests and ad hoc artifacts) lives under stages/<effort>.
	total += dirSize(filepath.Join(dataDir, "stages", strconv.FormatInt(ef.ID, 10)))
	tasks, _ := a.deps.Store.ListTasks(ctx, ef.ID)
	for _, t := range tasks {
		total += dirSize(filepath.Join(dataDir, "tasks", strconv.FormatInt(t.ID, 10)))
	}
	return total
}

// dirSize returns the total size, in bytes, of the regular files beneath p.
func dirSize(p string) int64 {
	info, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(p, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d != nil && !d.IsDir() {
			if fi, ierr := d.Info(); ierr == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// pathSize is an alias for dirSize, for a single file or directory.
func pathSize(p string) int64 { return dirSize(p) }
