package verify

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

type fb struct {
	repo, gitDir, root string
	n                  int
}

func newFB(t *testing.T) *fb {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil && runtime.GOOS != "darwin" {
		t.Fatalf("bwrap not installed; it is a fixed host dependency (D16): %v", err)
	}
	root := t.TempDir()
	f := &fb{repo: filepath.Join(root, "repo"), root: root}
	f.gitDir = filepath.Join(f.repo, ".git")
	for name, body := range map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.21\n",
		"a/a.go":       "package a\n\nfunc One() int { return 1 }\n",
		"a/a_test.go":  "package a\n\nimport \"testing\"\n\nfunc TestOld(t *testing.T) { t.Fatal(\"old failure\") }\n\nfunc TestFine(t *testing.T) {}\n",
		"b/b.go":       "package b\n\nfunc Two() int { return 2 }\n",
		"b/b_test.go":  "package b\n\nimport \"testing\"\n\nfunc TestTwo(t *testing.T) { if Two() != 2 { t.Fatal(\"bad\") } }\n",
		"docs/note.md": "x\n",
	} {
		write(t, f.repo, name, body)
	}
	run(t, f.repo, "init", "-q", "-b", "main")
	run(t, f.repo, "add", "-A")
	run(t, f.repo, "commit", "-q", "-m", "base")
	return f
}

// worktree adds a fresh worktree at HEAD and returns a config for it.
func (f *fb) worktree(t *testing.T, timeout time.Duration) FeedbackConfig {
	t.Helper()
	f.n++
	name := "wt" + string(rune('0'+f.n))
	wt := filepath.Join(f.root, name)
	home := filepath.Join(f.root, name+"-home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, f.repo, "worktree", "add", "-q", "-b", name, wt)
	return FeedbackConfig{Timeout: timeout, Spec: sandbox.Spec{
		Worktree: wt, RepoGitDir: f.gitDir, WorktreeGitDir: filepath.Join(f.gitDir, "worktrees", name),
		StageHome: home, Net: false, Env: map[string]string{"GOPROXY": "off"},
	}}
}

func goTest() []Argv { return []Argv{{"go", "test", "./..."}} }

// AC-V4: a failure that existed before the run does not fail an unrelated task.
func TestBaselineFailureDoesNotFailUnrelatedTask(t *testing.T) {
	f := newFB(t)
	ctx := context.Background()
	base, err := RecordBaseline(ctx, f.worktree(t, time.Minute), goTest(), "base")
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Failures) != 1 || base.Failures[0].Sig != "go test|example.com/m/a|TestOld" {
		t.Fatalf("baseline failures: %+v", base.Failures)
	}

	cfg := f.worktree(t, time.Minute)
	write(t, cfg.Spec.Worktree, "b/b.go", "package b\n\nfunc Two() int { return 2 }\n\n// edited\n")
	results, err := RunFeedback(ctx, cfg, goTest())
	if err != nil {
		t.Fatal(err)
	}
	rep := structuralReport(t, cfg, "b/b.go")
	Compare(&rep, results, base, []string{"b/b.go"})
	if !rep.Pass || len(rep.NewFailures) != 0 {
		t.Fatalf("unrelated task must pass: %+v", rep)
	}
	if len(rep.BaselineFailures) != 1 || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "TestOld") {
		t.Fatalf("want one baseline warning naming TestOld: %+v", rep)
	}
}

func TestBaselineFailureInTouchedFileFails(t *testing.T) {
	f := newFB(t)
	ctx := context.Background()
	base, err := RecordBaseline(ctx, f.worktree(t, time.Minute), goTest(), "base")
	if err != nil {
		t.Fatal(err)
	}
	cfg := f.worktree(t, time.Minute)
	write(t, cfg.Spec.Worktree, "a/a.go", "package a\n\nfunc One() int { return 11 }\n")
	results, err := RunFeedback(ctx, cfg, goTest())
	if err != nil {
		t.Fatal(err)
	}
	rep := structuralReport(t, cfg, "a/a.go")
	Compare(&rep, results, base, []string{"a/a.go"})
	if rep.Pass || len(rep.NewFailures) != 1 || rep.NewFailures[0] != "go test|example.com/m/a|TestOld" {
		t.Fatalf("touched-file baseline failure must fail: %+v", rep)
	}
}

