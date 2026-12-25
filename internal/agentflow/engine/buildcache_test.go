package engine

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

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
	h.eng.keepBuildCache(ctx, store.Project{Slug: "shop"}, merged, true)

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
		h.eng.keepBuildCache(ctx, p, home, true)
	}
	h.eng.keepBuildCache(ctx, p, t.TempDir(), true) // a check that built nothing
	if got, err := os.ReadFile(filepath.Join(h.eng.buildCache("shop"), "ab", "abc-d")); err != nil || string(got) != "second" {
		t.Errorf("%q, %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(h.eng.deps.DataDir, buildCachesDir, "*.next")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// Only what the last complete check used is kept, or the cache would grow with every merge. A check that runs a part of
// the project's checks says nothing about the rest.
func TestTheBuildCacheKeepsOnlyWhatWasUsed(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("copies that share their space need a disk that can do it")
	}
	h := newHarness(t)
	h.start()
	ctx, p, first := t.Context(), store.Project{Slug: "shop"}, t.TempDir()
	for _, folder := range []string{"aa", "bb", "cc"} {
		buildInto(t, first, folder, "built")
	}
	h.eng.keepBuildCache(ctx, p, first, true)
	for _, tc := range []struct {
		whole bool
		used  string
		want  string
	}{{false, "aa", "aa bb cc"}, {true, "aa", "aa"}} {
		home := t.TempDir()
		h.eng.startWithBuildCache(ctx, "shop", home)
		useAsGoDoes(t, filepath.Join(home, homeBuildCache, tc.used, "abc-d"))
		h.eng.keepBuildCache(ctx, p, home, tc.whole)
		var got []string
		for _, folder := range []string{"aa", "bb", "cc"} {
			if fileThere(h, folder) {
				got = append(got, folder)
			}
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("whole %v: kept %v, want %s", tc.whole, got, tc.want)
		}
	}
}

func fileThere(h *harness, folder string) bool {
	_, err := os.Stat(filepath.Join(h.eng.buildCache("shop"), folder, "abc-d"))
	return err == nil
}

// useAsGoDoes marks a file as used. Go does that only when the last use was more than an hour ago.
func useAsGoDoes(t *testing.T, path string) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if now := time.Now(); now.Sub(fi.ModTime()) >= time.Hour {
		if err := os.Chtimes(path, now, now); err != nil {
			t.Fatal(err)
		}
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
	writeFile(t, filepath.Join(dir, "answer.json"), "{}\n")
	var said bytes.Buffer
	log.SetOutput(&said)
	h.eng.dropBuildCaches(7)
	log.SetOutput(os.Stderr)
	if said.Len() > 0 {
		t.Errorf("a plain file is no home folder, and nothing to report: %s", said.String())
	}
	for _, home := range []string{"home", "regression-base"} {
		if isDir(filepath.Join(dir, home, homeBuildCache)) {
			t.Errorf("%s still has its build cache", home)
		}
		if _, err := os.Stat(filepath.Join(dir, home, "report.txt")); err != nil {
			t.Error(err)
		}
	}
}

// The code before the work is measured once. What was built for that is not kept until the whole step is deleted.
func TestTheMeasurementOfTheCodeBeforeKeepsNoBuildCache(t *testing.T) {
	build := `mkdir -p "$HOME/` + homeBuildCache + `/aa" && echo built > "$HOME/` + homeBuildCache + `/aa/abc-d"`
	c := newChainRun(t, []string{"sh check.sh"}, chainDefs()[:1])
	writeFile(t, filepath.Join(c.repo, "check.sh"), build+"\n")
	gitT(t, c.repo, "add", "-A")
	gitT(t, c.repo, "commit", "-q", "-m", "check")
	c.script(1, reviewPass, nil)
	c.run()
	c.waitComplete()
	p, err := c.st.GetProject(t.Context(), c.slug)
	if err != nil {
		t.Fatal(err)
	}
	p.FeedbackCmds = append(p.FeedbackCmds, "sh check.sh again") // a new check is measured on the code before
	if err := c.eng.ensureBaseline(t.Context(), p, c.effort, c.repo); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(c.eng.deps.DataDir, "baselines", strconv.FormatInt(c.effort, 10))
	if !isDir(home) {
		t.Fatal("nothing was measured")
	}
	if isDir(filepath.Join(home, homeBuildCache)) {
		t.Error("what was built for the measurement is still there")
	}
}
