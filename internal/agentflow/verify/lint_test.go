package verify

import (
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

	rep := check(t, dir, base, "long.go")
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
