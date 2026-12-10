package lint

import (
	"fmt"
	"strings"
	"testing"
)

func TestLintDiffEntryPointPassing(t *testing.T) {
	diff := "diff --git a/a.go b/a.go\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.go\n" +
		"@@ -0,0 +1,3 @@\n" +
		"+package main\n" +
		"+\n" +
		"+func f() {}\n"
	got := LintDiff(diff)
	if len(got) != 0 {
		t.Fatalf("expected no findings, got %+v", got)
	}
}

func TestLintDiffEntryPointFailing(t *testing.T) {
	var b strings.Builder
	b.WriteString("diff --git a/a.go b/a.go\n")
	b.WriteString("new file mode 100644\n")
	b.WriteString("--- /dev/null\n")
	b.WriteString("+++ b/a.go\n")
	added := 64
	fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", added)
	b.WriteString("+package main\n")
	b.WriteString("+\n")
	b.WriteString("+func f() {\n")
	for i := 0; i < 60; i++ {
		b.WriteString("+\t_ = 1\n")
	}
	b.WriteString("+}\n")
	got := LintDiff(b.String())
	if len(got) == 0 {
		t.Fatalf("expected findings, got none")
	}
	if got[0].Rule != "long-function" {
		t.Fatalf("expected long-function, got %+v", got)
	}
	if got[0].File != "a.go" && got[0].Path != "a.go" {
		t.Fatalf("bad file: %+v", got[0])
	}
	if got[0].Line != 3 {
		t.Fatalf("bad line: %+v", got[0])
	}
}

func TestLintDiffEntryPointAlias(t *testing.T) {
	diff := "diff --git a/a.ts b/a.ts\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.ts\n" +
		"@@ -0,0 +1,1 @@\n" +
		"+const x = \"\";\n"
	got := RunLint(diff)
	_ = got
}

func TestLintDiffEntryPointDuplicateHandler(t *testing.T) {
	diff := "diff --git a/a.tsx b/a.tsx\n" +
		"new file mode 100644\n" +
		"--- /dev/null\n" +
		"+++ b/a.tsx\n" +
		"@@ -0,0 +1,3 @@\n" +
		"+export function Cmp() {\n" +
		"+  return <><button onClick={handleClick}>A</button><button onClick={handleClick}>B</button></>;\n" +
		"+}\n"
	got := LintDiff(diff)
	if len(got) == 0 {
		t.Fatalf("expected findings, got none")
	}
	if got[0].Rule != "duplicate-handler" {
		t.Fatalf("expected duplicate-handler, got %+v", got)
	}
	if got[0].File != "a.tsx" && got[0].Path != "a.tsx" {
		t.Fatalf("bad file: %+v", got[0])
	}
}
