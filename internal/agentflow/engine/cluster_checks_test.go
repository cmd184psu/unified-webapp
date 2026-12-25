package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
	"cmd184psu/unified-webapp/internal/agentflow/verify"
)

func TestWhichCommandsRunTests(t *testing.T) {
	for cmd, want := range map[string]bool{
		"go test ./...":                  true,
		"node --test":                    true,
		"npm run test:web":               true,
		"python3 -m unittest discover":   true,
		"python3 -m pytest -q":           true,
		"python3 -I check.py":            true,
		"sh scripts/checks.sh":           true,
		"npx vitest run":                 true,
		"go build ./...":                 false,
		"go vet ./...":                   false,
		"npm run -s typecheck":           false,
		"cargo check":                    false,
		"node --check app.js":            false,
		"npm run -s build":               false,
		"dotnet build Latest.sln":        false,
		"gofmt -l internal/contestant.x": false,
	} {
		if got := isTestCommand(strings.Fields(cmd)); got != want {
			t.Errorf("%s: %v, want %v", cmd, got, want)
		}
	}
}

// setupChain is a setup task whose copy holds loans_test.go.
func setupChain(t *testing.T) *chain {
	t.Helper()
	wt := t.TempDir()
	if err := os.WriteFile(filepath.Join(wt, "loans_test.go"), []byte("package x\n\nfunc TestHelper(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &chain{att: model.Attempt{Worktree: wt}, task: model.Task{TaskDef: model.TaskDef{
		Key: "T1", Cluster: "loans", Part: model.PartSetup, FilesTouched: []string{"loans.go", "loans_test.go"}}}}
}