func TestNewFailureFailsAndCompileErrorHasFileLine(t *testing.T) {
	f := newFB(t)
	ctx := context.Background()
	base, err := RecordBaseline(ctx, f.worktree(t, time.Minute), goTest(), "base")
	if err != nil {
		t.Fatal(err)
	}
	cfg := f.worktree(t, time.Minute)
	write(t, cfg.Spec.Worktree, "b/b.go", "package b\n\nfunc Two() int { return 3 }\n")
	results, err := RunFeedback(ctx, cfg, goTest())
	if err != nil {
		t.Fatal(err)
	}
	rep := structuralReport(t, cfg, "b/b.go")
	Compare(&rep, results, base, []string{"b/b.go"})
	if rep.Pass || !reflect.DeepEqual(rep.NewFailures, []string{"go test|example.com/m/b|TestTwo"}) {
		t.Fatalf("want new TestTwo failure: %+v", rep)
	}

	write(t, cfg.Spec.Worktree, "b/b.go", "package b\n\nfunc Two() int { return undefinedName }\n")
	results, err = RunFeedback(ctx, FeedbackConfig{Spec: cfg.Spec}, []Argv{{"go", "build", "./..."}})
	if err != nil {
		t.Fatal(err)
	}
	if len(results[0].Failures) != 1 || results[0].Failures[0].Sig != "go build|b/b.go:3: undefined: undefinedName" {
		t.Fatalf("build failures: %+v", results[0].Failures)
	}
}

