package lint

import (
	"strings"
	"testing"
)

const named = "package a\n\nfunc f(list []string) []string {\n\treturn list\n}\n"

func rulesOf(violations []Violation) string {
	var out []string
	for _, v := range violations {
		out = append(out, v.Rule)
	}
	return strings.Join(out, " ")
}

// The owner allows no closure, however short, and in no kind of file.
func TestNoClosureGetsIn(t *testing.T) {
	cases := map[string]string{
		"a.go":        named + "\nvar g = func() int { return 1 }\n",
		"a_test.go":   named + "\nfunc h(t *T) {\n\tt.Cleanup(func() { f(nil) })\n}\n",
		"a.ts":        "export function f(a: number[]): void {\n  a.forEach((n) => use(n));\n}\n",
		"a.test.ts":   "it('works', () => {\n  use(1);\n});\n",
		"started.go":  named + "\nfunc h() {\n\tgo func() { f(nil) }()\n}\n",
		"deferred.go": named + "\nfunc h() {\n\tdefer func() { f(nil) }()\n}\n",
	}
	for file, src := range cases {
		if got := rulesOf(Added(file, nil, []byte(src))); got != ruleClosure {
			t.Errorf("%s: %q, want one closure", file, got)
		}
	}
	for file, src := range map[string]string{"a.go": named, "a.ts": "function a(): void {}\nstart(a);\n", "a.test.ts": "function works(): void {}\nit('works', works);\n"} {
		if got := rulesOf(Added(file, nil, []byte(src))); got != "" {
			t.Errorf("%s with named functions only: %q", file, got)
		}
	}
}

// What was there before is not held against a change, also when it moved, and one more of it is.
func TestOnlyWhatAChangeBringsInCounts(t *testing.T) {
	before := named + "\nvar g = func() int { return 1 }\n"
	if got := Added("a.go", []byte(before), []byte(strings.Replace(before, "package a\n", "package a\n\n// moved\n", 1))); len(got) != 0 {
		t.Errorf("a closure that only moved: %+v", got)
	}
	got := Added("a.go", []byte(before), []byte(before+"\nvar h = func() int { return 2 }\n"))
	if len(got) != 1 || got[0].Line != 9 {
		t.Errorf("a second closure: %+v", got)
	}
}

func TestALongFunctionIsSentBackWithItsLength(t *testing.T) {
	got := Added("a.go", nil, []byte("package a\n\nfunc f() {\n"+strings.Repeat("\t_ = 1\n", 60)+"}\n"))
	if len(got) != 1 || !strings.Contains(got[0].Message, "62 lines, 60 are allowed") {
		t.Errorf("a function of 62 lines: %+v", got)
	}
}