// S9: the tests of a group have to run and fail, and nothing else may break.
func TestWhatAFailingTestRunMustLookLike(t *testing.T) {
	c := setupChain(t)
	planned := []schema.PlanTest{{Task: "T2", File: "loans_test.go", Name: "TestLoan/a week"}, {Task: "T9", File: "web_test.go", Name: "TestPage"}, {Task: "T3", File: "app.test.js", Name: "shows the total"}}
	c.task.FilesTouched = append(c.task.FilesTouched, "app.test.js")
	base := verify.Baseline{Failures: []verify.Failure{{Sig: "go test|x|TestOld"}}}
	goRun := verify.Argv{"go", "test", "./..."}
	for name, tc := range map[string]struct {
		run  verify.CommandResult
		want string // empty when it is as it should be
	}{
		"a planned test fails":           {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|TestLoan/a_week"}}}, ""},
		"another group's test fails":     {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|TestPage"}}}, ""},
		"an extra test of its own fails": {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|TestHelper"}}}, ""},
		"older code breaks":              {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|TestLoan"}, {Sig: "go test|x|TestSaves"}}}, "TestSaves fails now"},
		"only an old failure":            {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|TestOld"}}}, "pass already"},
		"the package does not build":     {verify.CommandResult{Argv: goRun, ExitCode: 1, Failures: []verify.Failure{{Sig: "go test|x|FAIL"}}}, "do not build"},
		"all pass":                       {verify.CommandResult{Argv: goRun}, "pass already"},
		"no end":                         {verify.CommandResult{Argv: goRun, TimedOut: true, Failures: []verify.Failure{{Sig: "go test ./...|timeout"}}}, "did not end in time"},
		"a page test by name":            {verify.CommandResult{Argv: verify.Argv{"node", "--test"}, ExitCode: 1, Output: "not ok 1 - shows the total", Failures: []verify.Failure{{Sig: "node --test|not ok"}}}, ""},
		"a page test that did not run":   {verify.CommandResult{Argv: verify.Argv{"node", "--test"}, ExitCode: 1, Output: "SyntaxError: Unexpected token", Failures: []verify.Failure{{Sig: "node --test|SyntaxError"}}}, "names none of the planned tests"},
		"and it says what is missing":    {verify.CommandResult{Argv: verify.Argv{"node", "--test"}, ExitCode: 1, Output: "AssertionError: 1 !== 2", Failures: []verify.Failure{{Sig: "node --test|AssertionError"}}}, "prints its planned name when it fails: \"shows the total\""},
	} {
		check := testsFirstCheck(c, []verify.CommandResult{tc.run}, planned, base)
		got := strings.Join(check.Details, "|")
		if check.Pass != (tc.want == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: pass %v, %q, want %q", name, check.Pass, got, tc.want)
		}
	}
}

// C10: a fault goes to the part whose test failed, else to the part whose file it names.
func TestWhoIsAtFault(t *testing.T) {
	part := func(key, kind string, files ...string) model.Task {
		return model.Task{TaskDef: model.TaskDef{Key: key, Title: key, Prompt: "Build " + key, Acceptance: []string{"a"}, FilesTouched: files, Cluster: "g", Part: kind}}
	}
	closing := part("g", model.PartClose, "loans.go", "store/due.go", "loans_test.go")
	tasks := []model.Task{part("T1", model.PartSetup, "loans.go", "store/due.go", "loans_test.go"), part("T2", model.PartFile, "loans.go"),
		part("T3", model.PartFile, "store/due.go"), part("T3-R1", model.PartRepair, "store/due.go"), closing}
	planned := []schema.PlanTest{{Task: "T3", File: "loans_test.go", Name: "TestDue"}, {Task: "T2", File: "loans_test.go", Name: "TestLoan"}}
	for text, want := range map[string]string{
		"go test|x|TestDue\nloans_test.go:12: got 0": "T3",
		"loans.go:14: the name is not trimmed":       "T2",
		"store/due.go: adds a day too many":          "T3",
		"go vet|due.go:3: unreachable code":          "T3",
		"loans_test.go: tests nothing":               "T1",
		"the group has no place for a refund":        "",
	} {
		if got := newFaultFinder(tasks, closing, planned, t.TempDir()).partFor(text); got != want {
			t.Errorf("%q goes to %q, want %q", text, got, want)
		}
	}
	f := newFaultFinder(tasks, closing, planned, t.TempDir())
	f.sort([]string{"loans.go is wrong", "loans.go is slow", "store/due.go is wrong", "loans_test.go tests nothing", "nothing fits"})
	got := ""
	for _, d := range f.repairs() {
		got += d.Key + ":" + strings.Join(d.FilesTouched, ",") + ":" + strings.Join(d.DependsOn, ",") + " "
		if d.Cluster != "g" || d.Part != model.PartRepair {
			t.Errorf("%s is not a repair in the group", d.Key)
		}
	}
	if want := "T1-R1:loans_test.go: T2-R1:loans.go: T3-R2:store/due.go: g-R1:loans.go,store/due.go,loans_test.go:T1-R1,T2-R1,T3-R2 "; got != want {
		t.Errorf("repairs = %q\nwant      %q", got, want)
	}
}

// Two folders can have a file of the same name. A test outside the group that fails is no part's fault by its name, and
// the repair of the group may correct it.
func TestAFailedTestOfAnotherFolderIsNoPartsFault(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "cmd", "shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "cmd", "shop", "clicks_test.go"), []byte("package shop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task := func(key, kind string, files ...string) model.Task {
		return model.Task{TaskDef: model.TaskDef{Key: key, Title: key, Prompt: "Build " + key, FilesTouched: files, Cluster: "g", Part: kind}}
	}
	closing := task("g", model.PartClose, "rules/clicks.go", "rules/clicks_test.go")
	tasks := []model.Task{task("T1", model.PartSetup, "rules/clicks_test.go"), task("T2", model.PartFile, "rules/clicks.go"), closing}
	f := newFaultFinder(tasks, closing, nil, repo)
	own, outside := "go test|example.org/m/rules|TestScore\nclicks_test.go:5: got 0", "go test|example.org/m/cmd/shop|TestRoute/center\nclicks_test.go:27: got 0"
	if got := f.partFor(own); got != "T1" {
		t.Errorf("a failed test of the group goes to %q, want T1", got)
	}
	if got := f.partFor(outside); got != "" {
		t.Errorf("a failed test of another folder goes to %q, want no part", got)
	}
	f.sort([]string{outside})
	defs := f.repairs()
	if len(defs) != 1 || strings.Join(defs[0].FilesTouched, ",") != "rules/clicks.go,rules/clicks_test.go,cmd/shop/clicks_test.go" {
		t.Fatalf("repairs = %+v, want one that may change the failed test", defs)
	}
	if !strings.Contains(defs[0].Prompt, "outside the group: cmd/shop/clicks_test.go") {
		t.Errorf("the repair is not told which test is outside the group: %s", defs[0].Prompt)
	}
}

// A test that failed only because of its subtests is no fault of its own.
func TestAFailedTestIsToldByItsSubtests(t *testing.T) {
	rep := verify.VerifyReport{
		Checks: []verify.Check{{Name: "feedback", Details: []string{"go test|m|TestRoute", "go test|m|TestRoute/center", "go test|m|TestRouteBack", "go test|m|TestSum", "go test|m|TestSum/two"}}},
		Evidence: []verify.Evidence{{Sig: "go test|m|TestRoute/center", Text: "a_test.go:5: got 0"}, {Sig: "go test|m|TestSum", Text: "a_test.go:9: the sum is wrong"},
			{Sig: "go test|m|TestSum/two", Text: "a_test.go:12: got 3"}},
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(faultsIn(model.Stage{Role: "verify", Parsed: raw}), "; ")
	want := "go test|m|TestRoute/center\na_test.go:5: got 0; go test|m|TestRouteBack; go test|m|TestSum\na_test.go:9: the sum is wrong; go test|m|TestSum/two\na_test.go:12: got 3"
	if got != want {
		t.Errorf("faults = %q\nwant     %q", got, want)
	}
}
