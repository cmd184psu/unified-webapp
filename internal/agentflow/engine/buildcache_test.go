package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// buildInto puts something built into the cache of a check's home folder.
func buildInto(t *testing.T, home, folder, text string) {
	t.Helper()
	dir := filepath.Join(home, homeBuildCache, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "abc-d"), text)
}

// A check starts with what the last merged version of its project built, and still runs every test.
func TestAChecksHomeStartsWithTheProjectsBuildCache(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("copies that share their space need a disk that can do it")
	}
	h := newHarness(t)
	h.start()
	ctx, merged, next, other := t.Context(), t.TempDir(), t.TempDir(), t.TempDir()
	buildInto(t, merged, "ab", "built")
	h.eng.keepBuildCache(ctx, store.Project{Slug: "shop"}, merged)

	h.eng.startWithBuildCache(ctx, "shop", next)
	if got, err := os.ReadFile(filepath.Join(next, homeBuildCache, "ab", "abc-d")); err != nil || string(got) != "built" {
		t.Fatalf("%q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(next, homeBuildCache, "testexpire.txt")); err != nil || !strings.HasSuffix(string(got), "\n") {
		t.Errorf("Go would take test results of the merged version: %q, %v", got, err)
	}

	// What a task's check builds stays with that check.
	buildInto(t, next, "cd", "from a task")
	h.eng.startWithBuildCache(ctx, "shop", other)
	if _, err := os.Stat(filepath.Join(other, homeBuildCache, "cd")); err == nil {
		t.Error("another check sees what a task's check built")
	}
	empty := t.TempDir()
	h.eng.startWithBuildCache(ctx, "library", empty)
	if isDir(filepath.Join(empty, homeBuildCache)) {
		t.Error("a check got what another project built")
	}
}

// The next merge replaces what was kept.
func TestTheNextMergeReplacesTheBuildCache(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("copies that share their space need a disk that can do it")
	}
	h := newHarness(t)
	h.start()
	ctx, p := t.Context(), store.Project{Slug: "shop"}
	for _, text := range []string{"first", "second"} {
		home := t.TempDir()
		buildInto(t, home, "ab", text)
		h.eng.keepBuildCache(ctx, p, home)
	}
	h.eng.keepBuildCache(ctx, p, t.TempDir()) // a check that built nothing
	if got, err := os.ReadFile(filepath.Join(h.eng.buildCache("shop"), "ab", "abc-d")); err != nil || string(got) != "second" {
		t.Errorf("%q, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(h.eng.deps.DataDir, buildCachesDir, "*.next")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// What Go built for a step goes when the step ends, and everything else of the step stays.
func TestAStepThatEndedKeepsNoBuildCache(t *testing.T) {
	h := newHarness(t)
	h.start()
	dir := h.eng.StageDir(7)
	for _, home := range []string{"home", "regression-base"} {
		buildInto(t, filepath.Join(dir, home), "ab", "built")
		writeFile(t, filepath.Join(dir, home, "report.txt"), "what happened\n")
	}
	h.eng.dropBuildCaches(7)
	for _, home := range []string{"home", "regression-base"} {
		if isDir(filepath.Join(dir, home, homeBuildCache)) {
			t.Errorf("%s still has its build cache", home)
		}
		if _, err := os.Stat(filepath.Join(dir, home, "report.txt")); err != nil {
			t.Error(err)
		}
	}
}
