package engine

import (
	"strings"
	"testing"
)

func TestCutSection(t *testing.T) {
	text := "# T\n\n## A\n\none\n\n## B\n\ntwo\n\n## C\n\nthree\n"
	if got := cutSection(text, "## B"); strings.Contains(got, "two") || !strings.Contains(got, "one") || !strings.Contains(got, "three") {
		t.Fatalf("middle section: %q", got)
	}
	if got := cutSection(text, "## C"); strings.Contains(got, "three") || !strings.Contains(got, "two") {
		t.Fatalf("last section: %q", got)
	}
	if got := cutSection(text, "## Z"); got != text {
		t.Fatalf("absent section: %q", got)
	}
}

// Only a clean pass is shortened; anything else is shown whole.
func TestPassedReport(t *testing.T) {
	short, ok := passedReport([]byte(`{"pass":true,"checks":[{"name":"scope","pass":true},{"name":"lint","pass":true}],"warnings":["w1"],"baseline_failures":["old"]}`))
	for _, want := range []string{"scope; lint", "w1", "old"} {
		if !ok || !strings.Contains(short, want) {
			t.Fatalf("short report lacks %q: %v %q", want, ok, short)
		}
	}
	for _, whole := range []string{
		`{"pass":false,"checks":[{"name":"lint","pass":false}]}`,
		`{"pass":true,"checks":[{"name":"lint","pass":true,"detail":"note"}]}`,
		`{"pass":true,"checks":[{"name":"lint","pass":true}],"new_failures":["x"]}`,
		`{"pass":true,"checks":[{"name":"lint","pass":true}],"proof":{"base":"failed"}}`,
		`not json`,
	} {
		if _, ok := passedReport([]byte(whole)); ok {
			t.Fatalf("shortened %s", whole)
		}
	}
}
