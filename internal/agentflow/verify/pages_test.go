package verify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pageSample(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "pages", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// UNIFIED-294: the page and the tests of the resume app are sent back.
func TestTheResumePageIsSentBack(t *testing.T) {
	dir, base := newRepo(t)
	write(t, dir, "web/resume/index.html", pageSample(t, "resume-index.txt"))
	write(t, dir, "web/resume/js/main.test.ts", pageSample(t, "resume-main-test.txt"))
	got := lintOf(t, dir, base, "web/resume/index.html", "web/resume/js/main.test.ts")
	text := strings.Join(got.Details, "|")
	if got.Pass || !strings.Contains(text, "web/resume/index.html:18: this is still the mockup") || !strings.Contains(text, "main.test.ts:1: these tests only look for words") {
		t.Errorf("got %+v", got)
	}
}

func TestPageFaultTexts(t *testing.T) {
	if got := pageFaultTexts("web/a/index.html", nil, []byte("<p>Draft mockup</p>\n")); len(got) != 1 || !strings.HasPrefix(got[0], "web/a/index.html:1: ") {
		t.Errorf("got %q", got)
	}
}
