package engine

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The checks of a project build the same things again and again. AF keeps what the last merged version built, and
// every check starts with a copy of that. What the merged version no longer uses goes. The copy shares its space on the disk with the original. Where a disk cannot
// do that, a check starts with nothing. Only merged code adds to it: no task can put something into another's check.

// buildCachesDir holds one build cache for each project, under the data directory.
const buildCachesDir = "build-caches"

// homeBuildCache is where Go keeps what it built, in the home folder of a check.
var homeBuildCache = filepath.Join(".cache", "go-build")

func (e *Engine) buildCache(project string) string {
	return filepath.Join(e.deps.DataDir, buildCachesDir, project)
}

// startWithBuildCache gives the home folder of a check what the project's last merged version built.
func (e *Engine) startWithBuildCache(ctx context.Context, project, home string) {
	to := filepath.Join(home, homeBuildCache)
	if isDir(to) {
		return
	}
	e.buildCacheMu.Lock()
	defer e.buildCacheMu.Unlock()
	from := e.buildCache(project)
	if !isDir(from) || os.MkdirAll(filepath.Dir(to), 0o700) != nil {
		return
	}
	err := copySharing(ctx, from, to)
	if err == nil {
		err = forgetTestResults(to, e.deps.Clock().UnixNano())
	}
	if err == nil {
		err = lookUnused(to)
	}
	if err != nil {
		_, _ = removeCleanPath(to, nil)
	}
}

// testExpireFile is where Go reads from when on test results count. AF writes it when a check starts, so its date is
// also the start of the check.
const testExpireFile = "testexpire.txt"

// forgetTestResults has Go run every test again, as "go clean -testcache" does.
func forgetTestResults(cache string, now int64) error {
	return os.WriteFile(filepath.Join(cache, testExpireFile), fmt.Appendf(nil, "%d\n", now), 0o600)
}

// unusedFor is how long ago everything in a new copy seems to have been used. Go gives a file it uses a new date only
// when the last use was more than an hour ago, and removes what nobody used for five days.
const unusedFor = 2 * time.Hour

// lookUnused gives every built file an older date than the start of the check. What the check uses gets a new one.
func lookUnused(cache string) error {
	start, err := os.Stat(filepath.Join(cache, testExpireFile))
	if err != nil {
		return err
	}
	old := start.ModTime().Add(-unusedFor)
	for _, path := range builtFiles(cache) {
		if err := os.Chtimes(path, old, old); err != nil {
			return err
		}
	}
	return nil
}

// dropUnused removes what a check started with and did not use.
func dropUnused(cache string) {
	start, err := os.Stat(filepath.Join(cache, testExpireFile))
	if err != nil {
		return // it started with nothing
	}
	for _, path := range builtFiles(cache) {
		if fi, err := os.Stat(path); err == nil && fi.ModTime().Before(start.ModTime()) {
			_ = os.Remove(path)
		}
	}
}

// builtFiles lists what Go built: its files are in folders, and what is beside the folders is about the cache itself.
func builtFiles(cache string) []string {
	files, _ := filepath.Glob(filepath.Join(cache, "*", "*"))
	return files
}

// keepBuildCache keeps what the checks of a merged version built. Only after all of the project's checks (whole) does
// what they did not use go. The cache is a help only, so a failure stops nothing.
func (e *Engine) keepBuildCache(ctx context.Context, p store.Project, home string, whole bool) {
	from, to := filepath.Join(home, homeBuildCache), e.buildCache(p.Slug)
	if !isDir(from) {
		return
	}
	if whole {
		dropUnused(from)
	}
	e.buildCacheMu.Lock()
	defer e.buildCacheMu.Unlock()
	if err := replaceSharing(ctx, from, to); err != nil {
		log.Printf("agentflow: build cache of %s not kept: %v", p.Slug, err)
	}
}

func replaceSharing(ctx context.Context, from, to string) error {
	next := to + ".next"
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	if _, err := removeCleanPath(next, nil); err != nil {
		return err
	}
	if err := copySharing(ctx, from, next); err != nil {
		_, _ = removeCleanPath(next, nil)
		return err
	}
	if _, err := removeCleanPath(to, nil); err != nil {
		return err
	}
	return os.Rename(next, to)
}

// dropBuildCaches removes what Go built for a step that has ended: hundreds of megabytes that say nothing about the step
// and can be built again. Debug mode does not keep them either.
func (e *Engine) dropBuildCaches(stage int64) {
	homes, _ := filepath.Glob(filepath.Join(e.StageDir(stage), "*"))
	for _, home := range homes {
		dropBuildCache(home)
	}
}

// dropBuildCache removes what Go built with this home folder.
func dropBuildCache(home string) {
	cache := filepath.Join(home, homeBuildCache)
	if !isDir(cache) {
		return
	}
	if _, err := removeCleanPath(cache, nil); err != nil {
		log.Printf("agentflow: build cache in %s not removed: %v", home, err)
	}
}

// copySharing copies a folder so that both share their space on the disk until one of them changes.
func copySharing(ctx context.Context, from, to string) error {
	args := []string{"-a", "--reflink=always", from, to}
	if runtime.GOOS == "darwin" {
		args = []string{"-Rcp", from, to}
	}
	out, err := exec.CommandContext(ctx, "cp", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("cp: %w: %s", err, clip(string(out), 200))
	}
	return nil
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}
