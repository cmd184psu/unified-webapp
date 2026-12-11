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
	if !rep.Pass || rep.Failed(CheckLint) {
		t.Fatalf("lint only warns for now, got %+v", rep)
	}
	w := strings.Join(rep.Warnings, "\n")
	for _, want := range []string{"long.go", "long-function", ":3:"} {
		if !strings.Contains(w, want) {
			t.Fatalf("warning missing %q: %s", want, w)
		}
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
