package engine

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func tempScript(t *testing.T, plan CleanPlan) string {
	t.Helper()
	data := t.TempDir()
	s, err := WriteCleanScript(data, plan)
	if err != nil {
		t.Fatalf("WriteCleanScript: %v", err)
	}
	return s
}

func tempScriptAt(t *testing.T, data string, plan CleanPlan) string {
	t.Helper()
	s, err := WriteCleanScript(data, plan)
	if err != nil {
		t.Fatalf("WriteCleanScript: %v", err)
	}
	return s
}

func scriptGuardDoc(script string) string {
	b, _ := os.ReadFile(script)
	var doc string
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line := bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("# guard:")) {
			doc = string(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("# guard:"))))
		}
	}
	return doc
}

func listScriptPaths(script string) []string {
	b, _ := os.ReadFile(script)
	var out []string
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		line := bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("_p=")) {
			v := bytes.TrimPrefix(line, []byte("_p="))
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = v[1 : len(v)-1]
			}
			out = append(out, string(v))
		}
	}
	return out
}

func guard(doc string) func() bool {
	if doc == "effort is obsolete" || doc == "no stage is running" {
		return func() bool { return false }
	}
	return func() bool { return true }
}

func TestCleanScriptShN(t *testing.T) {
	script := tempScript(t, CleanPlan{EffortID: 1, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: "/tmp/x", Guard: nil},
	}})
	out, err := exec.Command("sh", "-n", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -n %s: %v\n%s", script, err, out)
	}
}

func TestCleanScriptListsEveryPath(t *testing.T) {
	p1 := "/tmp/a"
	p2 := "/tmp/b"
	script := tempScript(t, CleanPlan{EffortID: 2, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p1, Guard: nil},
		{Kind: CleanRemovePath, Path: p2, Guard: nil},
	}})
	plan := listScriptPaths(script)
	if len(plan) != 2 || plan[0] != p1 || plan[1] != p2 {
		t.Fatalf("plan = %v, want [%s %s]", plan, p1, p2)
	}
}

func TestCleanScriptGuardsEachDestructiveLine(t *testing.T) {
	p := "/tmp/guard"
	script := tempScript(t, CleanPlan{EffortID: 3, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p, Guard: guard("inside AF data dir")},
	}})
	doc := scriptGuardDoc(script)
	if doc == "" {
		t.Fatal("expected a guard doc line")
	}
	if len(listScriptPaths(script)) != 1 || listScriptPaths(script)[0] != p {
		t.Fatalf("plan = %v, want [%s]", listScriptPaths(script), p)
	}
}

func TestCleanScriptPrintsBytesFreed(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "bytes")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte{0xAB}, 4096), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	script := tempScriptAt(t, data, CleanPlan{EffortID: 4, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p, Guard: nil},
	}})
	out, err := exec.Command("bash", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash %s: %v\n%s", script, err, out)
	}
	if !bytes.Contains(out, []byte("bytes freed:")) {
		t.Fatalf("script did not print bytes: %s", out)
	}
}

func TestCleanScriptRemovedOnlyByOwnerRm(t *testing.T) {
	script := tempScript(t, CleanPlan{EffortID: 5, Actions: nil})
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("script does not exist: %v", err)
	}
	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("script removed itself: %v", err)
	}
}

func TestCleanScriptMergedFixtureRemovesExactlyPlannedItems(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "planned")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	unp := filepath.Join(data, "unplanned")
	if err := os.MkdirAll(unp, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := tempScriptAt(t, data, CleanPlan{EffortID: 6, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p, Guard: nil},
	}})
	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	plannedExists, _ := os.Stat(p)
	unplannedExists, _ := os.Stat(unp)
	if plannedExists != nil {
		t.Fatalf("planned path remains: %v", plannedExists)
	}
	if unplannedExists == nil {
		t.Fatalf("unplanned path was removed: %v", unplannedExists)
	}
}

func TestCleanScriptUnmergedEffortRemovesNothing(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "keep")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := tempScriptAt(t, data, CleanPlan{EffortID: 8, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p},
	}, Repo: "/no/such/repo", ReleaseCommit: "deadbeef", Branch: "release"})
	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("unmerged effort lost a path: %v", err)
	}
}

func TestCleanScriptRunningEffortRemovesNothing(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "keep")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := tempScriptAt(t, data, CleanPlan{EffortID: 9, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p},
	}, AllowedRoots: []string{data}})
	// Make a stage running after rendering: create the AF database with a
	// non-done stage for this effort.
	dbPath := filepath.Join(data, "agentflow.db")
	if out, err := exec.Command("sqlite3", dbPath, "CREATE TABLE stages (id INTEGER PRIMARY KEY, effort INTEGER, attempt INTEGER, state TEXT); INSERT INTO stages (effort, attempt, state) VALUES (9, NULL, 'running');").CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v\n%s", err, out)
	}
	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("running effort lost a path: %v", err)
	}
}