func structuralReport(t *testing.T, cfg FeedbackConfig, touched ...string) VerifyReport {
	t.Helper()
	rep, err := Structural(context.Background(), Input{Worktree: cfg.Spec.Worktree,
		GitDir: cfg.Spec.WorktreeGitDir, BaseCommit: "HEAD", FilesTouched: touched})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestRealTrueFalseAndReadOnlyWorktreeAndStageHomeCache(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	res, err := RunFeedback(context.Background(), cfg, []Argv{
		{"true"}, {"false"}, {"go", "build", "./..."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Failed() || !res[1].Failed() || len(res[1].Failures) != 1 {
		t.Fatalf("true/false: %+v %+v", res[0], res[1])
	}
	// A write into the read-only worktree fails; the words it uses are the
	// host's, so only the failure is asserted here.
	if _, err := runOne(context.Background(), cfg.Spec, Argv{"touch", "x.txt"}, time.Minute, false, nil); err == nil {
		t.Fatal("worktree must be read-only: touch succeeded")
	}
	if _, err := os.Stat(filepath.Join(cfg.Spec.Worktree, "x.txt")); err == nil {
		t.Fatal("feedback command wrote into the worktree")
	}
	if res[2].Failed() {
		t.Fatalf("go build: %s", res[2].Output)
	}
	if _, err := os.Stat(filepath.Join(cfg.Spec.StageHome, ".cache", "go-build")); err != nil {
		t.Fatalf("go cache must live in the stage home: %v", err)
	}

	hidden := filepath.Join(f.root, "hidden")
	write(t, hidden, "fixture", "synthetic fixture")
	cfg.Spec.HideDirs = []string{hidden}
	cfg.Spec.Env["FIXTURE"] = "go.mod"
	cfg.Spec.Env["FIXTURE_DIR"] = "."
	ctx := context.Background()
	if err := CheckFeedbackInputs(ctx, cfg, []string{"FIXTURE", "FIXTURE_DIR"}); err != nil {
		t.Fatalf("readable verifier inputs: %v", err)
	}
	for _, path := range []string{"missing-synthetic-file", filepath.Join(hidden, "fixture")} {
		cfg.Spec.Env["FIXTURE"] = path
		err := CheckFeedbackInputs(ctx, cfg, []string{"FIXTURE"})
		if !errors.Is(err, ErrFeedbackEnvironment) || !strings.Contains(err.Error(), "variable FIXTURE ") || strings.Contains(err.Error(), path) {
			t.Fatalf("want redacted error naming the unavailable verifier input, got %v", err)
		}
	}
}

// readOnlyFailureArgv prints the system's read-only message and fails, so the
// classification does not depend on the host's sandbox wording.
func readOnlyFailureArgv() Argv {
	return Argv{"/bin/sh", "-c", "printf 'touch a.txt: Read-only file system\\n' >&2; exit 1"}
}

// A check that fails only because its tree may not be written to is the
// project's setting, not the task's fault.
func TestReadOnlyFileSystemIsEnvironmentError(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	if _, err := RunFeedback(context.Background(), cfg, []Argv{readOnlyFailureArgv()}); !errors.Is(err, ErrFeedbackEnvironment) {
		t.Fatalf("want ErrFeedbackEnvironment, got %v", err)
	}
}

func TestReadOnlyFileSystemMessageNamesRemedy(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	_, err := RunFeedback(context.Background(), cfg, []Argv{readOnlyFailureArgv()})
	if err == nil || !strings.Contains(err.Error(), "verify_in_copy") || !strings.Contains(err.Error(), "change the command") {
		t.Fatalf("error must name verify_in_copy and changing the command, got %v", err)
	}
}

// The same words from a command that may write are an ordinary failure.
func TestReadOnlyFileSystemInCopyIsOrdinaryFailure(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	cfg.WritableWorktree = true
	results, err := RunFeedback(context.Background(), cfg, []Argv{readOnlyFailureArgv()})
	if err != nil {
		t.Fatalf("a writable command's failure must be a result, got %v", err)
	}
	if !results[0].Failed() || results[0].ExitCode != 1 {
		t.Fatalf("want a failing result, got %+v", results[0])
	}
}

func TestTimeoutKillsCommandAndOutputIsBounded(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, 2*time.Second)
	start := time.Now()
	res, err := RunFeedback(context.Background(), cfg, []Argv{{"sleep", "300"}, {"yes", "padding padding padding"}})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("timeout not enforced, took %v", d)
	}
	if !res[0].TimedOut || !res[1].TimedOut {
		t.Fatalf("want both timed out: %+v", res)
	}
	if res[0].Failures[0].Sig != "sleep 300|timeout" {
		t.Fatalf("timeout sig: %+v", res[0].Failures)
	}
	if !res[1].Truncated || len(res[1].Output) > maxOutputBytes+64 {
		t.Fatalf("output must be capped near %d: truncated=%v len=%d", maxOutputBytes, res[1].Truncated, len(res[1].Output))
	}
}

func TestCommandsRunConcurrently(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	start := time.Now()
	res, err := RunFeedback(context.Background(), cfg, []Argv{{"sleep", "2"}, {"sleep", "2"}, {"sleep", "2"}})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3500*time.Millisecond {
		t.Fatalf("commands ran serially: %v", d)
	}
	for _, r := range res {
		if r.Failed() {
			t.Fatalf("sleep failed: %+v", r)
		}
	}
}

func TestParentCancelIsAnError(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := RunFeedback(ctx, cfg, []Argv{{"sleep", "300"}}); err == nil {
		t.Fatal("cancelled parent context must be an error, not a failure result")
	}
}

func TestFingerprintGoOutputIsNormalised(t *testing.T) {
	out := "--- FAIL: TestA (0.01s)\n    a_test.go:9: boom\n--- FAIL: TestA/sub (0.00s)\nFAIL\nFAIL\texample.com/m/a\t0.013s\n" +
		"# example.com/m/c [example.com/m/c.test]\nc/c.go:4:9: undefined: x\nFAIL\texample.com/m/c [build failed]\nFAIL\n"
	r := CommandResult{Argv: Argv{"go", "test", "./..."}, ExitCode: 1, Output: out}
	var sigs []string
	for _, f := range fingerprint(r, "example.com/m") {
		sigs = append(sigs, f.Sig)
	}
	want := []string{"go test|example.com/m/a|TestA", "go test|example.com/m/a|TestA/sub",
		"go test|c/c.go:4: undefined: x", "go test|example.com/m/c|FAIL"}
	if !reflect.DeepEqual(sigs, want) {
		t.Fatalf("sigs\n got %q\nwant %q", sigs, want)
	}
	r.Output = strings.ReplaceAll(out, "0.013s", "7.5s")
	r.Output = strings.ReplaceAll(r.Output, "(0.01s)", "(3.2s)")
	again := fingerprint(r, "example.com/m")
	for i, f := range again {
		if f.Sig != want[i] {
			t.Fatalf("signature changed with timings: %q", f.Sig)
		}
	}
}

// Go tests that run inside a script count one by one too. Judged by its first line only, a script that failed
// before would hide every new failure.
func TestGoTestsInsideAScriptCountOneByOne(t *testing.T) {
	r := CommandResult{Argv: Argv{"scripts/check.sh", "test"}, ExitCode: 1,
		Output: "starting\n--- FAIL: TestOld (0.01s)\nFAIL\nFAIL\texample.com/m/a\t0.013s\n--- FAIL: TestNew (0.01s)\nFAIL\nFAIL\texample.com/m/b\t0.2s\n"}
	r.Failures = fingerprint(r, "example.com/m")
	rep := VerifyReport{}
	Compare(&rep, []CommandResult{r}, Baseline{Failures: []Failure{{Sig: "go test|example.com/m/a|TestOld"}}}, nil)
	if !reflect.DeepEqual(rep.NewFailures, []string{"go test|example.com/m/b|TestNew"}) || len(rep.BaselineFailures) != 1 {
		t.Fatalf("new %q, from before %q", rep.NewFailures, rep.BaselineFailures)
	}
}

// Every failure a script names counts. Remembered by its first one only, a script that failed before would hide what
// fails next.
func TestEveryFailureThatAScriptNamesCounts(t *testing.T) {
	cases := map[string]struct {
		output string
		want   []string
	}{
		"a loop over tests": {"PASS a.js\nFAIL b.js\nError: no colors\nFAIL c.js\n", []string{"FAIL b.js", "FAIL c.js"}},
		"TAP":               {"ok 1 - loads\nnot ok 2 - saves\nnot ok 3 - prints\n", []string{"not ok saves", "not ok prints"}},
		"node":              {"✔ loads (1.2ms)\n✖ saves (3ms)\n", []string{"✖ saves (<t>)"}},
		"a count":           {"FAIL: test_a (x.T)\nTraceback\nFAILED (failures=1)\n", []string{"FAIL: test_a (x.T)"}},
		"a compiler":        {"src/a.ts(3,5): error TS2304: no x\nb.c:7:2: error: no y\n", []string{"src/a.ts: error TS2304: no x", "b.c: error: no y"}},
		"nothing by name":   {"starting\nError: gone\nError: again\n", []string{"Error: gone"}},
	}
	for name, c := range cases {
		var got []string
		for _, f := range fingerprint(CommandResult{Argv: Argv{"check.sh"}, ExitCode: 1, Output: c.output}, "") {
			got = append(got, strings.TrimPrefix(f.Sig, "check.sh|"))
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// Whoever mends a failure sees what the script said about it: the file and the line come before its verdict, and what a
// test says comes after its name.
func TestAFailureShowsWhatTheScriptSaidAroundIt(t *testing.T) {
	cases := map[string]struct{ output, shown, hidden string }{
		"before the verdict":   {"checking 3 files\n  NEEDLESS?  src/a.go\nHYGIENE FAIL: needless change\n", "src/a.go", ""},
		"after a test's name":  {"PASS a.js\nFAIL b.js\nno colors in b\nFAIL c.js\nno size in c\n", "no colors in b", "no size in c"},
		"not a whole long log": {strings.Repeat("compiling\n", 500) + "Error: gone\n", "Error: gone", strings.Repeat("compiling\n", 40)},
	}
	for name, c := range cases {
		r := CommandResult{Argv: Argv{"check.sh"}, ExitCode: 1, Output: c.output}
		r.Failures = fingerprint(r, "")
		rep := VerifyReport{}
		Compare(&rep, []CommandResult{r}, Baseline{}, nil)
		if len(rep.Evidence) == 0 || !strings.Contains(rep.Evidence[0].Text, c.shown) || c.hidden != "" && strings.Contains(rep.Evidence[0].Text, c.hidden) {
			t.Errorf("%s: %+v", name, rep.Evidence)
		}
	}
}

func TestFingerprintVetAndGeneric(t *testing.T) {
	vet := CommandResult{Argv: Argv{"go", "vet", "./..."}, ExitCode: 1,
		Output: "# example.com/m/a\na/a.go:7:2: unreachable code\nvet: a/b.go:3:1: undefined: q\n"}
	fs := fingerprint(vet, "example.com/m")
	if len(fs) != 2 || fs[0].Sig != "go vet|a/a.go:7: unreachable code" || fs[0].File != "a/a.go" || fs[1].File != "a/b.go" {
		t.Fatalf("vet: %+v", fs)
	}
	gen := CommandResult{Argv: Argv{"python", "-m", "pytest", "-q"}, ExitCode: 1,
		Output: "collected 3 items\n\nFAILED tests/test_x.py::test_a - assert 1 == 2 in 0.12s\n"}
	fs = fingerprint(gen, "")
	if len(fs) != 1 || fs[0].Sig != "python -m pytest -q|FAILED tests/test_x.py::test_a - assert 1 == 2 in <t>" {
		t.Fatalf("generic: %+v", fs)
	}
	if !fs[0].touches([]string{"tests/test_x.py"}) || fs[0].touches([]string{"src/other.py"}) {
		t.Fatal("generic failure must match touched files by name in its line")
	}
	if got := fingerprint(CommandResult{Argv: Argv{"false"}, ExitCode: 1}, ""); len(got) != 1 || got[0].Sig != "false|exit 1" {
		t.Fatalf("silent failure: %+v", got)
	}
	if got := fingerprint(CommandResult{Argv: Argv{"true"}}, ""); got != nil {
		t.Fatalf("success has failures: %+v", got)
	}
}

func TestCompareBaselineSemantics(t *testing.T) {
	root := Failure{Sig: "go test|example.com/m|TestRoot", Dir: "."}
	sub := Failure{Sig: "go test|example.com/m/a|TestOld", Dir: "a"}
	file := Failure{Sig: "go vet|a/x.go:1: m", File: "a/x.go"}
	cases := []struct {
		name    string
		touched []string
		f       Failure
		fails   bool
	}{
		{"root pkg, root file touched", []string{"main.go"}, root, true},
		{"root pkg, subdir file touched", []string{"a/a.go"}, root, false},
		{"sub pkg, file in it", []string{"a/a.go"}, sub, true},
		{"sub pkg, directory entry above", []string{"a"}, sub, true},
		{"sub pkg, unrelated", []string{"b/b.go"}, sub, false},
		{"file diag, same file", []string{"a/x.go"}, file, true},
		{"file diag, other file", []string{"a/y.go"}, file, false},
		{"dot covers all", []string{"."}, sub, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := VerifyReport{Checks: []Check{{Name: "x", Pass: true}}}
			res := []CommandResult{{Argv: Argv{"go", "test"}, ExitCode: 1, Failures: []Failure{c.f}}}
			Compare(&rep, res, Baseline{Failures: []Failure{c.f}}, c.touched)
			if rep.Pass == c.fails {
				t.Fatalf("pass=%v want fails=%v: %+v", rep.Pass, c.fails, rep)
			}
		})
	}
}

func TestParseArgvAndDetect(t *testing.T) {
	a, err := ParseArgv("  go   test ./... ")
	if err != nil || !reflect.DeepEqual(a, Argv{"go", "test", "./..."}) {
		t.Fatalf("ParseArgv: %v %v", a, err)
	}
	if _, err := ParseArgv("   "); err == nil {
		t.Fatal("blank command must be rejected")
	}
	cases := []struct {
		name  string
		files map[string]string
		want  []Argv
	}{
		{"go", map[string]string{"go.mod": "module x\n"},
			[]Argv{{"go", "build", "-o", "/dev/null", "./..."}, {"go", "vet", "./..."}, {"go", "test", "./..."}}},
		{"python", map[string]string{"pyproject.toml": "[project]\n"}, []Argv{{"python", "-m", "pytest", "-q"}}},
		{"npm with test script", map[string]string{"package.json": `{"scripts":{"test":"jest"}}`}, []Argv{{"npm", "test", "--silent"}}},
		{"npm without test script", map[string]string{"package.json": `{"scripts":{"build":"tsc"}}`}, nil},
		{"npm invalid json", map[string]string{"package.json": `{`}, nil},
		{"go and npm", map[string]string{"go.mod": "module x\n", "package.json": `{"scripts":{"test":"t"}}`},
			[]Argv{{"go", "build", "-o", "/dev/null", "./..."}, {"go", "vet", "./..."}, {"go", "test", "./..."}, {"npm", "test", "--silent"}}},
		{"node tests without npm", map[string]string{"static/app.test.js": "x"}, []Argv{{"node", "--test"}}},
		{"npm runs the node tests", map[string]string{"package.json": `{"scripts":{"test":"t"}}`, "a.test.js": "x"}, []Argv{{"npm", "test", "--silent"}}},
		{"tests of installed packages", map[string]string{"node_modules/x/a.test.js": "x"}, nil},
		{"nothing", map[string]string{"README.md": "x"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			for n, b := range c.files {
				write(t, dir, n, b)
			}
			if got := Detect(dir); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Detect = %v want %v", got, c.want)
			}
		})
	}
	// Stored commands win over detection.
	dir := t.TempDir()
	write(t, dir, "go.mod", "module x\n")
	got, err := Commands([]string{"make check"}, dir)
	if err != nil || !reflect.DeepEqual(got, []Argv{{"make", "check"}}) {
		t.Fatalf("Commands: %v %v", got, err)
	}
	if got, _ := Commands(nil, dir); len(got) != 3 {
		t.Fatalf("unset must auto-detect: %v", got)
	}
}

// AC-V2: nothing in verify invokes a shell, and only the sandbox builds
// processes (the one exception is the structural stage's fixed `git` argv).
func TestNoShellInVerify(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi os.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for name, file := range pkg.Files {
			// structural.go passes `-c user.name=...` to git, which is git config,
			// not a shell flag; its exec calls are still checked below.
			shellLits := name != "structural.go"
			ast.Inspect(file, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BasicLit:
					if x.Kind == token.STRING && shellLits {
						switch strings.Trim(x.Value, "\"`") {
						case "bash", "sh", "-c", "/bin/sh", "/bin/bash":
							t.Errorf("%s: shell literal %s", fset.Position(x.Pos()), x.Value)
						}
					}
				case *ast.CallExpr:
					sel, ok := x.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "exec" && strings.HasPrefix(sel.Sel.Name, "Command") {
						if lit, ok := x.Args[boolInt(sel.Sel.Name == "CommandContext")].(*ast.BasicLit); !ok || lit.Value != `"git"` {
							t.Errorf("%s: exec.%s outside sandbox with a non-git program", fset.Position(x.Pos()), sel.Sel.Name)
						}
					}
				}
				return true
			})
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// A failure whose lines are only in the tail of a huge output must still be
// seen, or it would be demoted to a baseline warning.
func TestFailureOnlyInOutputTailIsKept(t *testing.T) {
	b := &limitedBuffer{max: maxOutputBytes}
	filler := strings.Repeat("log line padding padding padding\n", 20000)
	b.Write([]byte(filler))
	b.Write([]byte("--- FAIL: TestLate (0.01s)\nFAIL\nFAIL\texample.com/m/z\t1.0s\n"))
	out := b.String()
	if !b.truncated || !strings.Contains(out, "bytes elided") || len(out) > maxOutputBytes+64 {
		t.Fatalf("want bounded head+tail output, truncated=%v len=%d", b.truncated, len(out))
	}
	fs := fingerprint(CommandResult{Argv: Argv{"go", "test", "./..."}, ExitCode: 1, Output: out}, "example.com/m")
	if len(fs) != 1 || fs[0].Sig != "go test|example.com/m/z|TestLate" {
		t.Fatalf("tail failure lost: %+v", fs)
	}
	rep := VerifyReport{Checks: []Check{{Name: "x", Pass: true}}}
	Compare(&rep, []CommandResult{{Argv: Argv{"go", "test"}, ExitCode: 1, Failures: fs}}, Baseline{}, nil)
	if rep.Pass {
		t.Fatal("new tail failure must fail verify")
	}
}

// H11: a failing test's own output (the assertion message) travels with the
// failure as evidence, and never changes its signature, so fingerprints stay
// stable and the worker that repairs it can read why it failed.
func TestEvidenceCarriesWhatAFailingTestSaid(t *testing.T) {
	out := "--- FAIL: TestHistory (0.00s)\n    server_test.go:80: expected 2 history entries got 3\n    server_test.go:81: and a second line\n" +
		"--- FAIL: TestOther (0.00s)\npanic: runtime error: index out of range [0]\nFAIL\nFAIL\texample.com/m\t0.005s\n"
	r := CommandResult{Argv: Argv{"go", "test", "./..."}, ExitCode: 1, Output: out}
	fs := fingerprint(r, "example.com/m")
	if len(fs) != 2 || fs[0].Sig != "go test|example.com/m|TestHistory" || fs[1].Sig != "go test|example.com/m|TestOther" {
		t.Fatalf("failures = %+v", fs)
	}
	if !strings.Contains(fs[0].Text, "expected 2 history entries got 3") || !strings.Contains(fs[0].Text, "and a second line") {
		t.Fatalf("test text = %q", fs[0].Text)
	}
	if !strings.Contains(fs[1].Text, "index out of range") {
		t.Fatalf("panic text = %q", fs[1].Text)
	}
	r.Failures = fs
	var rep VerifyReport
	Compare(&rep, []CommandResult{r}, Baseline{}, nil)
	if len(rep.Evidence) != 2 || rep.Evidence[0].Sig != fs[0].Sig || !strings.Contains(rep.Evidence[0].Text, "got 3") {
		t.Fatalf("evidence = %+v", rep.Evidence)
	}
	for _, c := range rep.Checks {
		for _, d := range c.Details {
			if strings.Contains(d, "got 3") {
				t.Fatalf("the message leaked into a check detail, which feeds the fingerprint: %q", d)
			}
		}
	}
	long := make([]string, 30)
	for i := range long {
		long[i] = strings.Repeat("x", 200)
	}
	if got := evidenceText(long); len(got) > 810 || strings.Count(got, "\n") > 7 {
		t.Fatalf("evidence not capped: %d bytes", len(got))
	}
}

// A check that leaves a program running must not leave it to the next one: it may hold a port or a file.
func TestACheckEndsWhatItLeftRunning(t *testing.T) {
	f := newFB(t)
	cfg := f.worktree(t, time.Minute)
	nap := fmt.Sprintf("47.%09d", time.Now().Nanosecond()) // to find it by: on Linux it has another number inside
	res, err := runOne(context.Background(), cfg.Spec, Argv{"/bin/sh", "-c", "sleep " + nap + " >/dev/null 2>&1 & echo started"}, time.Minute, false, nil)
	if err != nil || res.Failed() {
		t.Fatalf("result %+v, err %v", res, err)
	}
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if exec.Command("pgrep", "-f", "sleep "+nap).Run() != nil {
			return
		}
	}
	t.Fatal("a program still runs after the check that started it has ended")
}

// A test that failed before is the task's business when the task touches the test or the file it tests, not when
// both only share a folder: such a task could not mend it.
func TestAnOldFailureBelongsToItsFile(t *testing.T) {
	out := "--- FAIL: TestScript (0.00s)\n    script_test.go:189: open script.txt: operation not permitted\nFAIL\nFAIL\texample.com/m/advisor\t0.1s\n"
	res := CommandResult{Argv: Argv{"./check.sh", "test"}, ExitCode: 1, Output: out}
	res.Failures = fingerprint(res, "example.com/m")
	base := Baseline{Failures: res.Failures}
	for file, mine := range map[string]bool{"advisor/science.go": false, "advisor/science_test.go": false, "advisor/script.go": true, "advisor/script_test.go": true, "advisor": true} {
		var rep VerifyReport
		Compare(&rep, []CommandResult{res}, base, []string{file})
		if rep.Pass == mine {
			t.Errorf("a task that touches %s: pass %v, %+v", file, rep.Pass, rep.Checks)
		}
	}
}
