package verify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestLintFindingsInVerify(t *testing.T) {
	dir, base := newRepo(t)
	var b strings.Builder
	b.WriteString("package a\n\nfunc f() {\n")
	for i := 0; i < 60; i++ {
		b.WriteString("\t_ = 1\n")
	}
	b.WriteString("}\n")
	write(t, dir, "long.go", b.String())

	rep, err := Structural(context.Background(), Input{Worktree: dir, GitDir: filepath.Join(dir, ".git"), BaseCommit: base, FilesTouched: []string{"long.go"}, LintMode: "enforce"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Pass {
		t.Fatalf("want lint failure, got pass: %+v", rep)
	}
	if !rep.Failed(CheckLint) {
		t.Fatalf("want lint check failed: %+v", rep)
	}
	d := details(rep, CheckLint)
	if !strings.Contains(d, "long.go") {
		t.Fatalf("finding missing file: %s", d)
	}
	if !strings.Contains(d, "long-function") {
		t.Fatalf("finding missing rule: %s", d)
	}
	if !strings.Contains(d, ":3:") {
		t.Fatalf("finding missing line: %s", d)
	}
}

func TestLintCleanInVerify(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "ok.go", "package a\n\nfunc F() {}\n")
	rep := check(t, dir, base, "ok.go")
	if !rep.Pass {
		t.Fatalf("want pass, got %+v", rep)
	}
	if rep.Failed(CheckLint) {
		t.Fatalf("lint should pass: %s", details(rep, CheckLint))
	}
}

func TestLintModeOffNoLintCheck(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc f(x ...any) {}\n")
	rep, err := Structural(context.Background(), Input{Worktree: dir, GitDir: filepath.Join(dir, ".git"), BaseCommit: base, FilesTouched: []string{"a.go"}, LintMode: "off"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.Checks {
		if c.Name == CheckLint {
			t.Fatalf("off mode must not add a lint check: %+v", rep)
		}
	}
	for _, w := range rep.Warnings {
		if strings.Contains(w, "variadic-any-params") {
			t.Fatalf("off mode must not warn: %v", rep.Warnings)
		}
	}
}

func TestLintModeWarnVariadicAnyIsWarning(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc f(x ...any) {}\n")
	rep, err := Structural(context.Background(), Input{Worktree: dir, GitDir: filepath.Join(dir, ".git"), BaseCommit: base, FilesTouched: []string{"a.go"}, LintMode: "warn"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed(CheckLint) {
		t.Fatalf("warn mode must pass: %+v", rep)
	}
	found := false
	for _, w := range rep.Warnings {
		if strings.Contains(w, "variadic-any-params") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warn mode must carry finding as warning: %v", rep.Warnings)
	}
}

func TestLintModeEnforceVariadicAnyFailsWithRuleName(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc f(x ...any) {}\n")
	rep, err := Structural(context.Background(), Input{Worktree: dir, GitDir: filepath.Join(dir, ".git"), BaseCommit: base, FilesTouched: []string{"a.go"}, LintMode: "enforce"})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Failed(CheckLint) {
		t.Fatalf("enforce mode must fail: %+v", rep)
	}
	if !strings.Contains(details(rep, CheckLint), "variadic-any-params") {
		t.Fatalf("enforce details must name rule: %s", details(rep, CheckLint))
	}
}

func TestLintCheckDirectModes(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "a.go", "package a\n\nfunc f(x ...any) {}\n")

	_, warnings, ran := LintCheck(context.Background(), dir, filepath.Join(dir, ".git"), base, []string{"a.go"}, "off")
	if ran || len(warnings) != 0 {
		t.Fatalf("off: ran=%v warnings=%v", ran, warnings)
	}

	check, warnings, ran := LintCheck(context.Background(), dir, filepath.Join(dir, ".git"), base, []string{"a.go"}, "warn")
	if !ran || check.Name != CheckLint || !check.Pass {
		t.Fatalf("warn check: %+v", check)
	}
	found := false
	for _, w := range warnings {
		if strings.Contains(w, "variadic-any-params") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warn warnings: %v", warnings)
	}

	check, _, ran = LintCheck(context.Background(), dir, filepath.Join(dir, ".git"), base, []string{"a.go"}, "enforce")
	if !ran || check.Pass {
		t.Fatalf("enforce check: %+v", check)
	}
	if !strings.Contains(strings.Join(check.Details, "|"), "variadic-any-params") {
		t.Fatalf("enforce details: %v", check.Details)
	}
}