func TestCleanScriptLiveModeEndsInSameState(t *testing.T) {
	data := t.TempDir()
	marker := filepath.Join(data, "cleanplan-live-"+t.Name()+"")
	if err := os.WriteFile(marker, make([]byte, 1200), 0o644); err != nil {
		t.Fatalf("create marker: %v", err)
	}
	plan := CleanPlan{EffortID: 7, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: marker, Guard: func() bool { return true }},
	}}
	script := tempScriptAt(t, data, plan)
	out, err := exec.Command("bash", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash %s: %v\n%s", script, err, out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("script mode did not remove marker: %v", err)
	}
	if !bytes.Contains(out, []byte("bytes freed:")) {
		t.Fatalf("script did not print bytes: %s", out)
	}
	if _, err := os.Stat(filepath.Join(data, "cleanplan-summary.json")); !os.IsNotExist(err) {
		t.Fatalf("script left a summary file: %v", err)
	}
}

func TestCleanScriptLiveModeEndsInSameStateWithGuard(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "live")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	plan := CleanPlan{EffortID: 8, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p},
	}, AllowedRoots: []string{t.TempDir()}}
	script := tempScriptAt(t, data, plan)
	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	if _, err := os.Stat(p); os.IsNotExist(err) {
		t.Fatalf("script mode removed a path the guard rejected: %v", err)
	}
}

func TestCleanEffortScriptModeWritesScriptAndStops(t *testing.T) {
	ctx := context.Background()
	h, effort, _ := obsoleteMergedFixture(t)
	st := h.st
	data := h.eng.deps.DataDir

	sg, err := st.CreateStage(ctx, store.StageSpec{Effort: effort, Role: "worker", Backend: "b", Model: "m1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.StartStage(ctx, sg.ID, "job"); err != nil {
		// ignore
	}
	if err := st.FinishStage(ctx, sg.ID, model.OutcomePassed, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.eng.StageDir(sg.ID), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := h.eng.cleanEffort(ctx, effort); err != nil {
		t.Fatalf("cleanEffort: %v", err)
	}

	script := filepath.Join(data, "cleanup-effort-"+strconv.FormatInt(effort, 10)+".sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("script not written: %v", err)
	}
	if _, err := os.Stat(h.eng.StageDir(sg.ID)); err != nil {
		t.Fatalf("stage folder removed in script mode: %v", err)
	}
	if _, err := st.GetEffort(ctx, effort); err != nil {
		t.Fatalf("effort row removed in script mode: %v", err)
	}
}

func TestCleanScriptEligibilityChangedAfterRenderingPreservesFiles(t *testing.T) {
	data := t.TempDir()
	repo := t.TempDir()
	gitT(t, repo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(repo, "README"), "start\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "initial")
	gitT(t, repo, "branch", "release", "main")
	gitT(t, repo, "switch", "-q", "release")
	writeFile(t, filepath.Join(repo, "merged.txt"), "merged\n")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-qm", "release commit")
	commit := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "switch", "-q", "main")

	p := filepath.Join(data, "keep")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	script := tempScriptAt(t, data, CleanPlan{EffortID: 11, Actions: []CleanAction{
		{Kind: CleanRemovePath, Path: p},
	}, Repo: repo, ReleaseCommit: commit, Branch: "release", AllowedRoots: []string{data, repo}})

	// Make the release commit unreachable after rendering.
	gitT(t, repo, "update-ref", "refs/heads/release", "main")

	if err := exec.Command("bash", script).Run(); err != nil {
		t.Fatalf("bash %s: %v", script, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("eligibility change did not preserve file: %v", err)
	}
}

// A stage home holding a read-only Go module cache must be removed by the
// script (it runs under set -e), not abort it.
func TestCleanScriptRemovesReadOnlyTrees(t *testing.T) {
	data := t.TempDir()
	p := filepath.Join(data, "stages", "7")
	mod := filepath.Join(p, "home", "go", "pkg", "mod", "x.org", "m@v1")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mod, "a_test.go"), []byte("package m"), 0o444); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{mod, filepath.Dir(mod), filepath.Join(p, "home", "go", "pkg", "mod")} {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(data, func(q string, d os.DirEntry, _ error) error { _ = os.Chmod(q, 0o755); return nil })
	})
	script := tempScriptAt(t, data, CleanPlan{EffortID: 6, Actions: []CleanAction{{Kind: CleanRemovePath, Path: p}}})
	if out, err := exec.Command("sh", script).CombinedOutput(); err != nil {
		t.Fatalf("sh %s: %v\n%s", script, err, out)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("read-only stage home remains: %v", err)
	}
}
